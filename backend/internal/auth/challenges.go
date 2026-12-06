package auth

import (
	"errors"
	"gowave/internal/database"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
)

const challengePruneInterval = 5 * time.Minute

var lastChallengePrune atomic.Int64

// PruneExpiredChallenges periodically deletes expired rows from auth_challenges
// using idx_auth_challenges_expires_at. Rate-limited so hot auth paths stay cheap.
func PruneExpiredChallenges(db *gorm.DB) {
	if db == nil {
		return
	}
	now := time.Now().UTC()
	nowNano := now.UnixNano()
	prev := lastChallengePrune.Load()
	if prev != 0 && nowNano-prev < int64(challengePruneInterval) {
		return
	}
	if !lastChallengePrune.CompareAndSwap(prev, nowNano) {
		return
	}
	_ = db.Where("expires_at < ?", now).Delete(&database.AuthChallenge{}).Error
}

// ConsumeChallenge makes replay impossible, including simultaneous requests.
func ConsumeChallenge(db *gorm.DB, id, purpose, adminUUID string) (*database.AuthChallenge, error) {
	PruneExpiredChallenges(db)
	var record database.AuthChallenge
	err := db.Transaction(func(tx *gorm.DB) error {
		query := tx.Where("id = ? AND purpose = ? AND expires_at > ?", id, purpose, time.Now().UTC())
		if adminUUID != "" {
			query = query.Where("admin_uuid = ?", adminUUID)
		}
		if err := query.First(&record).Error; err != nil {
			return err
		}
		if !record.ExpiresAt.After(time.Now()) {
			return errors.New("challenge expired")
		}
		result := tx.Where("id = ? AND purpose = ? AND expires_at > ?", record.ID, purpose, time.Now().UTC()).Delete(&database.AuthChallenge{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("challenge already consumed")
		}
		return nil
	})
	return &record, err
}
