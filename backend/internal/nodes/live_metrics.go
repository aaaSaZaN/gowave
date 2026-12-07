package nodes

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm/clause"
	"gowave/internal/database"
	"gowave/internal/logx"
)

func (s *Service) publishLiveMetrics(ctx context.Context, node *database.Node) {
	if s.shareMetrics.Load() {
		s.storeLiveMetrics(ctx, node, s.GetNodeMetrics(node.UUID))
	}
}

func (s *Service) storeLiveMetrics(ctx context.Context, node *database.Node, metrics *NodeHotMetrics) {
	if node.ID == 0 || metrics == nil || ctx.Err() != nil {
		return
	}
	data, err := json.Marshal(metrics)
	if err != nil {
		logx.Errorf("nodes", "encode metrics for %s: %v", node.UUID, err)
		return
	}
	snapshot := string(data)
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "node_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"live_metrics"}),
	}).Create(&database.NodeMeta{NodeID: node.ID, LiveMetrics: &snapshot}).Error; err != nil && ctx.Err() == nil {
		logx.Warnf("nodes", "share metrics for %s: %v", node.UUID, err)
	}
}

// RunLiveMetricsRefresh brings the polling leader's metrics into API replicas.
func (s *Service) RunLiveMetricsRefresh(ctx context.Context) {
	if s.db.Dialector.Name() != "postgres" {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.refreshReplicaMetrics(ctx); err != nil && ctx.Err() == nil {
			logx.Warnf("nodes", "refresh shared node metrics: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) refreshReplicaMetrics(ctx context.Context) error {
	hasReplica, err := database.HasPostgresReplica(ctx, s.db)
	s.shareMetrics.Store(hasReplica)
	if err != nil || !hasReplica {
		return err
	}
	return s.refreshLiveMetrics(ctx)
}

func (s *Service) refreshLiveMetrics(ctx context.Context) error {
	s.metricsMu.RLock()
	monitoring := s.monitoring
	s.metricsMu.RUnlock()
	if monitoring {
		return nil
	}
	var rows []struct {
		UUID        string
		LiveMetrics string
	}
	if err := s.db.WithContext(ctx).Table("node_meta m").Select("n.uuid, m.live_metrics").
		Joins("JOIN nodes n ON n.id = m.node_id").Where("m.live_metrics IS NOT NULL").Scan(&rows).Error; err != nil {
		return err
	}
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	if s.monitoring {
		return nil
	}
	for _, row := range rows {
		var snapshot NodeHotMetrics
		if err := json.Unmarshal([]byte(row.LiveMetrics), &snapshot); err == nil {
			s.nodeMetrics[row.UUID] = &snapshot
		}
	}
	return nil
}
