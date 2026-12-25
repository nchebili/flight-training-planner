package httpapi

import (
	"encoding/json"
	"github.com/nchebili/flight-training-planner/internal/planner"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()
	testHandler(t).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content type = %q", got)
	}
	var body map[string]string
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Fatalf("unexpected response: %v", body)
	}
}

func TestHealthRejectsPost(t *testing.T) {
	w := httptest.NewRecorder()
	testHandler(t).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/health", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "planner.json"))
	if err != nil {
		t.Fatal(err)
	}
	return New(store, func() time.Time {
		return time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	})
}
