package system

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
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
