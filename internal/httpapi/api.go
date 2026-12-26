package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/nchebili/flight-training-planner/internal/calendar"
	"github.com/nchebili/flight-training-planner/internal/planner"
)

const maxBodyBytes = 16 << 20

type API struct {
	store      *planner.FileStore
	now        func() time.Time
	calendar   calendar.FreeBusyProvider
	calendarMu sync.Mutex
	notify     func(context.Context) error
}

func New(store *planner.FileStore, clock func() time.Time) http.Handler {
	return NewWithCalendar(store, clock, calendar.NewGoogle())
}

func NewWithCalendar(store *planner.FileStore, clock func() time.Time, provider calendar.FreeBusyProvider) http.Handler {
	return NewConfigured(store, clock, provider, nil)
}

// NewConfigured adds an optional durable-replan notifier after committed writes.
func NewConfigured(store *planner.FileStore, clock func() time.Time, provider calendar.FreeBusyProvider, notify func(context.Context) error) http.Handler {
	a := &API{store: store, now: clock, calendar: provider, notify: notify}
	mux := http.NewServeMux()
	registerDashboard(mux)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/state", a.getState)
	mux.HandleFunc("PUT /api/state", a.putState)
	mux.HandleFunc("GET /api/plan", a.getPlan)
	mux.HandleFunc("GET /api/dashboard", a.getDashboard)
	mux.HandleFunc("POST /api/log", a.logStudy)
	mux.HandleFunc("POST /api/deferrals", a.deferSession)
	mux.HandleFunc("DELETE /api/deferrals/{sessionID}", a.restoreSession)
	mux.HandleFunc("POST /api/calendar/google", a.syncGoogleCalendar)
	mux.HandleFunc("POST /api/calendar/ics", a.importICS)
	return mux
}

func (a *API) getState(w http.ResponseWriter, r *http.Request) {
	state, err := a.store.Load()
	if err != nil {
		storageError(w, err)
		return
	}
	w.Header().Set("ETag", stateTag(state))
	writeJSON(w, http.StatusOK, state)
}

func (a *API) putState(w http.ResponseWriter, r *http.Request) {
	var state planner.State
	if !decodeJSON(w, r, &state) {
		return
	}
	if err := state.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_, err := a.store.Update(func(current *planner.State) error {
		if expected := r.Header.Get("If-Match"); expected != "" && expected != stateTag(*current) {
			return errStaleState
		}
		*current = state
		return nil
	})
	if errors.Is(err, errStaleState) {
		writeError(w, http.StatusPreconditionFailed, "planner changed since you opened it; reload before saving")
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	a.changed()
	writeJSON(w, http.StatusOK, state)
}

func (a *API) getPlan(w http.ResponseWriter, r *http.Request) {
	state, err := a.store.Load()
	if err != nil {
		storageError(w, err)
		return
	}
	plan, err := planner.Schedule(state, a.now())
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// getDashboard takes one snapshot so the progress, plan and edit tag agree,
// even if another tab writes study progress while this request is running.
func (a *API) getDashboard(w http.ResponseWriter, r *http.Request) {
	state, err := a.store.Load()
	if err != nil {
		storageError(w, err)
		return
	}
	plan, err := planner.Schedule(state, a.now())
	if err != nil {
		storageError(w, err)
		return
	}
	w.Header().Set("ETag", stateTag(state))
	writeJSON(w, http.StatusOK, struct {
		State planner.State `json:"state"`
		Plan  planner.Plan  `json:"plan"`
	}{state, plan})
}

var errStaleState = errors.New("stale planner state")

func stateTag(state planner.State) string {
	data, _ := json.Marshal(state)
	return fmt.Sprintf("\"%x\"", sha256.Sum256(data))
}

var errConflict = errors.New("study record already exists")

type invalidRecord struct{ message string }

func (e invalidRecord) Error() string { return e.message }

func (a *API) logStudy(w http.ResponseWriter, r *http.Request) {
	var record planner.StudyLog
	if !decodeJSON(w, r, &record) {
		return
	}
	if record.StudiedAt.After(a.now()) {
		writeError(w, http.StatusBadRequest, "study time cannot be in the future")
		return
	}
	updated, err := a.store.Update(func(state *planner.State) error {
		for _, existing := range state.Log {
			if existing.ID == record.ID {
				if existing.TopicID == record.TopicID && existing.Minutes == record.Minutes && existing.StudiedAt.Equal(record.StudiedAt) {
					return nil // Safe retry of the same request.
				}
				return errConflict
			}
		}
		state.Log = append(state.Log, record)
		if err := state.Validate(); err != nil {
			return invalidRecord{err.Error()}
		}
		return nil
	})
	if errors.Is(err, errConflict) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	var bad invalidRecord
	if errors.As(err, &bad) {
		writeError(w, http.StatusBadRequest, bad.Error())
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	a.changed()
	writeJSON(w, http.StatusOK, updated)
}

func (a *API) deferSession(w http.ResponseWriter, r *http.Request) {
	var record planner.Deferral
	if !decodeJSON(w, r, &record) {
		return
	}
	if err := record.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := a.now()
	if record.Reason == "missed" && record.Start.After(now) {
		writeError(w, http.StatusBadRequest, "a future study block cannot be marked missed")
		return
	}
	updated, err := a.store.Update(func(state *planner.State) error {
		for _, existing := range state.Deferrals {
			if existing.SessionID == record.SessionID {
				if existing.TopicID == record.TopicID && existing.Start.Equal(record.Start) &&
					existing.End.Equal(record.End) && existing.Reason == record.Reason {
					return nil
				}
				return errConflict
			}
		}
		state.Deferrals = append(state.Deferrals, record)
		if err := state.Validate(); err != nil {
			return invalidRecord{err.Error()}
		}
		return nil
	})
	if errors.Is(err, errConflict) {
		writeError(w, http.StatusConflict, "study block already deferred")
		return
	}
	var bad invalidRecord
	if errors.As(err, &bad) {
		writeError(w, http.StatusBadRequest, bad.Error())
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	a.changed()
	plan, err := planner.Schedule(updated, now)
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// restoreSession releases only the selected study slot. It does not change
// study progress, topic settings or other calendar commitments.
func (a *API) restoreSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("sessionID")
	updated, err := a.store.Update(func(state *planner.State) error {
		for i, record := range state.Deferrals {
			if record.SessionID == id {
				state.Deferrals = append(state.Deferrals[:i], state.Deferrals[i+1:]...)
				break
			}
		}
		return nil // Repeating a successful restore is harmless.
	})
	if err != nil {
		storageError(w, err)
		return
	}
	a.changed()
	plan, err := planner.Schedule(updated, a.now())
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dest any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "request is too large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		}
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "request must contain exactly one JSON value")
		return false
	}
	return true
}

func storageError(w http.ResponseWriter, err error) {
	// Do not reveal file paths or state contents to clients.
	log.Printf("planner state operation failed: %v", err)
	writeError(w, http.StatusInternalServerError, "could not read or save planner state")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// A notifier failure must not roll back or misreport a successful state write.
// A running workflow's timer will read the latest on-disk state on its next tick.
func (a *API) changed() {
	if a.notify == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.notify(ctx); err != nil {
		log.Print("background replan notification failed; local plan remains available")
	}
}
