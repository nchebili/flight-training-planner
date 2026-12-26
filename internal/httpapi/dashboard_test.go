package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nchebili/flight-training-planner/internal/planner"
)

func TestDashboardAssets(t *testing.T) {
	h := testHandler(t)
	for _, tc := range []struct{ path, kind, expected string }{
		{"/", "text/html", "Flight training planner"},
		{"/assets/app.js", "text/javascript", "/api/deferrals"},
		{"/assets/style.css", "text/css", ".layout"},
	} {
		w := request(t, h, "GET", tc.path, nil, http.StatusOK)
		if !strings.HasPrefix(w.Header().Get("Content-Type"), tc.kind) || !strings.Contains(w.Body.String(), tc.expected) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatalf("unexpected asset response for %s", tc.path)
		}
	}
	request(t, h, "GET", "/not-found", nil, http.StatusNotFound)
}

func TestStaleDashboardWriteDoesNotLoseProgress(t *testing.T) {
	h := testHandler(t)
	initial := planner.DefaultState()
	initial.Topics = []planner.Topic{{ID: "weather", Title: "Weather", Minutes: 90}}
	request(t, h, "PUT", "/api/state", initial, http.StatusOK)
	tag := request(t, h, "GET", "/api/state", nil, http.StatusOK).Header().Get("ETag")
	if tag == "" {
		t.Fatal("missing state tag")
	}
	request(t, h, "POST", "/api/log", planner.StudyLog{ID: "log", TopicID: "weather", Minutes: 30, StudiedAt: time.Date(2027, 1, 4, 15, 0, 0, 0, time.UTC)}, http.StatusOK)
	initial.Topics[0].Title = "Updated title"
	data, _ := json.Marshal(initial)
	r := httptest.NewRequest("PUT", "/api/state", bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("If-Match", tag)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale write: %d %s", w.Code, w.Body.String())
	}
	result := request(t, h, "GET", "/api/state", nil, http.StatusOK)
	var state planner.State
	if err := json.Unmarshal(result.Body.Bytes(), &state); err != nil || len(state.Log) != 1 || state.Topics[0].Title != "Weather" {
		t.Fatalf("lost concurrent study log: %+v, %v", state, err)
	}
	tag = result.Header().Get("ETag")
	state.Topics[0].Title = "Updated title"
	data, _ = json.Marshal(state)
	r = httptest.NewRequest("PUT", "/api/state", bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("If-Match", tag)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("valid conditional write: %d %s", w.Code, w.Body.String())
	}
}

func TestDashboardReturnsMatchingStateAndPlan(t *testing.T) {
	h := testHandler(t)
	state := planner.DefaultState()
	state.Topics = []planner.Topic{{ID: "weather", Title: "Weather", Minutes: 60}}
	request(t, h, "PUT", "/api/state", state, http.StatusOK)
	request(t, h, "POST", "/api/log", planner.StudyLog{ID: "log", TopicID: "weather", Minutes: 45, StudiedAt: time.Date(2027, 1, 4, 15, 0, 0, 0, time.UTC)}, http.StatusOK)
	w := request(t, h, "GET", "/api/dashboard", nil, http.StatusOK)
	var result struct {
		State planner.State
		Plan  planner.Plan
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.State.Log) != 1 || len(result.Plan.Sessions) != 1 || result.Plan.Sessions[0].End.Sub(result.Plan.Sessions[0].Start) != 15*time.Minute {
		t.Fatalf("snapshot and plan disagree: %+v", result)
	}
	if w.Header().Get("ETag") != stateTag(result.State) {
		t.Fatal("snapshot tag does not match state")
	}
}
