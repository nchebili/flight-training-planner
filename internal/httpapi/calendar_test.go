package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nchebili/flight-training-planner/internal/calendar"
	"github.com/nchebili/flight-training-planner/internal/planner"
)

type fakeCalendar func(context.Context, calendar.Query) ([]planner.BusyInterval, error)

func (f fakeCalendar) Busy(ctx context.Context, q calendar.Query) ([]planner.BusyInterval, error) {
	return f(ctx, q)
}

func TestGoogleSyncReplacesOnlyImportedBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := planner.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	old := planner.BusyInterval{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Source: calendar.GoogleSource}
	manual := planner.BusyInterval{Start: now.Add(48 * time.Hour), End: now.Add(49 * time.Hour), Source: "manual"}
	updated := planner.BusyInterval{Start: now.Add(2 * time.Hour), End: now.Add(3 * time.Hour)}
	state := planner.DefaultState()
	state.Topics = []planner.Topic{{ID: "weather", Title: "Weather", Minutes: 60}}
	state.Busy = []planner.BusyInterval{old, manual}
	if err := store.Replace(state); err != nil {
		t.Fatal(err)
	}
	failed := false
	p := fakeCalendar(func(_ context.Context, q calendar.Query) ([]planner.BusyInterval, error) {
		if q.Token != "example-secret" || len(q.CalendarIDs) != 1 || q.CalendarIDs[0] != "primary" ||
			!q.From.Equal(time.Date(2027, 1, 3, 23, 50, 0, 0, time.UTC)) ||
			!q.To.Equal(time.Date(2027, 1, 18, 0, 10, 0, 0, time.UTC)) {
			t.Errorf("unexpected query range or fields")
		}
		if failed {
			return nil, errors.New("example-secret must not leak")
		}
		return []planner.BusyInterval{updated}, nil
	})
	h := NewWithCalendar(store, func() time.Time { return now }, p)
	body := googleSyncRequest{AccessToken: "example-secret", CalendarIDs: []string{"primary"}}
	w := request(t, h, "POST", "/api/calendar/google", body, http.StatusOK)
	var plan planner.Plan
	if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	for _, session := range plan.Sessions {
		if session.Start.Before(updated.End.Add(10*time.Minute)) && session.End.After(updated.Start.Add(-10*time.Minute)) {
			t.Fatalf("session overlaps new calendar block: %+v", session)
		}
	}
	saved, err := store.Load()
	if err != nil || len(saved.Busy) != 2 || saved.Busy[0].Source != "manual" || saved.Busy[1].Source != calendar.GoogleSource || !saved.Busy[1].Start.Equal(updated.Start) {
		t.Fatalf("bad saved availability: %+v %v", saved.Busy, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "example-secret") || strings.Contains(w.Body.String(), "example-secret") {
		t.Fatal("credential persisted or returned")
	}
	failed = true
	w = request(t, h, "POST", "/api/calendar/google", body, http.StatusBadGateway)
	if strings.Contains(w.Body.String(), "example-secret") {
		t.Fatal("credential leaked in provider error")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatal("failed refresh changed saved state")
	}
}

func TestGoogleSyncPreservesConcurrentStudyChanges(t *testing.T) {
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	p := fakeCalendar(func(_ context.Context, _ calendar.Query) ([]planner.BusyInterval, error) {
		_, err := store.Update(func(state *planner.State) error {
			state.Topics = append(state.Topics, planner.Topic{ID: "new", Title: "New topic", Minutes: 30})
			return nil
		})
		return nil, err
	})
	h := NewWithCalendar(store, func() time.Time { return now }, p)
	request(t, h, "POST", "/api/calendar/google", googleSyncRequest{"token", []string{"primary"}}, http.StatusOK)
	state, err := store.Load()
	if err != nil || len(state.Topics) != 1 {
		t.Fatalf("concurrent edit lost: %+v, %v", state, err)
	}
}

func TestGoogleSyncRejectsStaleHorizon(t *testing.T) {
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	old := planner.BusyInterval{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Source: calendar.GoogleSource}
	_, err = store.Update(func(s *planner.State) error { s.Busy = append(s.Busy, old); return nil })
	if err != nil {
		t.Fatal(err)
	}
	p := fakeCalendar(func(_ context.Context, _ calendar.Query) ([]planner.BusyInterval, error) {
		_, err := store.Update(func(state *planner.State) error {
			state.Preferences.HorizonDays++
			return nil
		})
		return nil, err
	})
	h := NewWithCalendar(store, func() time.Time { return now }, p)
	request(t, h, "POST", "/api/calendar/google", googleSyncRequest{"token", []string{"primary"}}, http.StatusConflict)
	state, err := store.Load()
	if err != nil || len(state.Busy) != 1 || !state.Busy[0].Start.Equal(old.Start) {
		t.Fatalf("stale refresh altered availability: %+v, %v", state.Busy, err)
	}
}

func TestICSImportPreservesOtherCalendarSources(t *testing.T) {
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	state := planner.DefaultState()
	state.Busy = []planner.BusyInterval{
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Source: calendar.GoogleSource},
		{Start: now.Add(3 * time.Hour), End: now.Add(4 * time.Hour), Source: calendar.ICSSource},
	}
	if err := store.Replace(state); err != nil {
		t.Fatal(err)
	}
	h := NewWithCalendar(store, func() time.Time { return now }, nil)
	body := map[string]string{"ics": "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART:20270104T180000Z\r\nDTEND:20270104T190000Z\r\nSUMMARY:Private details\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"}
	request(t, h, "POST", "/api/calendar/ics", body, http.StatusOK)
	saved, err := store.Load()
	if err != nil || len(saved.Busy) != 2 || saved.Busy[0].Source != calendar.GoogleSource || saved.Busy[1].Source != calendar.ICSSource || !saved.Busy[1].Start.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("bad import %+v %v", saved.Busy, err)
	}
	data, _ := json.Marshal(saved)
	if strings.Contains(string(data), "Private details") {
		t.Fatal("private calendar metadata persisted")
	}
	request(t, h, "POST", "/api/calendar/ics", map[string]string{"ics": "bad"}, http.StatusBadRequest)
	after, err := store.Load()
	afterData, _ := json.Marshal(after)
	if err != nil || string(afterData) != string(data) {
		t.Fatal("bad import changed availability")
	}
}
