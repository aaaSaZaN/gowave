package users

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestUserFiltersAndPageTotals(t *testing.T) {
	db := testdb.Open(t)
	service := NewService(db)
	telegram := int64(98765)
	now := time.Now().UTC()
	rows := []database.User{
		{Username: "alice", ShortUUID: "unique", Tag: "blue", Status: "ACTIVE", Email: "a@example.org", Description: "sample", TelegramID: &telegram, TrafficLimitBytes: 10, ExpireAt: now},
		{Username: "bob", ShortUUID: "other", Tag: "red", Status: "DISABLED", TrafficLimitBytes: 20, ExpireAt: now.Add(time.Hour)},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	for _, filter := range []UserFilter{
		{ID: "status", Value: []any{"", nil, "ACTIVE"}}, {ID: "tag", Value: []any{"blue", "green"}},
		{ID: "username", Value: "LIC"}, {ID: "shortUuid", Value: "NIQ"}, {ID: "id", Value: rows[0].ID},
		{ID: "email", Value: "EXAMPLE"}, {ID: "telegramId", Value: 876}, {ID: "description", Value: "AMP"},
		{ID: "tag", Value: "blue"}, {ID: "status", Value: "ACTIVE"},
	} {
		got, total, err := service.GetAll(GetUsersQuery{Filters: []UserFilter{filter}})
		if err != nil || total != 1 || len(got) != 1 || got[0].Username != "alice" {
			t.Errorf("filter %+v returned %v total %d: %v", filter, got, total, err)
		}
	}
	for _, key := range []string{"id", "username", "trafficLimitBytes", "expireAt", "tag", "status"} {
		got, total, err := service.GetAll(GetUsersQuery{Start: 1, Size: 1, Sorting: []UserSorting{{ID: key, Desc: true}}})
		if err != nil || total != 2 || len(got) != 1 || got[0].Username != "alice" {
			t.Errorf("%s second page returned %v, total %d: %v", key, got, total, err)
		}
	}
	if got, total, err := service.GetAll(GetUsersQuery{Status: "ACTIVE", Tag: "red", Start: -1, Size: 1001}); err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("incompatible filters: %v, %d, %v", got, total, err)
	}
}

