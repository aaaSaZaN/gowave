package tokens

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestCreateApiTokenRejectsDurationOverflow(t *testing.T) {
	db := testdb.Open(t)
	h := NewHandler(db, "private-test-secret-at-least-32-characters")

	for _, body := range []string{
		`{"name":"overflow","expiresInDays":106752}`,
		`{"name":"huge","expiresInDays":1e9}`,
		`{"name":"too-long","expiresInDays":36501}`,
		`{"name":"zero","expiresInDays":0}`,
		`{"name":"neg","expiresInDays":-5}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/tokens", bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		h.CreateApiToken(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d want 400; resp=%s", body, w.Code, w.Body.String())
		}
	}

	// Valid upper-bound token must expire in the future (not wrapped negative).
	req := httptest.NewRequest(http.MethodPost, "/api/tokens", bytes.NewBufferString(`{"name":"valid-long","expiresInDays":36500,"scopes":["users:read"]}`))
	w := httptest.NewRecorder()
	h.CreateApiToken(w, req)
	if w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("valid token status=%d resp=%s", w.Code, w.Body.String())
	}
	var tok database.ApiToken
	if err := db.First(&tok, "name = ?", "valid-long").Error; err != nil {
		t.Fatal(err)
	}
	if !tok.ExpireAt.After(time.Now().UTC().AddDate(99, 0, 0)) {
		t.Fatalf("unexpected expireAt=%s", tok.ExpireAt)
	}
}
