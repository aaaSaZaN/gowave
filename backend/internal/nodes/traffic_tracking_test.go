package nodes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gowave/internal/database"
	"gowave/internal/testdb"

	"gorm.io/gorm"
)

func TestTrafficPeriodStart(t *testing.T) {
	at := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		now      time.Time
		resetDay int
		want     time.Time
	}{
		{at(2026, 10, 21, 12), 1, at(2026, 10, 1, 1)},
		{at(2026, 10, 21, 12), 25, at(2026, 9, 25, 1)},
		{at(2026, 10, 21, 12), 31, at(2026, 9, 30, 1)},
		{at(2026, 3, 1, 0), 1, at(2026, 2, 1, 1)},
		{at(2026, 2, 28, 5), 31, at(2026, 2, 28, 1)},
		{at(2026, 1, 10, 5), 15, at(2025, 12, 15, 1)},
		{at(2026, 10, 21, 12), 0, at(2026, 10, 1, 1)},
	} {
		if got := trafficPeriodStart(tc.now, tc.resetDay); !got.Equal(tc.want) {
			t.Errorf("trafficPeriodStart(%s, %d) = %s, want %s", tc.now, tc.resetDay, got, tc.want)
		}
	}
}

func createUsage(t *testing.T, db *gorm.DB, rows ...database.NodesUsageHistory) {
	t.Helper()
	for _, row := range rows {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestApplyTrackingStart(t *testing.T) {
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	for mode, want := range map[string]uint64{"": 500, TrackingStartKeep: 500, TrackingStartZero: 0, TrackingStartPeriod: 300} {
		t.Run("mode="+mode, func(t *testing.T) {
			db := testdb.Open(t)
			node := database.Node{UUID: "node", Name: "node", Address: "example.com", TrafficUsedBytes: 500, IsTrafficTrackingActive: true, TrafficResetDay: 10, NodeConsumptionMultiplier: 2_000_000_000}
			if err := db.Create(&node).Error; err != nil {
				t.Fatal(err)
			}
			createUsage(t, db,
				// Before the 01:00 reset on the 10th: the previous period.
				database.NodesUsageHistory{NodeUUID: "node", CreatedAt: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC), TotalBytes: 1000},
				database.NodesUsageHistory{NodeUUID: "node", CreatedAt: time.Date(2026, 10, 10, 1, 0, 0, 0, time.UTC), TotalBytes: 100},
				database.NodesUsageHistory{NodeUUID: "node", CreatedAt: time.Date(2026, 10, 20, 15, 0, 0, 0, time.UTC), TotalBytes: 50},
			)
			if err := applyTrackingStart(db, node.UUID, mode, false, now); err != nil {
				t.Fatal(err)
			}
			if err := db.Where("uuid = ?", node.UUID).First(&node).Error; err != nil {
				t.Fatal(err)
			}
			if node.TrafficUsedBytes != want {
				t.Fatalf("trafficUsedBytes = %d, want %d", node.TrafficUsedBytes, want)
			}
		})
	}
}

func patchNode(t *testing.T, handler *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.PatchNode(recorder, httptest.NewRequest(http.MethodPatch, "/api/nodes", strings.NewReader(body)))
	return recorder
}

func TestUpdateNodeTrafficTrackingStart(t *testing.T) {
	db := testdb.Open(t)
	node := database.Node{UUID: "node", Name: "node", Address: "example.com", TrafficUsedBytes: 500, TrafficResetDay: 1}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	periodStart := trafficPeriodStart(time.Now(), 1)
	createUsage(t, db,
		database.NodesUsageHistory{NodeUUID: "node", CreatedAt: periodStart.Add(-time.Hour), TotalBytes: 1000},
		database.NodesUsageHistory{NodeUUID: "node", CreatedAt: periodStart, TotalBytes: 70},
	)
	handler := NewHandler(NewService(db, nil))

	if recorder := patchNode(t, handler, `{"uuid":"node","isTrafficTrackingActive":true,"trafficTrackingStart":"bogus"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid trafficTrackingStart = %d: %s", recorder.Code, recorder.Body.String())
	}

	recorder := patchNode(t, handler, `{"uuid":"node","isTrafficTrackingActive":true,"trafficTrackingStart":"period"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH /api/nodes = %d: %s", recorder.Code, recorder.Body.String())
	}
	var res struct {
		Response struct {
			TrafficUsedBytes        uint64 `json:"trafficUsedBytes"`
			IsTrafficTrackingActive bool   `json:"isTrafficTrackingActive"`
		} `json:"response"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Response.IsTrafficTrackingActive || res.Response.TrafficUsedBytes != 70 {
		t.Fatalf("response = %+v, want tracking with 70 bytes", res.Response)
	}

	counterAfter := func(body string) uint64 {
		t.Helper()
		if recorder := patchNode(t, handler, body); recorder.Code != http.StatusOK {
			t.Fatalf("PATCH /api/nodes = %d: %s", recorder.Code, recorder.Body.String())
		}
		if err := db.Where("uuid = ?", node.UUID).First(&node).Error; err != nil {
			t.Fatal(err)
		}
		return node.TrafficUsedBytes
	}

	// The mode stays on the node and saving a tracked node leaves the counter alone.
	if used := counterAfter(`{"uuid":"node","name":"renamed"}`); used != 70 {
		t.Fatalf("plain update changed the counter to %d", used)
	}
	if node.TrafficTrackingStart == nil || *node.TrafficTrackingStart != TrackingStartPeriod {
		t.Fatalf("stored mode = %v, want period", node.TrafficTrackingStart)
	}
	if used := counterAfter(`{"uuid":"node","trafficTrackingStart":"keep"}`); used != 70 {
		t.Fatalf("keep changed the counter to %d", used)
	}
	if *node.TrafficTrackingStart != TrackingStartKeep {
		t.Fatalf("stored mode = %s, want keep", *node.TrafficTrackingStart)
	}

	// Changing the mode of a tracked node recounts it, repeating the mode does not.
	if used := counterAfter(`{"uuid":"node","trafficTrackingStart":"zero"}`); used != 0 {
		t.Fatalf("zero left the counter at %d", used)
	}
	if err := db.Model(&database.Node{}).Where("uuid = ?", "node").Update("traffic_used_bytes", 5).Error; err != nil {
		t.Fatal(err)
	}
	if used := counterAfter(`{"uuid":"node","trafficTrackingStart":"zero"}`); used != 5 {
		t.Fatalf("repeated zero moved the counter to %d", used)
	}
	if used := counterAfter(`{"uuid":"node","trafficTrackingStart":"period"}`); used != 70 {
		t.Fatalf("period set the counter to %d, want 70", used)
	}

	// An untracked node has no counter to recount.
	if used := counterAfter(`{"uuid":"node","isTrafficTrackingActive":false,"trafficTrackingStart":"zero"}`); used != 70 {
		t.Fatalf("untracked node counter changed to %d", used)
	}
}

func TestGetTrafficSummary(t *testing.T) {
	db := testdb.Open(t)
	for _, record := range []interface{}{
		&database.Node{UUID: "a", Name: "a", Address: "10.0.0.1", TrafficUsedBytes: 1},
		&database.Node{UUID: "b", Name: "b", Address: "10.0.0.2"},
		&database.NodesUsageHistory{NodeUUID: "a", CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), TotalBytes: 40},
		&database.NodesUsageHistory{NodeUUID: "a", CreatedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), TotalBytes: 2},
	} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	recorder := httptest.NewRecorder()
	NewHandler(NewService(db, nil)).GetTrafficSummary(recorder, httptest.NewRequest(http.MethodGet, "/api/nodes/traffic-summary", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/nodes/traffic-summary = %d: %s", recorder.Code, recorder.Body.String())
	}
	var res struct {
		Response struct {
			Nodes []struct {
				UUID                 string `json:"uuid"`
				LifetimeTrafficBytes int64  `json:"lifetimeTrafficBytes"`
			} `json:"nodes"`
		} `json:"response"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Response.Nodes) != 1 || res.Response.Nodes[0].UUID != "a" || res.Response.Nodes[0].LifetimeTrafficBytes != 42 {
		t.Fatalf("summary = %+v, want node a with 42 bytes", res.Response.Nodes)
	}
}

func TestNodeBulkActionsAndUpdateValidation(t *testing.T) {
	db := testdb.Open(t)
	n := database.Node{UUID: "target", Address: "edge.test", Name: "edge", TrafficUsedBytes: 123}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	service := NewService(db, nil)
	h := NewHandler(service)
	call := func(handler http.HandlerFunc, path, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("PATCH", path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", path, body, w.Code, want, w.Body)
		}
	}
	for _, path := range []string{"/bulk-actions", "/bulk-actions/update", "/bulk-actions/profile-modification"} {
		call(h.BulkActions, path, "{", 400)
	}
	for _, action := range []string{"disable", "reset_traffic"} {
		call(h.BulkActions, "/bulk-actions", `{"uuids":["target"],"action":"`+action+`"}`, 204)
	}
	for _, bad := range []string{`"isDisabled":false`, `"unknown":0`, `"name":null`, `"port":"bad"`, `"tags":42`, `"consumptionMultiplier":101`} {
		call(h.BulkActions, "/bulk-actions/update", `{"uuids":["target"],"fields":{`+bad+`}}`, 400)
	}
	call(h.BulkActions, "/bulk-actions/update", `{"uuids":["target"],"fields":{"countryCode":"NL","tags":["test"],"note":null,"nodeConsumptionMultiplier":1.5}}`, 204)
	call(h.BulkActions, "/bulk-actions/update", `{"uuids":["target","missing"],"fields":{"countryCode":"US"}}`, 400)
	call(h.BulkActions, "/bulk-actions/profile-modification", `{"uuids":["target"],"configProfile":{"activeConfigProfileUuid":"missing"}}`, 400)
	call(h.BulkActions, "/bulk-actions/profile-modification", `{"uuids":["target"],"configProfile":{}}`, 204)
	got, err := service.GetByUUID(n.UUID)
	if err != nil || !got.IsDisabled || got.TrafficUsedBytes != 0 || got.CountryCode != "NL" || got.NodeConsumptionMultiplier != 1500000000 {
		t.Fatalf("bulk update: %+v %v", got, err)
	}
	for _, body := range []string{"{", "{}", `{"uuid":"target","trafficTrackingStart":"invalid"}`} {
		call(h.UpdateNode, "/", body, 400)
	}
	call(h.UpdateNode, "/", `{"uuid":"missing"}`, 404)
	call(h.UpdateNode, "/", `{"uuid":"target","name":" Renamed ","address":" updated.test ","port":444,"countryCode":"FR","consumptionMultiplier":2,"nodeConsumptionMultiplier":1,"tags":["one"],"note":"test","trafficLimitBytes":800,"trafficResetDay":3,"notifyPercent":75,"ips":[],"integrationUuids":[],"configProfile":{}}`, 200)
	got, err = service.GetByUUID(n.UUID)
	if err != nil || got.Name != "Renamed" || got.Address != "updated.test" || got.TrafficLimitBytes != 800 || got.NotifyPercent != 75 || got.ConsumptionMultiplier != 2000000000 || strings.Join(got.Tags, ",") != "one" {
		t.Fatalf("node update: %+v %v", got, err)
	}
	call(h.BulkActions, "/bulk-actions", `{"uuids":["target"],"action":"enable"}`, 204)
	if got, err := service.GetByUUID(n.UUID); err != nil || got.IsDisabled {
		t.Fatalf("enable: %+v %v", got, err)
	}
}
