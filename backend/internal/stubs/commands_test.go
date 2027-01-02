package stubs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"gowave/internal/database"
	"gowave/internal/nodes"
	"gowave/internal/testdb"
)

func commandRequest(t *testing.T, handler http.HandlerFunc, method, path, body string, status int) json.RawMessage {
	t.Helper()
	r := chi.NewRouter()
	r.Method(method, "/{uuid}", handler)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, "/"+path, strings.NewReader(body)))
	if w.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if status >= 400 || status == 204 {
		return nil
	}
	var result struct{ Response json.RawMessage }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Response == nil {
		t.Fatalf("invalid response: %s", w.Body)
	}
	return result.Response
}

func TestNodeCommandValidationAndTargeting(t *testing.T) {
	db := testdb.Open(t)
	h := &StubHandler{db: db}
	for _, id := range []string{"a", "b", "off"} {
		if err := db.Create(&database.Node{UUID: id, Name: id, Address: id + ".test", IsDisabled: id == "off"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ selector, path string }{
		{`{"command":"blockIps","ips":[{"ip":"192.0.2.1","timeout":60}]}`, "plugin/nftables/block-ips"},
		{`{"command":"unblockIps","ips":["::1"]}`, "plugin/nftables/unblock-ips"},
		{`{"command":"recreateTables"}`, "plugin/nftables/recreate-tables"},
		{`{"by":"userIds","userIds":[42]}`, "handler/drop-users-connections"},
		{`{"by":"ipAddresses","ipAddresses":["::1"]}`, "handler/drop-ips"},
		{`{"by":"userIds","userIds":[]}`, ""},
		{`{"by":"ipAddresses","ipAddresses":["bad"]}`, ""},
		{`{"by":"other"}`, ""},
		{`{"command":"blockIps","ips":[{"ip":"::1","timeout":-1}]}`, ""},
		{`{"command":"unblockIps","ips":["bad"]}`, ""},
		{`{"command":"unknown"}`, ""},
	} {
		key, handler := "command", h.ExecuteNodePlugin
		if strings.Contains(tc.selector, `"by"`) {
			key, handler = "dropBy", h.DropConnections
		}
		body := fmt.Sprintf(`{"%s":%s,"targetNodes":{"target":"specificNodes","nodeUuids":["a"]}}`, key, tc.selector)
		if tc.path == "" {
			commandRequest(t, handler, "POST", "execute", body, 400)
			continue
		}
		commandRequest(t, handler, "POST", "execute", body, 204)
		var job database.Job
		if err := db.Where("target = ?", "a").Order("created_at desc").First(&job).Error; err != nil {
			t.Fatal(err)
		}
		var cmd nodes.Command
		if err := json.Unmarshal([]byte(job.Payload), &cmd); err != nil || cmd.Path != "/node/"+tc.path {
			t.Fatalf("wrong command: %s", job.Payload)
		}
		if tc.path == "handler/drop-users-connections" && !strings.Contains(job.Payload, `"userIds":["42"]`) {
			t.Fatal(job.Payload)
		}
		if err := db.Delete(&job).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{`{}`, `{"target":"specificNodes"}`, `{"target":"specificNodes","nodeUuids":["a","off"]}`} {
		commandRequest(t, h.ExecuteNodePlugin, "POST", "execute", `{"command":{"command":"recreateTables"},"targetNodes":`+target+"}", 400)
	}
	commandRequest(t, h.ExecuteNodePlugin, "POST", "execute", `{"command":{"command":"recreateTables"},"targetNodes":{"target":"allNodes"}}`, 204)
	var targets []string
	if err := db.Model(&database.Job{}).Order("target").Pluck("target", &targets).Error; err != nil || strings.Join(targets, ",") != "a,b" {
		t.Fatalf("unexpected targets %v: %v", targets, err)
	}
}

func TestPluginAndSharedListSync(t *testing.T) {
	db := testdb.Open(t)
	h := &StubHandler{db: db}
	if err := db.Create(&database.SharedList{Name: "office"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "other"} {
		plugin := database.NodePlugin{UUID: id, Name: id, PluginConfig: `{"rules":["ext:office-other"]}`}
		if err := db.Create(&plugin).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&database.Node{UUID: id, Name: id, Address: id + ".test", ActivePluginUUID: &id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	updated := commandRequest(t, h.UpdateNodePlugin, "PATCH", "plugin", `{"uuid":"first","name":" Renamed ","pluginConfig":{"nested":[{"ips":"ext:office"}]}}`, 200)
	if !strings.Contains(string(updated), `"name":"Renamed"`) {
		t.Fatal(string(updated))
	}
	commandRequest(t, h.UpdateNodePlugin, "PATCH", "plugin", `{"uuid":"missing"}`, 404)
	commandRequest(t, h.SyncNodePlugin, "POST", "sync", `{"uuid":"first"}`, 200)
	commandRequest(t, h.SyncSharedLists, "POST", "sync", `{"name":"office"}`, 204)
	commandRequest(t, h.SyncSharedLists, "POST", "sync", `{"name":"missing"}`, 400)
	commandRequest(t, h.SyncSharedLists, "POST", "sync", "{}", 400)
	var queued []database.Job
	if err := db.Find(&queued).Error; err != nil || len(queued) != 3 {
		t.Fatalf("got %d sync jobs: %v", len(queued), err)
	}
	for _, job := range queued {
		if job.Kind != "plugin-sync" || job.Target != "first" {
			t.Fatalf("unexpected job: %+v", job)
		}
	}
	for _, key := range []string{"items", "nodePlugins"} {
		result := commandRequest(t, h.ReorderNodePlugins, "POST", "order", fmt.Sprintf(`{"%s":[{"uuid":"first","viewPosition":2},{"uuid":"other","viewPosition":1}]}`, key), 200)
		var list struct{ NodePlugins []struct{ UUID string } }
		if err := json.Unmarshal(result, &list); err != nil || len(list.NodePlugins) != 2 || list.NodePlugins[0].UUID != "other" {
			t.Fatal(string(result))
		}
	}
}

func TestIntegrationRestartAndRemoval(t *testing.T) {
	db := testdb.Open(t)
	h := &StubHandler{db: db}
	for _, body := range []string{`{}`, `{"name":"valid"}`, `{"name":"valid","config":null}`, `{"name":"valid","config":[]}`, `{"name":"valid","description":"` + strings.Repeat("x", 256) + `","config":{}}`} {
		commandRequest(t, h.CreateNodeIntegration, "POST", "integration", body, 400)
	}
	raw := commandRequest(t, h.CreateNodeIntegration, "POST", "integration", `{"name":"example","config":{"version":1}}`, 201)
	var item struct{ UUID string }
	if err := json.Unmarshal(raw, &item); err != nil || item.UUID == "" {
		t.Fatal(string(raw))
	}
	keep := uuid.NewString()
	for _, id := range []string{"enabled", "disabled", "unrelated"} {
		ids := database.StringArray{keep}
		if id != "unrelated" {
			ids = append(ids, item.UUID)
		}
		if err := db.Create(&database.Node{UUID: id, Name: id, Address: id + ".test", IsDisabled: id == "disabled", IntegrationUUIDs: ids}).Error; err != nil {
			t.Fatal(err)
		}
	}
	result := commandRequest(t, h.UpdateNodeIntegration, "PATCH", "integration", fmt.Sprintf(`{"uuid":%q,"description":"new","restartNodes":true}`, item.UUID), 200)
	if !strings.Contains(string(result), `"version":1`) {
		t.Fatal(string(result))
	}
	var jobs []database.Job
	if err := db.Find(&jobs).Error; err != nil || len(jobs) != 1 || jobs[0].Target != "enabled" || jobs[0].Kind != "node-start" {
		t.Fatalf("restart jobs: %+v %v", jobs, err)
	}
	commandRequest(t, h.DeleteNodeIntegration, "DELETE", item.UUID, "", 204)
	commandRequest(t, h.DeleteNodeIntegration, "DELETE", item.UUID, "", 400)
	var records []database.Node
	if err := db.Find(&records).Error; err != nil || len(records) != 3 {
		t.Fatalf("nodes after deletion: %v", err)
	}
	for _, n := range records {
		if len(n.IntegrationUUIDs) != 1 || n.IntegrationUUIDs[0] != keep {
			t.Fatalf("remaining integrations: %v", n.IntegrationUUIDs)
		}
	}
}

func TestNodeTrafficAndReportFilters(t *testing.T) {
	db := testdb.Open(t)
	h := &StubHandler{db: db}
	node := database.Node{UUID: "edge", Name: "Amsterdam", Address: "edge.test"}
	user := database.User{Username: "member", ShortUUID: "short"}
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, record := range []any{&node, &user} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		stamp := at.Add(time.Duration(i) * time.Hour)
		if err := db.Create(&database.TorrentBlockerReport{NodeID: node.ID, UserID: user.ID, CreatedAt: stamp, Report: fmt.Sprintf(`{"actionReport":{"ip":"192.0.2.%d"}}`, i)}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&database.NodesUserUsageHistory{NodeID: node.ID, UserID: user.ID, CreatedAt: stamp, TotalBytes: 25}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for filter, want := range map[string]int{
		`[{"id":"userId","value":"invalid"}]`:                                      0,
		`[{"id":"createdAt","value":"invalid"}]`:                                   0,
		`[{"id":"createdAt","value":"2026-01-01T12:00:00Z"}]`:                      1,
		`[{"id":"report.actionReport.ip","value":"192.0.2.1"}]`:                    1,
		`[{"id":"node.uuid","value":"ed"},{"id":"node.name","value":"Amsterdam"}]`: 2,
		fmt.Sprintf(`[{"id":"nodeId","value":%d}]`, node.ID):                       2,
	} {
		q := url.Values{"filters": {filter}, "filterModes": {`{"node.name":"equals"}`}, "sorting": {`[{"id":"id","desc":true}]`}, "size": {"1"}}
		w := httptest.NewRecorder()
		h.GetTorrentBlockerReports(w, httptest.NewRequest("GET", "/?"+q.Encode(), nil))
		var res struct {
			Response struct {
				Total   int
				Records []struct{ ID int }
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 200 || res.Response.Total != want || len(res.Response.Records) != min(want, 1) {
			t.Errorf("%s: %s", filter, w.Body)
		}
	}
	for _, threshold := range []int{50, 51} {
		w := httptest.NewRecorder()
		h.GetBandwidthNodesUsage(w, httptest.NewRequest("POST", fmt.Sprintf("/?start=2026-01-01&end=2026-01-01&minTotalBytes=%d", threshold), strings.NewReader(`{"nodesUuids":["edge"]}`)))
		if strings.Contains(w.Body.String(), `"totalBytes":50`) != (threshold == 50) {
			t.Errorf("threshold %d: %s", threshold, w.Body)
		}
	}
	commandRequest(t, h.TruncateTorrentBlockerReports, "DELETE", "reports", "", 204)
	var remaining int64
	if err := db.Model(&database.TorrentBlockerReport{}).Count(&remaining).Error; err != nil || remaining != 0 {
		t.Errorf("reports remaining %d: %v", remaining, err)
	}
}

func TestBandwidthSeriesIncludeEmptyDays(t *testing.T) {
	db := testdb.Open(t)
	h := &StubHandler{db: db}
	node := database.Node{UUID: "edge", Name: "edge", Address: "edge.test"}
	user := database.User{Username: "alice", ShortUUID: "short"}
	for _, record := range []any{&node, &user} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, total := range []uint64{100, 200} {
		stamp := time.Date(2026, 1, 1+i*2, 12, 0, 0, 0, time.UTC)
		if err := db.Create(&database.NodesUsageHistory{NodeUUID: node.UUID, CreatedAt: stamp, TotalBytes: total}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&database.NodesUserUsageHistory{NodeID: node.ID, UserID: user.ID, CreatedAt: stamp, TotalBytes: total}).Error; err != nil {
			t.Fatal(err)
		}
	}
	router := chi.NewRouter()
	router.Get("/nodes", h.GetBandwidthStatsNodes)
	router.Get("/users/{userId}", h.GetBandwidthStatsUsers)
	router.Get("/nodes/{uuid}", h.GetBandwidthStatsNodeUsers)
	for _, path := range []string{"/nodes", "/users/short", "/nodes/edge"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path+"?start=2026-01-01&end=2026-01-03", nil))
		var result struct {
			Response struct {
				SparklineData []int
				Series        []struct {
					Data  []int
					Total int
				}
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || fmt.Sprint(result.Response.SparklineData) != "[100 0 200]" {
			t.Errorf("%s: %s", path, w.Body)
		}
		if path != "/nodes/edge" && (len(result.Response.Series) != 1 || result.Response.Series[0].Total != 300 || fmt.Sprint(result.Response.Series[0].Data) != "[100 0 200]") {
			t.Errorf("series %s: %s", path, w.Body)
		}
	}
}

func TestLastSeenUsesUTCForSecondsAndMilliseconds(t *testing.T) {
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, input := range []any{stamp, stamp.Unix(), stamp.UnixMilli(), float64(stamp.Unix()), float64(stamp.UnixMilli()), "2026-01-01T03:00:00+03:00"} {
		if got := formatLastSeen(input); got != "2026-01-01T00:00:00Z" {
			t.Errorf("%v: %s", input, got)
		}
	}
}
