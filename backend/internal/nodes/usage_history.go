package nodes

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/logx"
)

const (
	usageHistoryInterval = time.Minute
	usageHistoryCapacity = 50000
	usageHistoryBatch    = 1000
)

type usageHistoryKey struct {
	nodeID, userID uint64
	day            time.Time
}

// usageHistoryWriter coalesces raw history after billed traffic is committed.
// It keeps one accumulating set and one set being written or retried.
type usageHistoryWriter struct {
	db      *gorm.DB
	mu      sync.Mutex
	pending map[usageHistoryKey]database.NodesUserUsageHistory
	space   chan struct{}
	wake    chan struct{}
	done    chan struct{}
	stopped bool
}

func newUsageHistoryWriter(db *gorm.DB) *usageHistoryWriter {
	return &usageHistoryWriter{
		db: db, pending: make(map[usageHistoryKey]database.NodesUserUsageHistory),
		space: make(chan struct{}), wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
}

func (w *usageHistoryWriter) add(rows []database.NodesUserUsageHistory) {
	for {
		w.mu.Lock()
		if w.stopped {
			w.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if left := w.persist(ctx, rows); len(left) > 0 {
				logx.Errorf("nodes", "%d usage history rows remained after shutdown", len(left))
			}
			return
		}
		if len(w.pending)+len(rows) <= usageHistoryCapacity {
			for _, row := range rows {
				key := usageHistoryKey{nodeID: row.NodeID, userID: row.UserID, day: row.CreatedAt}
				if previous, found := w.pending[key]; found {
					row.TotalBytes += previous.TotalBytes
					if previous.UpdatedAt.After(row.UpdatedAt) {
						row.UpdatedAt = previous.UpdatedAt
					}
				}
				w.pending[key] = row
			}
			w.mu.Unlock()
			return
		}
		space := w.space
		w.mu.Unlock()
		select {
		case w.wake <- struct{}{}:
		default:
		}
		<-space
	}
}

func (w *usageHistoryWriter) take(stopping bool) []database.NodesUserUsageHistory {
	w.mu.Lock()
	old := w.pending
	w.pending = make(map[usageHistoryKey]database.NodesUserUsageHistory)
	w.stopped = stopping
	close(w.space)
	w.space = make(chan struct{})
	w.mu.Unlock()
	rows := make([]database.NodesUserUsageHistory, 0, len(old))
	for _, row := range old {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b database.NodesUserUsageHistory) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.UserID, b.UserID))
	})
	return rows
}

func (w *usageHistoryWriter) run(ctx context.Context) {
	defer close(w.done)
	ticker := time.NewTicker(usageHistoryInterval)
	defer ticker.Stop()
	var retry []database.NodesUserUsageHistory
	for {
		select {
		case <-ctx.Done():
			pending := w.take(true)
			drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			left := len(w.persist(drain, retry)) + len(w.persist(drain, pending))
			cancel()
			if left > 0 {
				logx.Errorf("nodes", "%d usage history rows remained after shutdown", left)
			}
			return
		case <-ticker.C:
		case <-w.wake:
		}
		write, cancel := context.WithTimeout(ctx, 15*time.Second)
		retry = w.persist(write, retry)
		if len(retry) == 0 {
			retry = w.persist(write, w.take(false))
		}
		cancel()
		if len(retry) > 0 {
			ticker.Reset(time.Second)
		} else {
			ticker.Reset(usageHistoryInterval)
		}
	}
}

func (w *usageHistoryWriter) persist(ctx context.Context, rows []database.NodesUserUsageHistory) []database.NodesUserUsageHistory {
	for len(rows) > 0 {
		count := min(usageHistoryBatch, len(rows))
		if err := writeNodeUsageHistory(w.db.WithContext(ctx), rows[:count]); err != nil {
			logx.Errorf("nodes", "usage history flush failed with %d rows waiting: %v", len(rows), err)
			return rows
		}
		rows = rows[count:]
	}
	return nil
}

func (s *Service) WaitUsageHistory(timeout time.Duration) {
	if writer := s.usageHistory.Load(); writer != nil && timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-writer.done:
		case <-timer.C:
		}
	}
}

func writeNodeUsageHistory(db *gorm.DB, rows []database.NodesUserUsageHistory) error {
	placeholder := "(?, ?, ?, ?, ?)"
	if db.Dialector.Name() == "postgres" {
		placeholder = "(?::bigint, ?::timestamptz, ?::bigint, ?::bigint, ?::timestamptz)"
	}
	values := make([]string, len(rows))
	args := make([]interface{}, 0, len(rows)*5)
	for i, row := range rows {
		values[i] = placeholder
		args = append(args, row.NodeID, row.CreatedAt, row.UserID, row.TotalBytes, row.UpdatedAt)
	}
	// A user or node may be deleted while its already-accounted history is buffered.
	return database.WithUserChange(db, nil).Exec(`WITH incoming(node_id, created_at, user_id, total_bytes, updated_at) AS (VALUES `+strings.Join(values, ",")+`)
		INSERT INTO nodes_user_usage_history (node_id, created_at, user_id, total_bytes, updated_at)
		SELECT i.node_id, i.created_at, i.user_id, i.total_bytes, i.updated_at
		FROM incoming i JOIN users u ON u.id = i.user_id JOIN nodes n ON n.id = i.node_id
		WHERE 1 = 1
		ON CONFLICT (node_id, created_at, user_id) DO UPDATE SET
			total_bytes = nodes_user_usage_history.total_bytes + excluded.total_bytes,
			updated_at = CASE WHEN nodes_user_usage_history.updated_at > excluded.updated_at
				THEN nodes_user_usage_history.updated_at ELSE excluded.updated_at END`, args...).Error
}
