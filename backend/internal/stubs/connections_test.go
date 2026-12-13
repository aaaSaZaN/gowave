package stubs

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"gowave/internal/database"
	"gowave/internal/jobs"
	"gowave/internal/nodes"
	"gowave/internal/testdb"
)

func TestConnectionJobResultCanBeReadByAnotherHandler(t *testing.T) {
	db := testdb.Open(t)
	agent := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/node/stats/get-users-ip-list" {
			t.Errorf("unexpected node path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.HasPrefix(r.Host, "localhost:") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"response":{"users":[{"userId":"123","ips":[{"ip":"192.0.2.15","lastSeen":"2026-11-29T00:00:00Z"}]}]}}`))
	}))
	defer agent.Close()
	addr, err := url.Parse(agent.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(addr.Port())
	if err != nil {
		t.Fatal(err)
	}
	node := database.Node{UUID: "connection-node", Name: "connection-node", Address: addr.Hostname(), Port: &port, IsConnected: true}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: agent.Certificate().Raw})
	client, err := nodes.NewNodeClient(ca, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	enqueue := NewHandler(db, "secret", 1, nil)
	read := NewHandler(db, "secret", 1, nil)
	worker := NewHandler(db, "secret", 1, nil, client)
	queue := jobs.New(db)
	worker.RegisterConnectionJobs(queue)
	router := chi.NewRouter()
	router.Post("/connections/by-user/{userId}", enqueue.ConnectionsByUser)
	router.Get("/connections/by-user/{jobId}", read.ConnectionsByUserResult)
	router.Post("/connections/by-node/{nodeUuid}", enqueue.ConnectionsByNode)
	router.Get("/connections/by-node/{jobId}", read.ConnectionsByNodeResult)
	request := func(method, path string) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	for _, test := range []struct {
		path, id, collection string
	}{{"/connections/by-user/", "123", "nodes"}, {"/connections/by-node/", node.UUID, "users"}} {
		var receipt struct {
			Response struct {
				JobID string `json:"jobId"`
			} `json:"response"`
		}
		if err := json.Unmarshal(request(http.MethodPost, test.path+test.id), &receipt); err != nil || receipt.Response.JobID == "" {
			t.Fatalf("job receipt: %+v (%v)", receipt, err)
		}
		result := func() connectionJobResult {
			t.Helper()
			var result struct {
				Response connectionJobResult `json:"response"`
			}
			if err := json.Unmarshal(request(http.MethodGet, test.path+receipt.Response.JobID), &result); err != nil {
				t.Fatal(err)
			}
			return result.Response
		}
		if pending := result(); pending.IsCompleted || pending.IsFailed {
			t.Fatalf("fresh job appears finished: %+v", pending)
		}
		if worked, err := queue.RunOne(t.Context()); !worked || err != nil {
			t.Fatalf("queue: worked=%v, err=%v", worked, err)
		}
		finished := result()
		var fields map[string]json.RawMessage
		var matches []struct {
			IPs []connectionIP `json:"ips"`
		}
		if !finished.IsCompleted || finished.IsFailed || json.Unmarshal(finished.Result, &fields) != nil ||
			json.Unmarshal(fields[test.collection], &matches) != nil || len(matches) != 1 || len(matches[0].IPs) != 1 || matches[0].IPs[0].IP != "192.0.2.15" {
			t.Fatalf("persisted result was not returned: %s", finished.Result)
		}
	}

	// A second node fails while the first still returns the user's connection.
	if err := db.Create(&database.Node{UUID: "failed-node", Name: "failed", Address: "localhost", Port: &port, IsConnected: true}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		timeout   time.Duration
		completed int
	}{
		{"partial", 70 * time.Second, 1},
		{"deadline", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queue.Register(connectionsByUser, func(ctx context.Context, job *database.Job) error {
				return worker.runConnectionsByUser(ctx, job, tc.timeout)
			})
			var receipt struct {
				Response struct{ JobID string }
			}
			if err := json.Unmarshal(request(http.MethodPost, "/connections/by-user/123"), &receipt); err != nil {
				t.Fatal(err)
			}
			if worked, err := queue.RunOne(t.Context()); !worked || err != nil {
				t.Fatalf("queue: worked=%v, err=%v", worked, err)
			}
			var status struct{ Response connectionJobResult }
			if err := json.Unmarshal(request(http.MethodGet, "/connections/by-user/"+receipt.Response.JobID), &status); err != nil {
				t.Fatal(err)
			}
			out := status.Response
			want := connectionProgress{Total: 2, Completed: tc.completed, Percent: 50 * tc.completed}
			if !out.IsCompleted || !out.IsFailed || out.Progress == nil || *out.Progress != want {
				t.Fatalf("unexpected terminal status: %+v, progress %+v", out, out.Progress)
			}
			var result struct {
				Success *bool
				Nodes   []userConnectionNode
			}
			if err := json.Unmarshal(out.Result, &result); err != nil || result.Success == nil || *result.Success || len(result.Nodes) != tc.completed {
				t.Fatalf("unexpected partial result: %s (%v)", out.Result, err)
			}
			if tc.completed > 0 && result.Nodes[0].NodeUUID != node.UUID {
				t.Fatalf("wrong node in partial result: %s", out.Result)
			}
		})
	}

	t.Run("user lookups use per-user targets", func(t *testing.T) {
		var r1, r2 struct{ Response struct{ JobID string } }
		if err := json.Unmarshal(request(http.MethodPost, "/connections/by-user/101"), &r1); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(request(http.MethodPost, "/connections/by-user/202"), &r2); err != nil {
			t.Fatal(err)
		}
		var j1, j2 database.Job
		if err := db.First(&j1, "id = ?", r1.Response.JobID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&j2, "id = ?", r2.Response.JobID).Error; err != nil {
			t.Fatal(err)
		}
		if j1.Target == j2.Target || j1.Target != connectionsByUser+":101" || j2.Target != connectionsByUser+":202" {
			t.Fatalf("expected distinct per-user targets, got %q and %q", j1.Target, j2.Target)
		}
	})

	t.Run("node lookup marks missing client and RPC errors as failed", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			nodeUUID string
			handler  *StubHandler
		}{
			{"rpc-error", "failed-node", worker},
			{"nil-client", node.UUID, NewHandler(db, "secret", 1, nil)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				q := jobs.New(db)
				tc.handler.RegisterConnectionJobs(q)
				db.Where("state = 'pending'").Delete(&database.Job{})
				var receipt struct{ Response struct{ JobID string } }
				if err := json.Unmarshal(request(http.MethodPost, "/connections/by-node/"+tc.nodeUUID), &receipt); err != nil {
					t.Fatal(err)
				}
				if worked, err := q.RunOne(t.Context()); !worked || err != nil {
					t.Fatalf("queue: worked=%v err=%v", worked, err)
				}
				var status struct{ Response connectionJobResult }
				if err := json.Unmarshal(request(http.MethodGet, "/connections/by-node/"+receipt.Response.JobID), &status); err != nil {
					t.Fatal(err)
				}
				if !status.Response.IsCompleted || !status.Response.IsFailed {
					t.Fatalf("expected failed completed status, got %+v", status.Response)
				}
				var payload struct{ Success *bool }
				if err := json.Unmarshal(status.Response.Result, &payload); err != nil || payload.Success == nil || *payload.Success {
					t.Fatalf("expected success=false in result: %s (%v)", status.Response.Result, err)
				}
			})
		}
	})
}
