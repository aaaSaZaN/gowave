package nodes

import (
	"testing"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestPostgresLiveMetricsReachReplica(t *testing.T) {
	db := testdb.Open(t)
	if db.Dialector.Name() != "postgres" {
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
	leader, replica := NewService(db, nil), NewService(db, nil)
	leader.SetNodeMetrics(node.UUID, &NodeHotMetrics{OnlineUsers: 42, Versions: &NodeVersionsResponse{Xray: "v1"}})
	leader.publishLiveMetrics(t.Context(), &node)
	if err := replica.refreshLiveMetrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot := replica.GetNodeMetrics(node.UUID)
	if snapshot == nil || snapshot.OnlineUsers != 42 || snapshot.Versions == nil || snapshot.Versions.Xray != "v1" {
		t.Fatalf("replica received metrics %+v", snapshot)
	}
	var stored database.NodeMeta
	if err := db.First(&stored, node.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Metadata != metadata {
		t.Fatalf("operator metadata changed to %q", stored.Metadata)
	}
}
