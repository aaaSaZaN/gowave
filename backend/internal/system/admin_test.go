package system

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestQueueRetryCancelAndRedaction(t *testing.T) {
	db := testdb.Open(t)
	tools := NewTools(db, "test")
	for _, state := range []string{"running", "failed"} {
		if err := db.Create(&database.Job{ID: state, Kind: "test-" + state, State: state, Attempts: 3, LastError: "<error>", Payload: "private-data"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, accept := range []string{"application/json", "text/html"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		tools.queues(w, r)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "test-failed") || strings.Contains(body, "test-running") || strings.Contains(body, "private-data") || strings.Contains(body, "<error>") {
			t.Errorf("unexpected %s queue contents", accept)
		}
	}
	router := chi.NewRouter()
	router.Post("/{id}/retry", tools.retry)
	router.Post("/{id}/cancel", tools.cancel)
	for _, tc := range []struct {
		path  string
		want  int
		state string
	}{
		{"/running/cancel", 404, "running"}, {"/failed/retry", 303, "pending"}, {"/failed/retry", 404, "pending"}, {"/failed/cancel", 303, "cancelled"}, {"/failed/cancel", 404, "cancelled"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", tc.path, nil))
		var job database.Job
		if err := db.First(&job, "id=?", strings.Split(tc.path, "/")[1]).Error; err != nil || w.Code != tc.want || job.State != tc.state {
			t.Fatalf("%s: %d %s %v", tc.path, w.Code, job.State, err)
		}
		if job.State == "pending" && (job.Attempts != 0 || job.LastError != "") {
			t.Fatal("retry retained failure details")
		}
	}
}

func TestSettingsPersistPartialChanges(t *testing.T) {
	db := testdb.Open(t)
	handler := NewHandler(db)
	for _, body := range []string{
		`{"passwordSettings":{"enabled":false},"passkeySettings":{"enabled":true},"oauth2Settings":{"github":{"enabled":true},"yandex":{}}}`,
		`{"brandingSettings":{"title":"Private panel","logoUrl":"/logo.svg"}}`,
	} {
		w := httptest.NewRecorder()
		handler.UpdateSettings(w, httptest.NewRequest("PATCH", "/", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	var row database.PanelSetting
	if err := db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Title != "Private panel" || row.LogoURL != "/logo.svg" || row.PasswordAuthEnabled || !strings.Contains(row.OAuth2Settings, "github") || strings.Contains(row.OAuth2Settings, "yandex") {
		t.Fatal("unexpected saved settings")
	}
}

func TestRestoreRejectsInvalidUpload(t *testing.T) {
	h := NewHandler(testdb.Open(t))
	h.OnRestored = func() { t.Fatal("unexpected restore notification") }
	for _, field := range []string{"wrong", "file"} {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		file, err := writer.CreateFormFile(field, "invalid.tar.gz")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte("invalid")); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/", &body)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		w := httptest.NewRecorder()
		h.RestoreBackup(w, r)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "E000") {
			t.Fatalf("invalid backup: %d %s", w.Code, w.Body)
		}
	}
}

func TestPrettyByteBoundaries(t *testing.T) {
	for b, want := range map[int64]string{0: "0", 1023: "1023.00 B", 1024: "1.00 KiB", -1536: "-1.50 KiB", 1 << 30: "1.00 GiB", 1 << 60: "1024.00 PiB"} {
		if got := formatPrettyBytes(b); got != want {
			t.Errorf("%d: %s, want %s", b, got, want)
		}
	}
}
