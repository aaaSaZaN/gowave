package middleware

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestAccessLogOmitsRequestSecrets(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	router := chi.NewRouter()
	router.Use(Logger)
	router.Get("/api/sub/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r := httptest.NewRequest(http.MethodGet, "/api/sub/secret-path?secret-query", nil)
	r.Header.Set("User-Agent", "secret-agent")
	r.Header.Set("X-Forwarded-For", "203.0.113.1, secret-forwarded")
	router.ServeHTTP(httptest.NewRecorder(), r)
	if strings.Contains(logs.String(), "secret") || !strings.Contains(logs.String(), "/api/sub/{id}") || !strings.Contains(logs.String(), "203.0.113.1") {
		t.Fatalf("unexpected access log %q", logs.String())
	}
}

func TestContractResponseDisablesSniffing(t *testing.T) {
	recorder := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: recorder, want: http.StatusCreated}
	if _, err := w.Write([]byte("<script>alert(1)</script>")); err != nil {
		t.Fatal(err)
	}
	response := recorder.Result()
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated || response.Header.Get("Content-Type") != "application/json; charset=utf-8" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected response %d %v", response.StatusCode, response.Header)
	}
}
