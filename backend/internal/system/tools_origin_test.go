package system

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestBackendToolsRejectsCrossOriginGETWithCookie(t *testing.T) {
	db := testdb.Open(t)
	if err := db.Create(&database.Admin{UUID: "adm-1", Username: "adm", Role: "ADMIN"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.AuthChallenge{
		ID:        "sess-1",
		Purpose:   "backend-tools",
		AdminUUID: "adm-1",
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	NewTools(db, "private-test-secret-at-least-32-characters").Register(r)

	send := func(method, path, origin string) int {
		req := httptest.NewRequest(method, "https://panel.example.com"+path, nil)
		req.Host = "panel.example.com"
		req.AddCookie(&http.Cookie{Name: "rw-tools", Value: "sess-1"})
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	if code := send(http.MethodGet, "/api/backend-tools/queues", ""); code != http.StatusOK {
		t.Fatalf("direct navigation GET = %d, want 200", code)
	}
	if code := send(http.MethodGet, "/api/backend-tools/queues", "https://panel.example.com"); code != http.StatusOK {
		t.Fatalf("same-origin GET = %d, want 200", code)
	}
	if code := send(http.MethodGet, "/api/backend-tools/queues", "https://evil.example.com"); code != http.StatusForbidden {
		t.Fatalf("cross-origin sibling subdomain GET = %d, want 403", code)
	}
	if code := send(http.MethodGet, "/api/backend-tools/openapi.json", "https://evil.example.com"); code != http.StatusForbidden {
		t.Fatalf("cross-origin openapi GET = %d, want 403", code)
	}
	if code := send(http.MethodPost, "/api/backend-tools/queues/none/cancel", ""); code != http.StatusForbidden {
		t.Fatalf("POST without Origin = %d, want 403", code)
	}
}

func TestBackendToolsLoginRedirectIsLocal(t *testing.T) {
	db := testdb.Open(t)
	const secret = "private-test-secret-at-least-32-characters"
	expires := time.Now().Add(time.Minute)
	if err := db.Create(&database.Admin{UUID: "admin", Username: "admin", Role: "ADMIN"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.AuthChallenge{ID: "token", Purpose: "ott", AdminUUID: "admin", ExpiresAt: expires}).Error; err != nil {
		t.Fatal(err)
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": "backend-tools", "sub": "admin", "scope": "ott", "jti": "token", "exp": expires.Unix(),
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	NewTools(db, secret).Register(router)
	req := httptest.NewRequest(http.MethodGet, "https://foreign.example/api/backend-tools/scalar?tab=1&ott="+token, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/api/backend-tools/scalar?tab=1" {
		t.Fatalf("unexpected redirect %d %q", w.Code, w.Header().Get("Location"))
	}
}
