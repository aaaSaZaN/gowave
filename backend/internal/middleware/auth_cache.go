package middleware

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"time"

	"gorm.io/gorm"
	"gowave/internal/database"
)

const (
	permissionTTL   = 30 * time.Second
	permissionLimit = 4096
)

type permissionKey struct{ role, uuid string }

type cachedPermission struct {
	scopes    database.StringArray
	expiresAt time.Time
}

// Authenticator checks JWTs on every request and caches the database records.
type Authenticator struct {
	secret     []byte
	db         *gorm.DB
	mu         sync.Mutex
	entries    map[permissionKey]cachedPermission
	generation uint64
}

var authTables = regexp.MustCompile(`(?i)\b(?:api_tokens|admin)\b`)

func NewAuthenticator(secret string, db *gorm.DB) *Authenticator {
	a := &Authenticator{secret: []byte(secret), db: db, entries: make(map[permissionKey]cachedPermission)}
	if db == nil {
		return a
	}
	invalidate := func(tx *gorm.DB) {
		if tx.Error != nil || tx.DryRun {
			return
		}
		switch tx.Statement.Table {
		case "admin", "api_tokens":
		case "":
			if !authTables.MatchString(tx.Statement.SQL.String()) {
				return
			}
		default:
			return
		}
		database.AfterCommit(tx, a, a.Invalidate)
	}
	name := fmt.Sprintf("middleware:auth-cache:%p", a)
	callbacks := db.Callback()
	_ = callbacks.Create().After("gorm:create").Before("gorm:commit_or_rollback_transaction").Register(name, invalidate)
	_ = callbacks.Update().After("gorm:update").Before("gorm:commit_or_rollback_transaction").Register(name, invalidate)
	_ = callbacks.Delete().After("gorm:delete").Before("gorm:commit_or_rollback_transaction").Register(name, invalidate)
	_ = callbacks.Raw().After("gorm:raw").Register(name, invalidate)
	return a
}

func (a *Authenticator) Invalidate() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.generation++
	clear(a.entries)
}

func (a *Authenticator) permission(ctx context.Context, key permissionKey) (cachedPermission, bool) {
	for range 2 {
		now := time.Now()
		a.mu.Lock()
		entry, cached := a.entries[key]
		if cached && now.Before(entry.expiresAt) {
			a.mu.Unlock()
			return entry, true
		}
		delete(a.entries, key)
		generation := a.generation
		a.mu.Unlock()

		var result cachedPermission
		result.expiresAt = now.Add(permissionTTL)
		if key.role == "API" {
			var token database.ApiToken
			if err := a.db.WithContext(ctx).Select("uuid", "expire_at", "scopes").Where("uuid = ?", key.uuid).First(&token).Error; err != nil || !token.ExpireAt.After(time.Now()) {
				return cachedPermission{}, false
			}
			result.scopes = token.Scopes
			if token.ExpireAt.Before(result.expiresAt) {
				result.expiresAt = token.ExpireAt
			}
		} else {
			var admin database.Admin
			if err := a.db.WithContext(ctx).Select("uuid").Where("uuid = ? AND role = ?", key.uuid, "ADMIN").First(&admin).Error; err != nil {
				return cachedPermission{}, false
			}
		}
		a.mu.Lock()
		if generation != a.generation {
			a.mu.Unlock()
			continue
		}
		if len(a.entries) >= permissionLimit {
			for key, entry := range a.entries {
				if !now.Before(entry.expiresAt) {
					delete(a.entries, key)
				}
			}
		}
		if len(a.entries) < permissionLimit {
			a.entries[key] = result
		}
		a.mu.Unlock()
		return result, true
	}
	return cachedPermission{}, false
}
