package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/nchebili/flight-training-planner/internal/planner"
)

func request(t *testing.T, h http.Handler, method, path string, body any, want int) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: status %d, want %d, body %s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

func TestPlannerRoundTrip(t *testing.T) {
	h := testHandler(t)
	w := request(t, h, "GET", "/api/state", nil, http.StatusOK)
	var state planner.State
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	state.Topics = []planner.Topic{{ID: "a", Title: "Weather", Minutes: 60}}
	request(t, h, "PUT", "/api/state", state, http.StatusOK)
	w = request(t, h, "GET", "/api/plan", nil, http.StatusOK)
	var plan planner.Plan
	if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) != 2 {
		t.Fatalf("unexpected sessions: %+v", plan)
	}
	record := planner.StudyLog{ID: "log", TopicID: "a", Minutes: 45, StudiedAt: time.Date(2027, 1, 4, 15, 0, 0, 0, time.UTC)}
	request(t, h, "POST", "/api/log", record, http.StatusOK)
	request(t, h, "POST", "/api/log", record, http.StatusOK)
	w = request(t, h, "GET", "/api/plan", nil, http.StatusOK)
	if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) != 1 || plan.Sessions[0].End.Sub(plan.Sessions[0].Start) != 15*time.Minute {
		t.Fatalf("plan did not retain progress or double-counted retry: %+v", plan)
	}
	record.Minutes++
	request(t, h, "POST", "/api/log", record, http.StatusConflict)
}

func TestInvalidStateRejected(t *testing.T) {
	h := testHandler(t)
	s := planner.DefaultState()
	s.Preferences.Timezone = "bad"
	request(t, h, "PUT", "/api/state", s, http.StatusBadRequest)
	request(t, h, "POST", "/api/log", planner.StudyLog{}, http.StatusBadRequest)
}

func TestJSONContentTypeAndUnknownFields(t *testing.T) {
	h := testHandler(t)
	request(t, h, "PUT", "/api/state", nil, http.StatusUnsupportedMediaType)
	request(t, h, "PUT", "/api/state", map[string]string{"unexpected": "field"}, http.StatusBadRequest)
}

func TestDeferSessionAPI(t *testing.T) {
	h := testHandler(t)
	state := planner.DefaultState()
	state.Topics = []planner.Topic{{ID: "weather", Title: "Weather", Minutes: 90}}
	request(t, h, "PUT", "/api/state", state, http.StatusOK)
	w := request(t, h, "GET", "/api/plan", nil, http.StatusOK)
	var first planner.Plan
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil || len(first.Sessions) == 0 {
		t.Fatalf("missing initial plan: %v, %+v", err, first)
	}
	block := first.Sessions[0]
	d := planner.Deferral{SessionID: block.ID, TopicID: block.TopicID, Start: block.Start, End: block.End, Reason: "reschedule"}
	w = request(t, h, "POST", "/api/deferrals", d, http.StatusOK)
	var next planner.Plan
	if err := json.Unmarshal(w.Body.Bytes(), &next); err != nil || len(next.Sessions) == 0 {
		t.Fatalf("missing new plan: %v, %+v", err, next)
	}
	if next.Sessions[0].Start.Before(block.End) {
		t.Fatal("deferred block returned in new plan")
	}
	request(t, h, "POST", "/api/deferrals", d, http.StatusOK)
	// Log progress and add another independent busy interval before undoing
	// the move. A restore must not overwrite these newer changes.
	record := planner.StudyLog{ID: "progress", TopicID: "weather", Minutes: 15, StudiedAt: time.Date(2027, 1, 4, 15, 0, 0, 0, time.UTC)}
	request(t, h, "POST", "/api/log", record, http.StatusOK)
	w = request(t, h, "GET", "/api/state", nil, http.StatusOK)
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	state.Busy = []planner.BusyInterval{{Start: block.End.Add(48 * time.Hour), End: block.End.Add(49 * time.Hour), Source: "manual"}}
	request(t, h, "PUT", "/api/state", state, http.StatusOK)
	path := "/api/deferrals/" + d.SessionID
	w = request(t, h, "DELETE", path, nil, http.StatusOK)
	var restored planner.Plan
	if err := json.Unmarshal(w.Body.Bytes(), &restored); err != nil || len(restored.Sessions) == 0 || !restored.Sessions[0].Start.Equal(block.Start) {
		t.Fatalf("original time wasn't released: %+v, %v", restored, err)
	}
	request(t, h, "DELETE", path, nil, http.StatusOK)
	w = request(t, h, "GET", "/api/state", nil, http.StatusOK)
	state = planner.State{}
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || len(state.Deferrals) != 0 || len(state.Log) != 1 || len(state.Busy) != 1 {
		t.Fatalf("restore modified unrelated state: %+v, %v", state, err)
	}
	d.SessionID = "invalid"
	request(t, h, "POST", "/api/deferrals", d, http.StatusBadRequest)
}

func TestNotifyOnlyAfterSuccessfulMutation(t *testing.T) {
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	h := NewConfigured(store, func() time.Time { return time.Now() }, nil, func(context.Context) error {
		calls++
		return errors.New("background unavailable")
	})
	s := planner.DefaultState()
	s.Preferences.Timezone = "bad"
	request(t, h, "PUT", "/api/state", s, http.StatusBadRequest)
	if calls != 0 {
		t.Fatal("invalid mutation triggered notifier")
	}
	s = planner.DefaultState()
	s.Topics = []planner.Topic{{ID: "x", Title: "Weather", Minutes: 30}}
	request(t, h, "PUT", "/api/state", s, http.StatusOK)
	saved, err := store.Load()
	if calls != 1 || err != nil || len(saved.Topics) != 1 {
		t.Fatalf("notification failure affected saved state: %d, %+v, %v", calls, saved, err)
	}
}
