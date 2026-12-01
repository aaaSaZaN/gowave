package subscription

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gowave/internal/database"
	"gowave/internal/logx"
)

const (
	hwidQueueSize = 4096
	hwidBatchSize = 100
)

type hwidKey struct {
	userID uint64
	hwid   string
}

type hwidUpdate struct {
	device       database.HwidDevice
	existingOnly bool
}

type hwidWriter struct {
	db      *gorm.DB
	mu      sync.Mutex
	pending map[hwidKey]hwidUpdate
	stopped chan struct{}
	running bool
}

func (w *hwidWriter) start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		return
	}
	w.pending = make(map[hwidKey]hwidUpdate)
	w.stopped = make(chan struct{})
	w.running = true
	go w.run(ctx, w.stopped)
}

func (w *hwidWriter) run(ctx context.Context, stopped chan struct{}) {
	defer close(stopped)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			w.flush(true)
			return
		case <-ticker.C:
			w.flush(false)
		}
	}
}

func (w *hwidWriter) wait(timeout time.Duration) {
	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped == nil || timeout <= 0 {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-stopped:
	case <-timer.C:
	}
}

func (w *hwidWriter) add(update hwidUpdate) {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		// Handlers used without App.Start still record devices.
		w.write([]hwidUpdate{update})
		return
	}
	d := &update.device
	key := hwidKey{userID: d.UserID, hwid: d.HWID}
	if prior, exists := w.pending[key]; exists {
		p := prior.device
		if p.UpdatedAt.After(d.UpdatedAt) {
			w.mu.Unlock()
			return
		}
		d.CreatedAt = p.CreatedAt
		d.Platform = keepDeviceField(d.Platform, p.Platform)
		d.OSVersion = keepDeviceField(d.OSVersion, p.OSVersion)
		d.DeviceModel = keepDeviceField(d.DeviceModel, p.DeviceModel)
		d.UserAgent = keepDeviceField(d.UserAgent, p.UserAgent)
		d.RequestIP = keepDeviceField(d.RequestIP, p.RequestIP)
		w.pending[key] = update
	} else if len(w.pending) < hwidQueueSize {
		w.pending[key] = update
	}
	w.mu.Unlock()
}

func keepDeviceField(current, previous *string) *string {
	if current != nil {
		return current
	}
	return previous
}

func (w *hwidWriter) flush(stopping bool) {
	w.mu.Lock()
	pending := w.pending
	if len(pending) > 0 {
		w.pending = make(map[hwidKey]hwidUpdate)
	}
	if stopping {
		w.running = false
	}
	w.mu.Unlock()
	batch := make([]hwidUpdate, 0, len(pending))
	for _, update := range pending {
		batch = append(batch, update)
	}
	if w.db.Dialector.Name() == "postgres" {
		slices.SortFunc(batch, func(a, b hwidUpdate) int {
			return cmp.Or(cmp.Compare(a.device.UserID, b.device.UserID), strings.Compare(a.device.HWID, b.device.HWID))
		})
	}
	for chunk := range slices.Chunk(batch, hwidBatchSize) {
		w.write(chunk)
	}
}

func (w *hwidWriter) write(batch []hwidUpdate) {
	var upserts, existing []database.HwidDevice
	for _, update := range batch {
		if update.existingOnly {
			existing = append(existing, update.device)
		} else {
			upserts = append(upserts, update.device)
		}
	}
	if len(upserts) > 0 {
		conflict := clause.OnConflict{
			Columns: []clause.Column{{Name: "hwid"}, {Name: "user_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"platform":     gorm.Expr("COALESCE(excluded.platform, hwid_user_devices.platform)"),
				"os_version":   gorm.Expr("COALESCE(excluded.os_version, hwid_user_devices.os_version)"),
				"device_model": gorm.Expr("COALESCE(excluded.device_model, hwid_user_devices.device_model)"),
				"user_agent":   gorm.Expr("COALESCE(excluded.user_agent, hwid_user_devices.user_agent)"),
				"request_ip":   gorm.Expr("COALESCE(excluded.request_ip, hwid_user_devices.request_ip)"),
				"updated_at":   gorm.Expr("excluded.updated_at"),
			}),
			Where: clause.Where{Exprs: []clause.Expression{gorm.Expr("hwid_user_devices.updated_at IS NULL OR hwid_user_devices.updated_at <= excluded.updated_at")}},
		}
		if err := retrySubscriptionWrite(func() error { return w.db.Clauses(conflict).Create(&upserts).Error }); err != nil {
			logx.Errorf("subscription", "HWID registration batch: %v", err)
		}
	}
	if len(existing) > 0 {
		if err := retrySubscriptionWrite(func() error { return w.updateExisting(existing) }); err != nil {
			logx.Errorf("subscription", "HWID metadata batch: %v", err)
		}
	}
}

func (w *hwidWriter) updateExisting(devices []database.HwidDevice) error {
	// An UPDATE preserves an administrator's deletion of a known device.
	row := "(?, ?, ?, ?, ?, ?, ?, ?)"
	const matchDevice = "d.hwid = incoming.hwid AND d.user_id = incoming.user_id"
	const current = "(d.updated_at IS NULL OR d.updated_at <= incoming.seen_at)"
	lock := ""
	source := "incoming"
	where := matchDevice + " AND " + current
	if w.db.Dialector.Name() == "postgres" {
		row = "(?::text, ?::bigint, ?::text, ?::text, ?::text, ?::text, ?::text, ?::timestamptz)"
		// Match the upsert lock order even if PostgreSQL changes its join plan.
		lock = `, locked AS MATERIALIZED (
			SELECT incoming.* FROM hwid_user_devices AS d JOIN incoming ON ` + matchDevice + `
			WHERE ` + current + ` ORDER BY d.user_id, d.hwid COLLATE "C" FOR UPDATE OF d
		)`
		source = "locked AS incoming"
	}
	rows := make([]string, 0, len(devices))
	args := make([]interface{}, 0, 8*len(devices))
	for _, d := range devices {
		rows = append(rows, row)
		args = append(args, d.HWID, d.UserID, d.Platform, d.OSVersion, d.DeviceModel, d.UserAgent, d.RequestIP, d.UpdatedAt)
	}
	return w.db.Exec(`WITH incoming(hwid, user_id, platform, os_version, device_model, user_agent, request_ip, seen_at) AS (VALUES `+strings.Join(rows, ",")+`)`+lock+`
		UPDATE hwid_user_devices AS d SET
			platform = COALESCE(incoming.platform,d.platform),
			os_version = COALESCE(incoming.os_version,d.os_version),
			device_model = COALESCE(incoming.device_model,d.device_model),
			user_agent = COALESCE(incoming.user_agent,d.user_agent),
			request_ip = COALESCE(incoming.request_ip,d.request_ip), updated_at = incoming.seen_at
		FROM `+source+` WHERE `+where, args...).Error
}
