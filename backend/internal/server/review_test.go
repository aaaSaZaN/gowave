package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMissingComputedProfileReturnsNotFound(t *testing.T) {
	e := newProbeEnv(t)
	status, body := e.do("GET", "/api/config-profiles/"+uuid.NewString()+"/computed-config", nil)
	if status != 404 {
		t.Fatalf("missing computed config: %d %s", status, body)
	}
}

func TestNodeMaintenanceTokenScopes(t *testing.T) {
	admin := newProbeEnv(t)
	// A missing node reaches the handler without contacting a node or installing anything.
	node := "/api/nodes/" + uuid.NewString()
	for _, tc := range []struct {
		scope              string
		logs, check, apply bool
	}{
		{"nodes:logs", true, false, false},
		{"nodes:check-updates", false, true, false},
		{"nodes:apply-update", false, false, true},
		{"nodes:read", true, true, false},
		{"nodes:write", false, false, true},
		{"nodes:*", true, true, true},
		{"*", true, true, true},
		{"nodes:get", false, false, false},
		{"nodes:update", false, false, false},
		{"users:*", false, false, false},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			client := *admin
			client.t = t
			client.token = client.mustCreate("/api/tokens", map[string]any{
				"name": "node-maintenance", "expiresInDays": 1, "scopes": []string{tc.scope},
			}, "token")
			for _, request := range []struct {
				method, path string
				allowed      bool
			}{
				{"GET", node + "/logs?type=node&lines=10", tc.logs},
				{"GET", node + "/updates?repo=XTLS%2FXray-core", tc.check},
				{"POST", node + "/updates/apply", tc.apply},
				{"GET", "/api/system/updates/status", false},
			} {
				var body any
				if request.method == "POST" {
					body = map[string]any{}
				}
				status, data := client.do(request.method, request.path, body)
				if request.allowed {
					if status != http.StatusNotFound || !strings.Contains(string(data), "Node not found") {
						t.Errorf("%s %s did not reach node handler: %d %s", request.method, request.path, status, data)
					}
				} else if status != http.StatusForbidden {
					t.Errorf("%s %s: got %d, want 403", request.method, request.path, status)
				}
			}
		})
	}
}

func TestLegacyBulkActionStubsAreNotExposed(t *testing.T) {
	e := newProbeEnv(t)
	for _, suffix := range []string{"", "/reset-traffic", "/delete", "/status-modification", "/profile-modification", "/template-modification"} {
		status, body := e.do(http.MethodPost, "/api/users/bulk-actions"+suffix, nil)
		if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			t.Fatalf("obsolete bulk action %q: %d %s", suffix, status, body)
		}
	}
}

func TestHwidTopUsersReturnsRankedPage(t *testing.T) {
	e := newProbeEnv(t)
	if err := e.db.Exec("INSERT INTO users (id, username, short_uuid) VALUES (10, 'first', 'first'), (20, 'second', 'second')").Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Exec("INSERT INTO hwid_user_devices (hwid, user_id) VALUES ('a', 10), ('b', 20), ('c', 20)").Error; err != nil {
		t.Fatal(err)
	}
	for _, page := range []struct {
		start int
		id    int
		count int
	}{
		{start: 0, id: 20, count: 2},
		{start: 1, id: 10, count: 1},
	} {
		status, data := e.do(http.MethodGet, "/api/hwid/devices/top-users?size=1&start="+strconv.Itoa(page.start), nil)
		if status != http.StatusOK {
			t.Fatalf("page %d returned HTTP %d: %s", page.start, status, data)
		}
		var body struct {
			Response struct {
				Total int `json:"total"`
				Users []struct {
					ID           int `json:"id"`
					DevicesCount int `json:"devicesCount"`
				} `json:"users"`
			} `json:"response"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			t.Fatal(err)
		}
		if got := body.Response; got.Total != 2 ||
			len(got.Users) != 1 || got.Users[0].ID != page.id || got.Users[0].DevicesCount != page.count {
			t.Fatalf("page %d returned %+v", page.start, got)
		}
	}
}
