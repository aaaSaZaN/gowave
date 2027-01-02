package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"gowave/internal/database"
	"gowave/internal/jobs"
	"gowave/internal/keygen"
	"gowave/internal/testdb"
)

func rpcClient(reply func(*http.Request) (int, string)) *Client {
	return &Client{httpClient: &http.Client{Transport: nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
		code, body := reply(r)
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
}

func TestNodeReportsAndSessions(t *testing.T) {
	n := &database.Node{Address: "node.test"}
	client := rpcClient(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/node/stats/get-users-ip-list":
			return 200, `{"response":{"users":[{"userId":"31"},{"userId":12},{"userId":"bad"},{"userId":0}]}}`
		case "/node/stats/get-user-ip-list":
			var request struct{ UserID string }
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.UserID != "31" {
				t.Fatalf("user query: %+v, %v", request, err)
			}
			return 200, `{"response":{"ips":["192.0.2.1",{"ip":"::1","lastSeen":"yesterday"}]}}`
		case "/node/logs":
			if r.URL.Query().Get("type") != "xray" || r.URL.Query().Get("lines") != "500" {
				t.Errorf("default log query: %s", r.URL)
			}
			return 200, `{"response":{"logs":["started"]}}`
		case "/node/plugin/torrent-blocker/collect":
			return 201, `{"response":{"reports":[{"id":12}]}}`
		case "/node/stats/get-system-stats":
			return 201, `{"response":{"xrayInfo":{"uptime":88}}}`
		case "/node/stats/get-users-stats", "/node/stats/get-combined-stats":
			var body struct{ Reset *bool }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Reset == nil || *body.Reset != strings.HasSuffix(r.URL.Path, "users-stats") {
				t.Fatal("incorrect counter reset flag")
			}
			return 201, `{"response":{"users":[{"username":"31","uplink":42}],"inbounds":[{"inbound":"tcp","downlink":99}]}}`
		}
		t.Fatalf("unexpected call %s", r.URL)
		return 0, ""
	})
	if users, err := client.GetUsersIpList(n); err != nil || len(users) != 2 || users[0].UserID != 31 || users[1].UserID != 12 {
		t.Errorf("sessions: %+v %v", users, err)
	}
	if ips, err := client.GetUserIpList(n, "31"); err != nil || len(ips) != 2 || ips[0].IP != "192.0.2.1" || ips[1].LastSeen != "yesterday" {
		t.Errorf("IPs: %+v %v", ips, err)
	}
	if logs, err := client.GetLogs(n, "", 0); err != nil || len(logs) != 1 || logs[0] != "started" {
		t.Errorf("logs: %v %v", logs, err)
	}
	if reports, err := client.CollectTorrentReports(n); err != nil || len(reports) != 1 || string(reports[0]) != `{"id":12}` {
		t.Errorf("reports: %s %v", reports, err)
	}
	if stats, err := client.GetSystemStats(n); err != nil || stats.XrayInfo == nil || stats.XrayInfo.Uptime != 88 {
		t.Errorf("system stats: %+v %v", stats, err)
	}
	if users, err := client.GetUsersStats(n, true); err != nil || len(users) != 1 || users[0].Uplink != 42 {
		t.Errorf("user stats: %+v %v", users, err)
	}
	if stats, err := client.GetCombinedStats(n, false); err != nil || len(stats.Inbounds) != 1 || stats.Inbounds[0].Downlink != 99 {
		t.Errorf("combined stats: %+v %v", stats, err)
	}
}

