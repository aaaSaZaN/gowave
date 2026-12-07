package middleware

import (
	"context"
	"errors"
	"gowave/internal/contracts"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

type contextKey string

const AdminContextKey contextKey = "admin"

type TokenClaims struct {
	UUID     string `json:"uuid"`
	Username string `json:"username"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

func Auth(appSecret string, db ...*gorm.DB) func(http.Handler) http.Handler {
	var connection *gorm.DB
	if len(db) > 0 {
		connection = db[0]
	}

	return NewAuthenticator(appSecret, connection).Wrap
}

func (a *Authenticator) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}

		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")

		token, err := jwt.ParseWithClaims(tokenStr, &TokenClaims{}, func(token *jwt.Token) (interface{}, error) {
			if token.Method != jwt.SigningMethodHS256 {
				return nil, jwt.ErrSignatureInvalid
			}
			return a.secret, nil
		}, jwt.WithExpirationRequired(), jwt.WithValidMethods([]string{"HS256"}))

		if err != nil || !token.Valid {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}

		claims, ok := token.Claims.(*TokenClaims)
		if !ok {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}

		if a.db == nil || claims.UUID == "" || (claims.Role != "API" && claims.Role != "ADMIN") {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		permission, err := a.permission(r.Context(), permissionKey{claims.Role, claims.UUID})
		if err != nil {
			if errors.Is(err, errUnauthorized) {
				http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			} else {
				http.Error(w, `{"error":"Service Unavailable"}`, http.StatusServiceUnavailable)
			}
			return
		}
		if claims.Role == "API" {
			endpoints, _ := contracts.Lookup(r.Method, r.URL.Path)
			allowed := false
			for _, endpoint := range endpoints {
				if contracts.Allows(permission.scopes, endpoint) {
					allowed = true
					break
				}
			}
			if contracts.AdminOnly(r.URL.Path) || !allowed {
				http.Error(w, `{"error":"Forbidden"}`, http.StatusForbidden)
				return
			}
		}

		ctx := context.WithValue(r.Context(), AdminContextKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
