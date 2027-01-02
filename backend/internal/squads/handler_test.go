package squads

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gowave/internal/database"
	"gowave/internal/testdb"
	"net/http/httptest"
	"testing"
	"time"
)

func TestExternalSquadRemovalPreservesOtherMemberships(t *testing.T) {
	db := testdb.Open(t)
	router := chi.NewRouter()
	router.Delete("/api/external-squads/{uuid}/bulk-actions/remove-many-users", NewHandler(db).SquadBulkAction)
	first, second := uuid.NewString(), uuid.NewString()
	for _, squad := range []database.ExternalSquad{{UUID: first, Name: "first"}, {UUID: second, Name: "second"}} {
		if err := db.Create(&squad).Error; err != nil {
			t.Fatal(err)
		}
	}
	var ids []uint64
	for i, squadID := range []*string{&first, &second, nil} {
		user := database.User{Username: fmt.Sprintf("user%d", i), ShortUUID: fmt.Sprintf("user%d", i), ExpireAt: time.Now().UTC().Add(time.Hour), ExternalSquadUUID: squadID}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, user.ID)
	}
	payload, err := json.Marshal(map[string]interface{}{"userIds": ids})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("DELETE", "/api/external-squads/"+first+"/bulk-actions/remove-many-users", bytes.NewReader(payload)))
	status, body := w.Code, w.Body.String()
	if status >= 300 {
		t.Fatalf("remove: %d %s", status, body)
	}
	for i, want := range []*string{nil, &second, nil} {
		var user database.User
		if err := db.First(&user, ids[i]).Error; err != nil {
			t.Fatal(err)
		}
		if (want == nil) != (user.ExternalSquadUUID == nil) || (want != nil && user.ExternalSquadUUID != nil && *want != *user.ExternalSquadUUID) {
			t.Errorf("unexpected squad for user %d: %v", i, user.ExternalSquadUUID)
		}
	}
}

func TestExternalSquadOverridesAndOrdering(t *testing.T) {
	db := testdb.Open(t)
	h := NewHandler(db)
	for _, id := range []string{"first", "second"} {
		if err := db.Create(&database.ExternalSquad{UUID: id, Name: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{"{", 400}, {`{"uuid":"missing"}`, 404}, {`{"uuid":"first","responseHeadersRemove":42}`, 400},
		{`{"uuid":"first","name":" Renamed ","templates":[],"responseHeadersRemove":["header"],"hostOverrides":{"name":"custom"},"customRemarks":{"tag":"hello"}}`, 200},
		{`{"uuid":"first","subpageConfigUuid":null,"hostOverrides":null}`, 200},
	} {
		w := httptest.NewRecorder()
		h.UpdateExternalSquad(w, httptest.NewRequest("PATCH", "/", bytes.NewBufferString(tc.body)))
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body)
		}
	}
	var result database.ExternalSquad
	if err := db.First(&result, "uuid=?", "first").Error; err != nil {
		t.Fatal(err)
	}
	var remarks map[string]string
	if err := json.Unmarshal([]byte(result.CustomRemarks), &remarks); err != nil || remarks["tag"] != "hello" || result.Name != "Renamed" || result.HostOverrides != "" || len(result.ResponseHeadersRemove) != 1 {
		t.Fatalf("stored overrides: %+v %v", result, err)
	}
	w := httptest.NewRecorder()
	h.ReorderExternalSquads(w, httptest.NewRequest("POST", "/", bytes.NewBufferString(`{"items":[{"uuid":"first","viewPosition":3},{"uuid":"second","viewPosition":1}]}`)))
	var ordered struct {
		Response struct{ ExternalSquads []struct{ UUID string } }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ordered); err != nil || len(ordered.Response.ExternalSquads) != 2 || ordered.Response.ExternalSquads[0].UUID != "second" {
		t.Fatalf("order: %s", w.Body)
	}
}