func TestNodeRPCFailures(t *testing.T) {
	n := &database.Node{Address: "node.test"}
	for _, code := range []int{200, 503} {
		client := rpcClient(func(*http.Request) (int, string) { return code, "invalid JSON" })
		check := func(_ any, err error) {
			t.Helper()
			if err == nil || code == 503 && !strings.Contains(err.Error(), "503") {
				t.Errorf("unexpected error for HTTP %d: %v", code, err)
			}
		}
		check(client.GetLogs(n, "access", 5))
		check(client.GetUserIpList(n, "12"))
		check(client.GetUsersIpList(n))
		check(client.GetUsersStats(n, false))
		check(client.GetSystemStats(n))
		check(client.GetCombinedStats(n, false))
		check(client.CollectTorrentReports(n))
		check(client.CheckUpdates(n, ""))
		check(client.ApplyUpdate(n, nil))
		check(client.Call(t.Context(), n, "/node/check", nil))
	}
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{200, `{"response":{"success":false,"error":"denied"}}`, "denied"},
		{201, `{"response":{"success":false}}`, "rejected"},
		{500, "unavailable", "unavailable"},
	} {
		client := rpcClient(func(*http.Request) (int, string) { return tc.code, tc.body })
		for _, err := range []error{client.AddUser(n, AddUserRequestPayload{}), client.AddUsers(t.Context(), n, AddUsersRequestPayload{})} {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want %q, got %v", tc.want, err)
			}
		}
	}
	old := rpcClient(func(*http.Request) (int, string) { return 404, "" })
	if err := old.AddUsers(t.Context(), n, AddUsersRequestPayload{}); !errors.Is(err, ErrBulkUnsupported) {
		t.Errorf("legacy node: %v", err)
	}
}

