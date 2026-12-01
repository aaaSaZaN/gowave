package nodes

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestPostgresLiveMetricsReachReplica(t *testing.T) {
	db := testdb.Open(t)
	dialect, ok := db.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("requires PostgreSQL replica metrics")
	}
	node := database.Node{UUID: "metrics-node", Name: "metrics-node", Address: "127.0.0.1"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	const metadata = `{"operator":"keep"}`
	if err := db.Create(&database.NodeMeta{NodeID: node.ID, Metadata: metadata}).Error; err != nil {
		t.Fatal(err)
	}
	replicaDB, err := database.Init("postgres", dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	replicaPool, err := replicaDB.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { replicaPool.Close() })
	register := func(origin string) *pgx.Conn {
		t.Helper()
		conn, err := pgx.Connect(t.Context(), dialect.DSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close(context.Background()) })
		if _, err := conn.Exec(t.Context(), `SELECT set_config('application_name', gowave_cache_listener_prefix(current_schema()) || $1, false)`, origin); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	register(database.PostgresCacheOrigin(db))
	leader, replica := NewService(db, nil), NewService(replicaDB, nil)
	leader.SetNodeMetrics(node.UUID, &NodeHotMetrics{OnlineUsers: 42, Versions: &NodeVersionsResponse{Xray: "v1"}})
	if err := leader.refreshReplicaMetrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	leader.publishLiveMetrics(t.Context(), &node)
	var stored database.NodeMeta
	if err := db.First(&stored, node.ID).Error; err != nil || stored.LiveMetrics != nil {
		t.Fatalf("solo panel stored shared metrics: %+v (%v)", stored, err)
	}
	follower := register(database.PostgresCacheOrigin(replicaDB))
	if err := leader.refreshReplicaMetrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	leader.publishLiveMetrics(t.Context(), &node)
	if err := replica.refreshReplicaMetrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot := replica.GetNodeMetrics(node.UUID)
	if snapshot == nil || snapshot.OnlineUsers != 42 || snapshot.Versions == nil || snapshot.Versions.Xray != "v1" {
		t.Fatalf("replica received metrics %+v", snapshot)
	}
	if err := db.First(&stored, node.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Metadata != metadata {
		t.Fatalf("operator metadata changed to %q", stored.Metadata)
	}
	if err := follower.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := leader.refreshReplicaMetrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	leader.SetNodeMetrics(node.UUID, &NodeHotMetrics{OnlineUsers: 13})
	leader.publishLiveMetrics(t.Context(), &node)
	var after database.NodeMeta
	if err := db.First(&after, node.ID).Error; err != nil || after.LiveMetrics == nil || *after.LiveMetrics != *stored.LiveMetrics {
		t.Fatalf("solo panel overwrote the shared snapshot: %+v (%v)", after, err)
	}
}
