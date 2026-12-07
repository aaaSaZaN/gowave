package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/testdb"
)

type nodeRoundTrip func(*http.Request) (*http.Response, error)

func (f nodeRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStartConfigIncludesUsersAcrossQueryPages(t *testing.T) {
	db := testdb.Open(t)
	profile := database.ConfigProfile{UUID: "start-profile", Name: "start profile", Config: `{"inbounds":[{"tag":"ss","protocol":"shadowsocks","settings":{"method":"2022-blake3-aes-128-gcm"}},{"tag":"other","protocol":"vless"},{"tag":"api","protocol":"dokodemo-door"}]}`}
	inbound := database.ConfigProfileInbound{UUID: "start-inbound", ProfileUUID: profile.UUID, Tag: "ss", Type: "shadowsocks"}
	squad := database.InternalSquad{UUID: "start-squad", Name: "start squad"}
	for _, record := range []interface{}{&profile, &inbound, &squad, &database.InternalSquadInbound{InternalSquadUUID: squad.UUID, InboundUUID: inbound.UUID}} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	users := make([]database.User, startConfigUserBatch+2)
	for i := range users {
		name := fmt.Sprintf("start-%08d", i)
		users[i] = database.User{Username: name, ShortUUID: name, Status: "ACTIVE", VlessUUID: name, SsPassword: "secret"}
	}
	users[1].Status = "DISABLED"
	if err := db.CreateInBatches(users, 100).Error; err != nil {
		t.Fatal(err)
	}
	members := make([]database.InternalSquadMember, len(users))
	for i, user := range users {
		members[i] = database.InternalSquadMember{InternalSquadUUID: squad.UUID, UserID: user.ID}
	}
	if err := db.CreateInBatches(members, 100).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(db, nil)
	group, leader := s.joinStartGroup(profile.UUID, []string{"ss"})
	other, secondLeader := s.joinStartGroup(profile.UUID, []string{"other"})
	if !leader || secondLeader || group != other {
		t.Fatal("concurrent starts of the profile did not share preparation")
	}
	s.prepareStartGroup(t.Context(), profile.UUID, group)
	if group.err != nil {
		t.Fatal(group.err)
	}
	prepared := group.prepared
	config, hashes, err := prepared.forNode([]string{"ss"})
	if err != nil {
		t.Fatal(err)
	}
	settings := config["inbounds"].([]interface{})[0].(map[string]interface{})["settings"].(map[string]interface{})
	data, err := json.Marshal(settings["clients"])
	if err != nil {
		t.Fatal(err)
	}
	var clients []map[string]string
	if err := json.Unmarshal(data, &clients); err != nil {
		t.Fatal(err)
	}
	if len(clients) != len(users)-1 || hashes["inbounds"].([]map[string]interface{})[0]["usersCount"] != len(clients) {
		t.Fatalf("serialized %d clients, want %d", len(clients), len(users)-1)
	}
	if clients[1]["id"] != users[2].VlessUUID || clients[len(clients)-1]["id"] != users[len(users)-1].VlessUUID || clients[0]["password"] != "c2VjcmV0" {
		t.Fatal("client order, active status filter or Shadowsocks credential changed")
	}
	otherConfig, otherHashes, err := prepared.forNode([]string{"other"})
	if err != nil {
		t.Fatal(err)
	}
	otherInbounds := otherConfig["inbounds"].([]interface{})
	if len(otherInbounds) != 2 || otherInbounds[0].(map[string]interface{})["tag"] != "other" || otherInbounds[1].(map[string]interface{})["tag"] != "api" ||
		otherHashes["emptyConfig"] == hashes["emptyConfig"] {
		t.Fatalf("node did not get its own inbounds and hash: %+v", otherConfig)
	}
	if err := db.Model(&database.User{}).Where("id = ?", users[0].ID).Update("status", "EXPIRED").Error; err != nil {
		t.Fatal(err)
	}
	later, err := s.prepareStartProfile(t.Context(), profile.UUID, []string{"ss"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if later == prepared || len(later.users[0].clients) != len(clients)-1 {
		t.Fatal("a later node lease reused the old user snapshot")
	}
}

func TestStartNodeClearsConnectingOnPreparationFailure(t *testing.T) {
	for _, scenario := range []string{"config expansion", "user population", "integration lookup", "integration decoding", "plugin generation", "plugin rejection"} {
		t.Run(scenario, func(t *testing.T) {
			db := testdb.Open(t)
			node := database.Node{UUID: "node", Name: "node", Address: "example.com"}
			profile := database.ConfigProfile{UUID: "profile", Name: "profile", Config: `{}`}
			plugin := database.NodePlugin{UUID: "plugin", Name: "plugin", PluginConfig: `{}`}
			switch scenario {
			case "config expansion":
				profile.Config = `invalid JSON`
				node.ActiveConfigProfileUUID = &profile.UUID
			case "user population":
				profile.Config = `{"inbounds":[{"tag":"test","protocol":"vless"}]}`
				node.ActiveConfigProfileUUID = &profile.UUID
				if err := db.Callback().Query().Before("gorm:query").Register("test:fail-user-query", func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						tx.AddError(errors.New("user population failed"))
					}
				}); err != nil {
					t.Fatal(err)
				}
			case "integration lookup", "integration decoding":
				node.IntegrationUUIDs = database.StringArray{"11111111-1111-4111-8111-111111111111"}
				if scenario == "integration decoding" {
					if err := db.Create(&database.Integration{UUID: "11111111-1111-4111-8111-111111111111", Name: "integration", Config: `invalid JSON`}).Error; err != nil {
						t.Fatal(err)
					}
				}
			case "plugin generation", "plugin rejection":
				node.ActivePluginUUID = &plugin.UUID
				if scenario == "plugin generation" {
					plugin.PluginConfig = `invalid JSON`
				}
			}
			for _, record := range []interface{}{&profile, &plugin, &node} {
				if err := db.Create(record).Error; err != nil {
					t.Fatal(err)
				}
			}
			client := &Client{httpClient: &http.Client{Transport: nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/node/plugin/sync" || scenario != "plugin rejection" {
					t.Fatalf("unexpected request %s", r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}}
			ok, err := NewService(db, client).StartNode(&node, false)
			if ok || err == nil {
				t.Fatalf("preparation succeeded: %v, %v", ok, err)
			}
			if err := db.Where("uuid = ?", node.UUID).First(&node).Error; err != nil {
				t.Fatal(err)
			}
			if node.IsConnecting {
				t.Fatal("node remained connecting after failed preparation")
			}
		})
	}
}

func TestRepeatedHealthChecksDeduplicateStartJobs(t *testing.T) {
	db := testdb.Open(t)
	node := database.Node{UUID: "node", Name: "node", Address: "example.com"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	client := &Client{httpClient: &http.Client{Transport: nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"response":{"isAlive":false}}`))}, nil
	})}}
	service := NewService(db, client)
	minute := time.Now().Unix() / 60
	for i := 0; i < 3; i++ {
		service.CheckNodeHealth(&node)
	}
	if time.Now().Unix()/60 != minute {
		t.Skip("health checks crossed a minute boundary")
	}
	var count int64
	if err := db.Model(&database.Job{}).Where("kind = ?", "node-start").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("enqueued %d jobs for the same minute", count)
	}
}

func TestReadInboundClientsKeysetPaginationAcrossMultipleBatches(t *testing.T) {
	db := testdb.Open(t)
	profile := database.ConfigProfile{UUID: "prof-page", Name: "page", Config: "{}"}
	inbound := database.ConfigProfileInbound{UUID: "ib-page", ProfileUUID: profile.UUID, Tag: "vless-main", Type: "vless", RawInbound: "{}"}
	sqMain := database.InternalSquad{UUID: "sq-main", Name: "main"}
	sqOther := database.InternalSquad{UUID: "sq-other", Name: "other"}
	for _, row := range []interface{}{&profile, &inbound, &sqMain, &sqOther, &database.InternalSquadInbound{InternalSquadUUID: sqMain.UUID, InboundUUID: inbound.UUID}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	const wantActive = 1150
	if db.Dialector.Name() == "postgres" {
		// Cross the 5000-row PostgreSQL keyset page size too.
		const pgActive = 5300
		if err := db.Exec(`INSERT INTO users (short_uuid, username, status, expire_at, vless_uuid)
			SELECT 'pg_' || g, 'pg_' || g, CASE WHEN g <= ? THEN 'ACTIVE' ELSE 'DISABLED' END, now() + interval '1 day',
			       lpad(g::text, 8, '0') || '-0000-4000-8000-000000000000'
			FROM generate_series(1, ?) g`, pgActive, pgActive+100).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO internal_squad_members (internal_squad_uuid, user_id) SELECT 'sq-main', id FROM users`).Error; err != nil {
			t.Fatal(err)
		}
		got, err := readInboundClients(db, profile.UUID, inbound.Tag, "vless", map[string]interface{}{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.clients) != pgActive {
			t.Fatalf("got %d clients, want %d", len(got.clients), pgActive)
		}
		seen := make(map[string]struct{}, pgActive)
		for _, c := range got.clients {
			if _, dup := seen[c.ID]; dup {
				t.Fatalf("duplicate client %s", c.ID)
			}
			seen[c.ID] = struct{}{}
		}
		return
	}

	users := make([]database.User, wantActive+50)
	for i := range users {
		status := "ACTIVE"
		if i >= wantActive {
			status = "DISABLED"
		}
		name := fmt.Sprintf("u_%05d", i+1)
		users[i] = database.User{
			ShortUUID: name,
			Username:  name,
			Status:    status,
			ExpireAt:  time.Now().UTC().Add(time.Hour),
			VlessUUID: fmt.Sprintf("%08d-0000-4000-8000-000000000000", i+1),
		}
	}
	if err := db.CreateInBatches(users, 200).Error; err != nil {
		t.Fatal(err)
	}
	members := make([]database.InternalSquadMember, len(users))
	for i, u := range users {
		members[i] = database.InternalSquadMember{InternalSquadUUID: sqMain.UUID, UserID: u.ID}
	}
	if err := db.CreateInBatches(members, 200).Error; err != nil {
		t.Fatal(err)
	}
	// Extra ACTIVE user in a different squad must be excluded.
	other := database.User{ShortUUID: "other", Username: "other", Status: "ACTIVE", ExpireAt: time.Now().UTC().Add(time.Hour), VlessUUID: "99999999-0000-4000-8000-000000000000"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.InternalSquadMember{InternalSquadUUID: sqOther.UUID, UserID: other.ID}).Error; err != nil {
		t.Fatal(err)
	}

	got, err := readInboundClients(db, profile.UUID, inbound.Tag, "vless", map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.clients) != wantActive {
		t.Fatalf("got %d clients, want %d", len(got.clients), wantActive)
	}
	seen := make(map[string]struct{}, wantActive)
	for _, c := range got.clients {
		if _, dup := seen[c.ID]; dup {
			t.Fatalf("duplicate client %s", c.ID)
		}
		seen[c.ID] = struct{}{}
	}
}
