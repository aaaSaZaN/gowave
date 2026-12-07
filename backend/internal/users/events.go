package users

import (
	"errors"
	"slices"
	"time"

	"gowave/internal/database"
	"gowave/internal/jobs"
	"gowave/internal/notify"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// subPublicDomain is SUB_PUBLIC_DOMAIN, used for subscriptionUrl in payloads.
var subPublicDomain string

// SetSubPublicDomain configures subscription URLs in notification payloads.
func SetSubPublicDomain(domain string) { subPublicDomain = domain }

// eventPolicy selects the notifications a mutation emits per user, matching
// upstream: single-user actions notify, bulk updates do not.
type eventPolicy struct {
	// operation is emitted for every changed user ("" for none).
	operation string
	// status also emits user.enabled/disabled/limited/expired on transitions.
	status bool
}

var statusEvents = map[string]string{
	"ACTIVE":   "user.enabled",
	"DISABLED": "user.disabled",
	"LIMITED":  "user.limited",
	"EXPIRED":  "user.expired",
}

// eventData formats a user with traffic and squads loaded through tx, so it
// works inside the mutation's transaction (SQLite has one connection).
func eventData(tx *gorm.DB, user *database.User) (map[string]interface{}, error) {
	snapshot := *user
	if err := loadRelations(tx, &snapshot); err != nil {
		return nil, err
	}
	return FormatUser(&snapshot, subPublicDomain), nil
}

// loadRelations attaches traffic and squads, as GetByID returns them.
func loadRelations(tx *gorm.DB, user *database.User) error {
	var traffic database.UserTraffic
	if err := tx.Where("id = ?", user.ID).Limit(1).Find(&traffic).Error; err != nil {
		return err
	}
	if traffic.ID != 0 {
		user.Traffic = &traffic
	}
	return loadSquads(tx, []*database.User{user})
}

// emitLoaded is emitUser for a user whose relations are already loaded.
func emitLoaded(tx *gorm.DB, user *database.User, name string) error {
	return notify.Emit(tx, notify.Event{Name: name, Data: FormatUser(user, subPublicDomain)})
}

func emitUser(tx *gorm.DB, user *database.User, names ...string) error {
	if len(names) == 0 {
		return nil
	}
	data, err := eventData(tx, user)
	if err != nil {
		return err
	}
	events := make([]notify.Event, 0, len(names))
	for _, name := range names {
		events = append(events, notify.Event{Name: name, Data: data})
	}
	return notify.Emit(tx, events...)
}

// EmitHwidDevice enqueues user_hwid_devices.* with the device and full user.
func EmitHwidDevice(tx *gorm.DB, user *database.User, device *database.HwidDevice, name string) error {
	data, err := eventData(tx, user)
	if err != nil {
		return err
	}
	snapshot := *device
	snapshot.CreatedAt, snapshot.UpdatedAt = snapshot.CreatedAt.UTC(), snapshot.UpdatedAt.UTC()
	return notify.Emit(tx, notify.Event{Name: name, Data: map[string]interface{}{"hwidUserDevice": snapshot, "user": data}})
}

// SetStatusFor rechecks eligibility before changing each batch. It commits
// status, node work and any requested notifications together.
func (s *Service) SetStatusFor(ids []uint64, status string, notifyEach bool, eligible func(*gorm.DB) *gorm.DB) error {
	if !validStatus(status) {
		return errors.New("invalid user status")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	for batch := range slices.Chunk(slices.Compact(ids), s.effectiveBatchSize(s.db)) {
		if err := runBatchTx(s.db.Statement.Context, s.db, func(tx *gorm.DB) error {
			return setStatusBatch(tx, batch, status, notifyEach, eligible)
		}); err != nil {
			return err
		}
	}
	return nil
}

func setStatusBatch(tx *gorm.DB, batch []uint64, status string, notifyEach bool, eligible func(*gorm.DB) *gorm.DB) error {
	var affected []*database.User
	query := eligible(tx.Model(&database.User{})).Where("users.id IN ? AND users.status <> ?", batch, status).Order("users.id")
	if notifyEach {
		query = query.Preload("Traffic")
	} else {
		query = query.Select("users.id", "users.status", "users.vless_uuid")
	}
	if tx.Dialector.Name() == "postgres" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Find(&affected).Error; err != nil || len(affected) == 0 {
		return err
	}
	if notifyEach {
		if err := loadSquads(tx, affected); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	ids := make([]uint64, 0, len(affected))
	var nodeUpdates []jobs.UserSync
	for _, user := range affected {
		ids = append(ids, user.ID)
		if user.Status == "ACTIVE" || status == "ACTIVE" {
			nodeUpdates = append(nodeUpdates, jobs.UserSync{ID: user.ID, VlessUUID: user.VlessUUID})
		}
		user.Status, user.UpdatedAt = status, now
	}
	if err := database.WithUserChange(tx, ids).Model(&database.User{}).Where("id IN ?", ids).Updates(map[string]interface{}{
		"status": status, "revision": gorm.Expr("COALESCE(revision, 0) + 1"), "updated_at": now,
	}).Error; err != nil {
		return err
	}
	if err := jobs.EnqueueUserBatch(tx, nodeUpdates); err != nil {
		return err
	}
	if notifyEach {
		for _, user := range affected {
			if err := emitLoaded(tx, user, statusEvents[status]); err != nil {
				return err
			}
		}
	}
	return nil
}

// EmitForUsers sends one event per user with shared meta, in batches.
func EmitForUsers(db *gorm.DB, ids []uint64, name string, meta interface{}, skipTelegram bool) error {
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			var batch []*database.User
			if err := tx.Preload("Traffic").Where("id IN ?", ids[start:end]).Find(&batch).Error; err != nil {
				return err
			}
			if err := loadSquads(tx, batch); err != nil {
				return err
			}
			for _, user := range batch {
				data := FormatUser(user, subPublicDomain)
				if err := notify.Emit(tx, notify.Event{Name: name, Data: data, Meta: meta, SkipTelegram: skipTelegram}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// EventData formats a user for notifications using tx for related rows.
func EventData(tx *gorm.DB, user *database.User) (map[string]interface{}, error) {
	return eventData(tx, user)
}
