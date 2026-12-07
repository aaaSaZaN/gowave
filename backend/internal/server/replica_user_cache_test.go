package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/middleware"
	"gowave/internal/subscription"
	"gowave/internal/testdb"
)

func TestPostgresSubscriptionCacheRefreshesTwice(t *testing.T) {
	for _, mode := range []string{"solo", "replicated"} {
		t.Run(mode, func(t *testing.T) {
			writer := testdb.Open(t)
			dialect, ok := writer.Dialector.(*postgres.Dialector)
			if !ok {
				t.Skip("requires PostgreSQL")
			}
			expiry := time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC)
			external := database.ExternalSquad{UUID: "external", Name: "External", HwidSettings: `{"enabled":false}`}
			user := database.User{ShortUUID: "cached-user", Username: "first-user", Status: "ACTIVE",
				ExpireAt: expiry, TrafficLimitBytes: 100, TrafficLimitStrategy: "NO_RESET",
				VlessUUID: "11111111-1111-4111-8111-111111111111", ExternalSquadUUID: &external.UUID}
			profile := database.ConfigProfile{UUID: "profile", Name: "Cache test", Config: "{}"}
			create := func(row any) {
				t.Helper()
				if err := writer.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			create(&external)
			create(&user)
			create(&database.UserTraffic{ID: user.ID, UsedTrafficBytes: 10, LifetimeUsedTrafficBytes: 20})
			create(&profile)
			for _, name := range []string{"orange", "green", "blue"} {
				inbound := database.ConfigProfileInbound{UUID: name, Tag: name, Type: "vless", ProfileUUID: profile.UUID,
					RawInbound: `{"protocol":"vless","settings":{"decryption":"none"},"streamSettings":{"network":"tcp","security":"none"}}`}
				create(&inbound)
				create(&database.InternalSquad{UUID: name, Name: name})
				create(&database.InternalSquadInbound{InternalSquadUUID: name, InboundUUID: inbound.UUID})
				create(&database.Host{UUID: name, Remark: name, Address: name + ".example.test", Port: 443,
					ConfigProfileUUID: &profile.UUID, ConfigProfileInboundUUID: &inbound.UUID})
			}
			create(&database.InternalSquadMember{InternalSquadUUID: "orange", UserID: user.ID})

			type panel struct {
				name   string
				router http.Handler
				reads  int
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			start := func(name string, db *gorm.DB) *panel {
				t.Helper()
				handler := subscription.NewHandler(db, "sub.example.test", 100, time.Hour)
				permissions := middleware.NewAuthenticator("private-test-secret-at-least-32-characters", db)
				router := chi.NewRouter()
				router.Get("/api/sub/{shortUuid}/info", handler.GetSubscriptionInfo)
				p := &panel{name: name, router: router}
				if err := db.Callback().Query().Before("gorm:query").Register("test:subscription_cache_reads", func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						p.reads++
					}
				}); err != nil {
					t.Fatal(err)
				}
				conn, err := pgx.Connect(ctx, dialect.DSN)
				if err != nil {
					t.Fatal(err)
				}
				listener, stop := context.WithCancel(ctx)
				ready := make(chan struct{}, 1)
				done := make(chan struct{})
				t.Cleanup(func() { stop(); <-done })
				go func() {
					defer close(done)
					defer conn.Close(context.Background())
					_ = listenReplicaCaches(listener, conn, database.PostgresCacheOrigin(db), func(change replicaCacheChange) {
						change.invalidate(handler, permissions)
						if change.Scope == "all" {
							select {
							case ready <- struct{}{}:
							default:
							}
						}
					})
				}()
				select {
				case <-ready:
				case <-done:
					t.Fatalf("%s listener stopped before it was ready", name)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				return p
			}
			panels := []*panel{start("panel-a", writer)}
			if mode == "replicated" {
				replica, err := database.Init("postgres", dialect.DSN)
				if err != nil {
					t.Fatal(err)
				}
				pool, err := replica.DB()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { pool.Close() })
				panels = append(panels, start("panel-b", replica))
			}

			request := func(p *panel, shortUUID string) *httptest.ResponseRecorder {
				recorder := httptest.NewRecorder()
				p.router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/sub/"+shortUUID+"/info", nil))
				return recorder
			}
			read := func(t *testing.T, p *panel, field string) string {
				t.Helper()
				recorder := request(p, user.ShortUUID)
				var body struct {
					Response struct {
						User  map[string]json.RawMessage
						Links []string
					}
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK {
					t.Fatalf("%s HTTP %d: %s (%v)", p.name, recorder.Code, recorder.Body, err)
				}
				if field == "links" {
					if len(body.Response.Links) != 1 {
						t.Fatalf("%s returned %d links, want one", p.name, len(body.Response.Links))
					}
					return strings.Join(body.Response.Links, " ")
				}
				if field == "links-visible" {
					return strconv.FormatBool(len(body.Response.Links) > 0)
				}
				return string(body.Response.User[field])
			}
			for _, p := range panels {
				read(t, p, "username")
				read(t, p, "username")
				if p.reads != 1 {
					t.Fatalf("%s loaded the same user %d times while warming the cache", p.name, p.reads)
				}
			}

			tests := []struct {
				name, query, field string
				key                any
				values             [2]any
				want               [3]string
			}{
				{"username", "UPDATE users SET username = ? WHERE id = ?", "username", user.ID,
					[2]any{"second-user", "third-user"}, [3]string{`"first-user"`, `"second-user"`, `"third-user"`}},
				{"status", "UPDATE users SET status = ? WHERE id = ?", "userStatus", user.ID,
					[2]any{"DISABLED", "ACTIVE"}, [3]string{`"ACTIVE"`, `"DISABLED"`, `"ACTIVE"`}},
				{"expiry", "UPDATE users SET expire_at = ? WHERE id = ?", "expiresAt", user.ID,
					[2]any{expiry.AddDate(0, 0, 1), expiry.AddDate(0, 0, 2)}, [3]string{`"2090-01-01T00:00:00.000Z"`, `"2090-01-02T00:00:00.000Z"`, `"2090-01-03T00:00:00.000Z"`}},
				{"traffic limit", "UPDATE users SET traffic_limit_bytes = ? WHERE id = ?", "trafficLimitBytes", user.ID,
					[2]any{200, 300}, [3]string{`"100"`, `"200"`, `"300"`}},
				{"reset strategy", "UPDATE users SET traffic_limit_strategy = ? WHERE id = ?", "trafficLimitStrategy", user.ID,
					[2]any{"DAY", "WEEK"}, [3]string{`"NO_RESET"`, `"DAY"`, `"WEEK"`}},
				{"used traffic", "UPDATE user_traffic SET used_traffic_bytes = ? WHERE id = ?", "trafficUsedBytes", user.ID,
					[2]any{11, 12}, [3]string{`"10"`, `"11"`, `"12"`}},
				{"lifetime traffic", "UPDATE user_traffic SET lifetime_used_traffic_bytes = ? WHERE id = ?", "lifetimeTrafficUsedBytes", user.ID,
					[2]any{21, 22}, [3]string{`"20"`, `"21"`, `"22"`}},
				{"VLESS credential", "UPDATE users SET vless_uuid = ? WHERE id = ?", "links", user.ID,
					[2]any{"22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"},
					[3]string{"11111111-1111-4111-8111-111111111111@", "22222222-2222-4222-8222-222222222222@", "33333333-3333-4333-8333-333333333333@"}},
				{"squad membership", "UPDATE internal_squad_members SET internal_squad_uuid = ? WHERE user_id = ?", "links", user.ID,
					[2]any{"green", "blue"}, [3]string{"orange.example.test", "green.example.test", "blue.example.test"}},
				{"external squad settings", "UPDATE external_squads SET hwid_settings = ? WHERE uuid = ?", "links-visible", external.UUID,
					[2]any{`{"enabled":true}`, `{"enabled":false}`}, [3]string{"true", "false", "true"}},
				{"subscription ID", "UPDATE users SET short_uuid = ? WHERE id = ?", "shortUuid", user.ID,
					[2]any{"cached-second", "cached-third"}, [3]string{`"cached-user"`, `"cached-second"`, `"cached-third"`}},
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					matches := func(got, want string) bool {
						if tc.field == "links" && want != "" {
							return strings.Contains(got, want)
						}
						return got == want
					}
					for i, want := range tc.want {
						var oldID string
						if i > 0 {
							result := writer.Exec(tc.query, tc.values[i-1], tc.key)
							if result.Error != nil || result.RowsAffected != 1 {
								t.Fatalf("write %d changed %d rows: %v", i, result.RowsAffected, result.Error)
							}
							if tc.field == "shortUuid" {
								oldID, user.ShortUUID = user.ShortUUID, tc.values[i-1].(string)
							}
						}
						for _, p := range panels {
							deadline := time.Now().Add(time.Second)
							for attempt := 0; ; attempt++ {
								oldIDGone := oldID == "" || request(p, oldID).Code == http.StatusNotFound
								got := read(t, p, tc.field)
								fresh := oldIDGone && matches(got, want)
								if mode == "solo" && attempt == 0 && !fresh {
									t.Fatalf("%s first request after write %d got %q, want %q (old ID gone: %t)", p.name, i, got, want, oldIDGone)
								}
								if fresh {
									reads := p.reads
									if again := read(t, p, tc.field); matches(again, want) && p.reads == reads {
										break
									}
								}
								if time.Now().After(deadline) {
									t.Fatalf("%s after write %d did not cache %q (got %q, old ID gone: %t)", p.name, i, want, got, oldIDGone)
								}
								time.Sleep(5 * time.Millisecond)
							}
						}
					}
				})
			}
		})
	}
}
