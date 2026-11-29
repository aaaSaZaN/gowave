package stubs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestDeviceAndSubscriptionStatsNormalizeUserAgents(t *testing.T) {
	db := testdb.Open(t)
	user := database.User{Username: "analytics", ShortUUID: "analytics"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	value := func(v string) *string { return &v }
	for _, device := range []database.HwidDevice{
		{HWID: "one", Platform: value("ios"), UserAgent: value("Happ/1")},
		{HWID: "two", Platform: value("ios"), UserAgent: value("Happ/2")},
		{HWID: "three", Platform: value("ios"), UserAgent: value("/unknown")},
		{HWID: "four", Platform: value("ios"), UserAgent: value("https://excluded")},
		{HWID: "five", Platform: nil, UserAgent: value("Other")},
	} {
		device.UserID = user.ID
		if err := db.Create(&device).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, agent := range []string{"Happ/1", "Happ 2", "Another", "Brand Name/3"} {
		record := database.UserSubscriptionRequestHistory{UserID: user.ID, UserAgent: value(agent), RequestAt: time.Now().UTC()}
		if err := db.Create(&record).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := NewHandler(db, "secret", 1, nil)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	h.GetHwidStats(w, request)
	type appCount struct {
		App   string `json:"app"`
		Count int    `json:"count"`
	}
	var hwid struct {
		Response struct {
			ByPlatform []struct {
				Platform string     `json:"platform"`
				Count    int        `json:"count"`
				ByApp    []appCount `json:"byApp"`
			} `json:"byPlatform"`
			Stats struct {
				Total int `json:"totalHwidDevices"`
			} `json:"stats"`
		} `json:"response"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &hwid) != nil {
		t.Fatalf("HWID stats: %d %s", w.Code, w.Body.String())
	}
	if hwid.Response.Stats.Total != 5 || len(hwid.Response.ByPlatform) != 1 || hwid.Response.ByPlatform[0].Count != 3 ||
		!reflect.DeepEqual(hwid.Response.ByPlatform[0].ByApp, []appCount{{"Happ", 2}, {"Unknown", 1}}) {
		t.Fatalf("unexpected HWID statistics: %+v", hwid.Response)
	}
	w = httptest.NewRecorder()
	h.GetSubHistoryStats(w, request)
	var history struct {
		Response struct {
			ByParsedApp []appCount `json:"byParsedApp"`
		} `json:"response"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &history) != nil ||
		!reflect.DeepEqual(history.Response.ByParsedApp, []appCount{{"Happ", 2}, {"Another", 1}, {"Brand Name", 1}}) {
		t.Fatalf("subscription stats: %d %s", w.Code, w.Body.String())
	}
}