func TestDeleteByStatus(t *testing.T) {
	db := testdb.Open(t)
	h := NewHandler(NewService(db), "")
	users := []database.User{{Username: "keep", ShortUUID: "keep", Status: "ACTIVE"}, {Username: "remove", ShortUUID: "remove", Status: "DISABLED"}}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{{"{", 400}, {"{}", 400}, {`{"status":"DISABLED"}`, 202}} {
		w := httptest.NewRecorder()
		h.BulkDeleteByStatus(w, httptest.NewRequest("POST", "/", strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Errorf("%s returned %d: %s", tc.body, w.Code, w.Body)
		}
	}
	if err := db.Find(&users).Error; err != nil || len(users) != 1 || users[0].Username != "keep" {
		t.Fatalf("unexpected remaining users: %v %v", users, err)
	}
}

func TestPatchSelectorsAndBulkValidation(t *testing.T) {
	db := testdb.Open(t)
	svc := NewService(db)
	h := NewHandler(svc, "")
	u := database.User{Username: "initial", ShortUUID: "unique", Status: "ACTIVE", ExpireAt: time.Now().UTC().Add(time.Hour)}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	call := func(handler http.HandlerFunc, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("PATCH", "/", strings.NewReader(body)))
		if w.Code != want {
			t.Errorf("%s returned %d, want %d: %s", body, w.Code, want, w.Body)
		}
	}
	for _, handler := range []http.HandlerFunc{h.BulkExtendExpirationDate, h.BulkAllExtendExpirationDate, h.BulkUpdate, h.BulkAllUpdate, h.BulkResetTraffic, h.BulkRevokeSubscription, h.BulkDelete, h.BulkUpdateSquads, h.PatchUser} {
		call(handler, "{", 400)
	}
	for _, body := range []string{"{}", `{"id":0}`, `{"shortUuid":""}`, `{"username":23}`} {
		call(h.PatchUser, body, 400)
	}
	call(h.PatchUser, `{"username":"missing"}`, 404)
	call(h.PatchUser, `{"username":"initial","tag":"imported"}`, 200)
	call(h.PatchUser, `{"shortUuid":"unique","description":"edited"}`, 200)
	call(h.PatchUser, fmt.Sprintf(`{"id":%d,"email":"new@example.org"}`, u.ID), 200)
	got, err := svc.GetByID(u.ID)
	if err != nil || got.Tag != "imported" || got.Description != "edited" || got.Email != "new@example.org" {
		t.Fatalf("patch result: %+v %v", got, err)
	}
	if err := svc.SetStatus(u.ID, "unknown"); err == nil {
		t.Fatal("accepted invalid status")
	}
	if err := svc.SetStatus(u.ID, "DISABLED"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.GetByID(u.ID); err != nil || got.Status != "DISABLED" {
		t.Fatalf("status: %+v %v", got, err)
	}
}

func TestUpdateReconciliationInputs(t *testing.T) {
	for _, v := range []any{uint64(42), uint(42), int(42), int64(42), float64(42), json.Number("42")} {
		if n, ok := asUint64(v); !ok || n != 42 {
			t.Errorf("%T: %d %v", v, n, ok)
		}
	}
	for _, v := range []any{-1, int64(-1), math.NaN(), math.Inf(1), float64(-1), json.Number("1.2"), nil} {
		if _, ok := asUint64(v); ok {
			t.Errorf("invalid quota accepted: %v", v)
		}
	}
	stamp := time.Now().In(time.FixedZone("local", 3600))
	for _, v := range []any{stamp, &stamp} {
		if got, ok := asTime(v); !ok || got != stamp.UTC() {
			t.Errorf("expiry: %v, %v", got, ok)
		}
	}
	for _, v := range []any{(*time.Time)(nil), "tomorrow"} {
		if _, ok := asTime(v); ok {
			t.Errorf("invalid time accepted: %v", v)
		}
	}
}

func TestBulkActionsAffectOnlySelectedUser(t *testing.T) {
	db := testdb.Open(t)
	svc := NewService(db)
	h := NewHandler(svc, "")
	expiry := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, 10)
	records := []database.User{{Username: "first", ShortUUID: "first", ExpireAt: expiry}, {Username: "second", ShortUUID: "second", ExpireAt: expiry}}
	if err := db.Create(&records).Error; err != nil {
		t.Fatal(err)
	}
	for _, u := range records {
		if err := db.Create(&database.UserTraffic{ID: u.ID, UsedTrafficBytes: 25}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&database.InternalSquad{UUID: "team", Name: "team"}).Error; err != nil {
		t.Fatal(err)
	}
	id := records[0].ID
	call := func(handler http.HandlerFunc, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"userIds":[%d],"extendDays":2,"fields":{"description":"updated"},"activeInternalSquads":["team"]}`, id)))
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body)
		}
	}
	call(h.BulkExtendExpirationDate, 204)
	call(h.BulkUpdate, 202)
	call(h.BulkUpdateSquads, 204)
	call(h.BulkResetTraffic, 202)
	call(h.BulkRevokeSubscription, 202)
	got, err := svc.GetByID(id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ExpireAt.Equal(expiry.AddDate(0, 0, 2)) || got.Description != "updated" || got.ShortUUID == "first" || len(got.ActiveInternalSquads) != 1 || got.Traffic == nil || got.Traffic.UsedTrafficBytes != 0 {
		t.Fatalf("unexpected bulk action result: %+v", got)
	}
	call(h.BulkDelete, 204)
	if _, err := svc.GetByID(id); err == nil {
		t.Fatal("selected user still exists")
	}
	other, err := svc.GetByID(records[1].ID)
	if err != nil || !other.ExpireAt.Equal(expiry) || other.Description != "" || other.ShortUUID != "second" || other.Traffic.UsedTrafficBytes != 25 {
		t.Fatalf("other user changed: %+v %v", other, err)
	}
}
