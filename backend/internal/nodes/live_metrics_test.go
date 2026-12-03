package nodes

import (
	"context"
	"testing"
	"time"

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
	followerPID := follower.PgConn().PID()
	if err := follower.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Closing the client can return before PostgreSQL removes the backend session.
	waitCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var connected bool
		err := db.WithContext(waitCtx).Raw("SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = ?)", followerPID).Row().Scan(&connected)
		if err != nil {
			t.Fatalf("check follower session %d: %v", followerPID, err)
		}
		if !connected {
			break
		}
		select {
		case <-waitCtx.Done():
			t.Fatalf("follower session %d did not disconnect: %v", followerPID, waitCtx.Err())
		case <-ticker.C:
		}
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