func TestProfileAssignmentAndUserSync(t *testing.T) {
	db := testdb.Open(t)
	insert := func(record any) {
		t.Helper()
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	node := database.Node{UUID: "target", Name: "test", Address: "node.test", IsConnected: true}
	insert(&node)
	insert(&database.ConfigProfile{UUID: "profile", Name: "profile"})
	user := database.User{Username: "member", ShortUUID: "short", VlessUUID: "current", Status: "ACTIVE", TrojanPassword: "secret", SsPassword: "ss"}
	insert(&user)
	for _, id := range []string{"team1", "team2"} {
		insert(&database.InternalSquad{UUID: id, Name: id})
		insert(&database.InternalSquadMember{InternalSquadUUID: id, UserID: user.ID})
	}
	tags := []string{"vless", "trojan", "hysteria", "shadowsocks"}
	for _, tag := range append(tags, "other") {
		insert(&database.ConfigProfileInbound{UUID: tag, ProfileUUID: "profile", Tag: tag, Type: tag, RawInbound: "{}"})
		for _, id := range []string{"team1", "team2"} {
			insert(&database.InternalSquadInbound{InternalSquadUUID: id, InboundUUID: tag})
		}
	}
	var paths []string
	var added AddUserRequestPayload
	var removed RemoveUserRequestPayload
	client := rpcClient(func(r *http.Request) (int, string) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/node/handler/add-user":
			if err := json.NewDecoder(r.Body).Decode(&added); err != nil {
				t.Fatal(err)
			}
		case "/node/handler/remove-user":
			if err := json.NewDecoder(r.Body).Decode(&removed); err != nil {
				t.Fatal(err)
			}
		}
		return 200, `{"response":{"success":true}}`
	})
	svc := NewService(db, client)
	if err := svc.BulkUpdateConfigProfile([]string{"", "target", "target"}, strPtr("profile"), tags); err != nil {
		t.Fatal(err)
	}
	if err := svc.BulkUpdateConfigProfile([]string{"target", "missing"}, nil, nil); err == nil {
		t.Fatal("expected entire batch to roll back")
	}
	if err := svc.BulkUpdateConfigProfile([]string{"target"}, nil, tags); err == nil {
		t.Fatal("attached inbounds without a profile")
	}
	if err := svc.BulkUpdateConfigProfile([]string{"target"}, strPtr("missing"), nil); err == nil {
		t.Fatal("accepted nonexistent profile")
	}
	if active, err := svc.GetNodeActiveInboundTags(t.Context(), &node); err != nil || len(active) != 4 {
		t.Fatalf("lost prior assignment: %v, %v", active, err)
	}
	job := &database.Job{Target: "target", Payload: fmt.Sprintf(`{"id":%d,"previousUuid":"previous","vlessUuid":"current"}`, user.ID)}
	if err := svc.ApplyUserJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if len(added.Data) != 4 || deref(added.HashData.PrevVlessUUID) != "previous" {
		t.Fatalf("unexpected sync: %+v", added)
	}
	expected := map[string]string{"trojan": "secret", "hysteria": "current", "shadowsocks": "ss", "vless": "current"}
	for _, entry := range added.Data {
		tag, _ := entry["tag"].(string)
		key := "password"
		if tag == "vless" {
			key = "uuid"
		}
		if entry[key] != expected[tag] {
			t.Fatalf("unexpected credentials for %s", tag)
		}
		delete(expected, tag)
	}
	if len(expected) != 0 {
		t.Fatalf("missing tags: %v", expected)
	}
	if err := svc.BulkUpdateConfigProfile([]string{"target"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.ApplyUserJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if removed.Username != itoa(user.ID) {
		t.Fatalf("wrong removal: %+v", removed)
	}
	job.Payload = `{"id":987654,"vlessUuid":"deleted"}`
	if err := svc.ApplyUserJob(t.Context(), job); err != nil || removed.HashData.VlessUUID != "deleted" {
		t.Fatalf("deleted user: %+v %v", removed, err)
	}
	if err := svc.ApplyRetireJob(t.Context(), &database.Job{Payload: `{"address":"node.test"}`}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "/node/handler/add-user,/node/handler/remove-user,/node/handler/remove-user,/node/xray/stop" {
		t.Errorf("unexpected commands: %v", paths)
	}
}

func TestMetricsReplication(t *testing.T) {
	db := testdb.Open(t)
	n := database.Node{UUID: "shared", Name: "shared", Address: "shared.test"}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	leader, replica := NewService(db, nil), NewService(db, nil)
	leader.shareMetrics.Store(true)
	for _, online := range []int{9, 12} {
		m := sampleHotMetrics(1, 2)
		m.OnlineUsers = online
		leader.SetNodeMetrics(n.UUID, m)
		leader.publishLiveMetrics(t.Context(), &n)
		if err := replica.refreshLiveMetrics(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := replica.GetNodeMetrics(n.UUID); got == nil || got.OnlineUsers != online {
			t.Fatalf("expected %d online users, got %+v", online, got)
		}
	}
}

func TestResyncFallbackForLegacyNodes(t *testing.T) {
	db := testdb.Open(t)
	n := database.Node{UUID: "legacy", Name: "legacy", Address: "legacy.test", IsConnected: true}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	active := database.User{Username: "active", ShortUUID: "active", Status: "ACTIVE", VlessUUID: "key"}
	for _, row := range []*database.User{&active, {Username: "off", ShortUUID: "off", Status: "DISABLED"}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := NewService(db, rpcClient(func(r *http.Request) (int, string) {
		if r.URL.Path != "/node/handler/remove-users" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		return 404, ""
	}))
	for range 2 {
		service.SyncAllUsersToConnectedNodes()
	}
	var queued []database.Job
	if err := db.Find(&queued).Error; err != nil || len(queued) != 1 || queued[0].Kind != "user-resync" {
		t.Fatalf("expected one resync job: %v, %v", queued, err)
	}
	if err := service.ApplyUserResyncJob(t.Context(), &queued[0]); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("kind = ?", "user-sync").Find(&queued).Error; err != nil || len(queued) != 1 || queued[0].EntityID != itoa(active.ID) {
		t.Fatalf("expected per-user fallback: %v, %v", queued, err)
	}
}

func TestHealthLoopPollsEnabledNodesAndDrains(t *testing.T) {
	db := testdb.Open(t)
	n := database.Node{UUID: "online", Name: "online", Address: "online.test", IsConnected: true, NodeConsumptionMultiplier: 2000000000}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.Node{UUID: "disabled", Name: "disabled", Address: "disabled.test", IsDisabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	health, stats := make(chan struct{}, 1), make(chan struct{}, 1)
	signal := func(ch chan struct{}) {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	client := rpcClient(func(r *http.Request) (int, string) {
		if r.URL.Hostname() != "online.test" {
			t.Errorf("polled %s", r.URL)
		}
		switch r.URL.Path {
		case "/node/xray/healthcheck":
			signal(health)
			return 200, `{"response":{"isAlive":true,"xrayInternalStatusCached":true,"nodeVersion":"1","xrayVersion":"1"}}`
		case "/node/stats/get-system-stats":
			return 200, `{"response":{"xrayInfo":{"uptime":101},"plugins":{"torrentBlocker":{"reportsCount":1}}}}`
		case "/node/stats/get-users-stats":
			return 200, `{"response":{"users":[]}}`
		case "/node/stats/get-combined-stats":
			signal(stats)
			return 200, `{"response":{"inbounds":[{"inbound":"in","uplink":100}],"outbounds":[{"outbound":"out","uplink":5,"downlink":10}]}}`
		}
		return 404, ""
	})
	svc := NewService(db, client)
	svc.SetNodeMetrics(n.UUID, &NodeHotMetrics{Versions: &NodeVersionsResponse{}})
	svc.usage.PollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); svc.StartHealthCheckLoop(ctx) }()
	for _, ch := range []chan struct{}{health, stats} {
		select {
		case <-ch:
		case <-ctx.Done():
			<-done
			t.Fatal("node monitoring timed out")
		}
	}
	cancel()
	<-done
	var total uint64
	if err := db.Model(&database.NodesUsageHistory{}).Where("node_uuid=?", n.UUID).Select("SUM(total_bytes)").Scan(&total).Error; err != nil || total == 0 || total%15 != 0 {
		t.Fatalf("outbound usage: %d %v", total, err)
	}
	if got, err := svc.GetByUUID(n.UUID); err != nil || got.TrafficUsedBytes != 2*total {
		t.Fatalf("expected double the outbound usage: %+v %v", got, err)
	}
	if svc.monitoring || len(svc.checking) != 0 || len(svc.polling) != 0 {
		t.Fatal("monitoring did not drain")
	}
}

func TestNodeCommandResults(t *testing.T) {
	db := testdb.Open(t)
	node := database.Node{UUID: "target", Address: "edge.test", Name: "edge"}
	plugin := database.NodePlugin{UUID: "plugin", Name: "test", PluginConfig: `{"rules":["ext:local"]}`}
	node.ActivePluginUUID = &plugin.UUID
	for _, item := range []any{&plugin, &node, &database.SharedList{Name: "local", Config: `{"items":["::1"]}`}} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService(db, rpcClient(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/node/plugin/sync":
			body, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(body), `"items":["::1"]`) {
				t.Fatalf("unresolved plugin configuration: %s %v", body, err)
			}
			return 200, `{"response":{"accepted":true}}`
		case GeocheckPath:
			return 201, `{"response":{"image":"img","location":"test"}}`
		case "/node/plugin/torrent-blocker/collect":
			return 200, `{"response":{"reports":[{"actionReport":{"userId":"invalid"}},{"actionReport":{"userId":"99999"}}]}}`
		}
		return 404, ""
	}))
	for _, kind := range []string{"plugin-sync", "geocheck"} {
		lease := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
		job := database.Job{ID: kind, Kind: kind, State: "running", Target: node.UUID, LeaseUntil: &lease, Payload: `{"path":"/node/stats/get-geocheck"}`}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		if err := svc.ApplyCommandJob(t.Context(), &job); err != nil {
			t.Fatal(err)
		}
		if err := db.First(&job, "id=?", kind).Error; err != nil {
			t.Fatal(err)
		}
		var result struct {
			Accepted, Success bool
			Image             string
			RawReport         map[string]string
		}
		if err := json.Unmarshal([]byte(job.Result), &result); err != nil {
			t.Fatal(err)
		}
		if kind == "plugin-sync" && !result.Accepted {
			t.Fatal("plugin sync not accepted")
		}
		if kind == "geocheck" && (!result.Success || result.Image != "img" || result.RawReport["location"] != "test" || result.RawReport["image"] != "") {
			t.Fatal(job.Result)
		}
	}
	if err := svc.ApplyCollectJob(t.Context(), &database.Job{Target: node.UUID}); err != nil {
		t.Fatal(err)
	}
	var reports int64
	if err := db.Model(&database.TorrentBlockerReport{}).Count(&reports).Error; err != nil || reports != 0 {
		t.Fatalf("stored invalid reports: %d %v", reports, err)
	}
}

func TestNodeLogAndUpdateResponses(t *testing.T) {
	db := testdb.Open(t)
	if err := db.Create(&database.Node{UUID: "target", Name: "edge", Address: "edge.test"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code                 int
		data                 string
		log, check, apply    string
		checkCode, applyCode int
	}{
		{200, `{"response":{"version":"v2"}}`, `"logs":[]`, "v2", "v2", 200, 200},
		{409, `{"error":"Xray core is managed locally"}`, "[ERROR]", "409", "GW_NODE_LOCAL_CORE", 502, 409},
		{503, `{"error":"unavailable"}`, "[ERROR]", "503", "unavailable", 502, 502},
	} {
		svc := NewService(db, rpcClient(func(r *http.Request) (int, string) { return tc.code, tc.data }))
		h := NewHandler(svc)
		router := chi.NewRouter()
		router.Get("/{uuid}/logs", h.GetNodeLogs)
		router.Get("/{uuid}/updates", h.GetNodeUpdates)
		router.Post("/{uuid}/updates", h.ApplyNodeUpdate)
		router.Post("/{uuid}/restart", h.RestartNode)
		check := func(method, path, body string, status int, want string) {
			t.Helper()
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
			if w.Code != status || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s %s: %d %s", method, path, w.Code, w.Body)
			}
		}
		check("GET", "/target/logs?lines=10", "", 200, tc.log)
		check("GET", "/target/updates", "", tc.checkCode, tc.check)
		check("POST", "/target/updates", "{}", tc.applyCode, tc.apply)
		check("POST", "/target/updates", "{", 400, "invalid body")
		check("POST", "/missing/restart", "", 404, "Node not found")
	}
}

func TestQueuedJobsRecheckNodeState(t *testing.T) {
	db := testdb.Open(t)
	for _, id := range []string{"offline", "disabled"} {
		node := database.Node{UUID: id, Name: id, Address: id + ".test", IsDisabled: id == "disabled"}
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(db, nil)
	ctx := t.Context()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.ApplyUserJob(cancelled, &database.Job{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled sync: %v", err)
	}
	if err := s.ApplyNodeJob(cancelled, &database.Job{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled start: %v", err)
	}
	for _, id := range []string{"missing", "disabled"} {
		job := &database.Job{Kind: "node-start", Target: id}
		if err := s.ApplyUserJob(ctx, &database.Job{Target: id}); err != nil {
			t.Errorf("sync %s: %v", id, err)
		}
		if err := s.ApplyNodeJob(ctx, job); err != nil {
			t.Errorf("start %s: %v", id, err)
		}
		for _, payload := range []string{`{"expected":"revision"}`, "{"} {
			job.Payload = payload
			var permanent *jobs.PermanentError
			if err := s.ApplyNodeJob(ctx, job); !errors.As(err, &permanent) {
				t.Errorf("expected permanent failure for %s %q, got %v", id, payload, err)
			}
		}
	}
	if err := s.ApplyUserJob(ctx, &database.Job{Target: "offline"}); err == nil || err.Error() != "node offline" {
		t.Errorf("offline sync: %v", err)
	}
	stop := &database.Job{Kind: "node-stop", Target: "disabled"}
	if err := s.ApplyNodeJob(ctx, stop); err == nil || err.Error() != "node client unavailable" {
		t.Errorf("stop without credentials: %v", err)
	}
	calls := 0
	status := http.StatusConflict
	s = NewService(db, rpcClient(func(r *http.Request) (int, string) {
		calls++
		if r.URL.Path != "/node/xray/stop" || r.URL.Hostname() != "disabled.test" {
			t.Errorf("unexpected stop %s", r.URL)
		}
		return status, ""
	}))
	if err := s.ApplyNodeJob(ctx, &database.Job{Kind: "node-stop", Target: "offline"}); err != nil || calls != 0 {
		t.Fatalf("stale stop made %d calls: %v", calls, err)
	}
	if err := s.ApplyNodeJob(ctx, stop); err == nil || err.Error() != "node rejected stop" {
		t.Errorf("stop rejection: %v", err)
	}
	status = http.StatusOK
	if err := s.ApplyNodeJob(ctx, stop); err != nil || calls != 2 {
		t.Errorf("stop retry made %d total calls: %v", calls, err)
	}
}

func TestClientReloadAfterRestore(t *testing.T) {
	db := testdb.Open(t)
	s := NewService(db, nil)
	if s.Client() != nil {
		t.Fatal("client available without keys")
	}
	keygen.NewService(db)
	first := s.Client()
	if first == nil || s.Client() != first {
		t.Fatal("client was not cached after key generation")
	}
	s.ResetClient()
	if next := s.Client(); next == nil || next == first {
		t.Fatal("expected a fresh client after restore")
	}
}
