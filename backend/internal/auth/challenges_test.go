package auth

import (
	"testing"
	"time"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestPruneExpiredChallengesRemovesOnlyExpired(t *testing.T) {
	db := testdb.Open(t)
	now := time.Now().UTC()
	if err := db.Create(&database.AuthChallenge{ID: "old-1", Purpose: "backend-tools", ExpiresAt: now.Add(-time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.AuthChallenge{ID: "old-2", Purpose: "vault-attempt", ExpiresAt: now.Add(-time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.AuthChallenge{ID: "fresh", Purpose: "backend-tools", ExpiresAt: now.Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}

	lastChallengePrune.Store(0)
	PruneExpiredChallenges(db)

	var remaining []database.AuthChallenge
	if err := db.Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1 || remaining[0].ID != "fresh" {
		t.Fatalf("remaining=%+v want only fresh", remaining)
	}
}
