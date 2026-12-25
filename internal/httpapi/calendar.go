package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nchebili/flight-training-planner/internal/calendar"
	"github.com/nchebili/flight-training-planner/internal/planner"
)

type googleSyncRequest struct {
	AccessToken string   `json:"accessToken"`
	CalendarIDs []string `json:"calendarIds"`
}

var errChangedCalendarHorizon = errors.New("planning horizon changed; retry the calendar refresh")

func (a *API) syncGoogleCalendar(w http.ResponseWriter, r *http.Request) {
	var req googleSyncRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.AccessToken)
	if token == "" || len(token) > 4096 || strings.ContainsAny(token, "\r\n") || len(req.CalendarIDs) == 0 || len(req.CalendarIDs) > 50 {
		writeError(w, http.StatusBadRequest, "a temporary access token and 1–50 calendar IDs are required")
		return
	}
	for _, id := range req.CalendarIDs {
		if strings.TrimSpace(id) == "" || len(id) > 320 {
			writeError(w, http.StatusBadRequest, "invalid calendar ID")
			return
		}
	}
	if a.calendar == nil {
		writeError(w, http.StatusServiceUnavailable, "calendar provider unavailable")
		return
	}

	// Serialize refreshes to avoid a slow old request overwriting a newer
	// result. The state lock is not held during the network request.
	a.calendarMu.Lock()
	defer a.calendarMu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	state, err := a.store.Load()
	if err != nil {
		storageError(w, err)
		return
	}
	now := a.now()
	p := state.Preferences
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		storageError(w, err)
		return
	}
	local := now.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	buffer := time.Duration(p.BufferMinutes) * time.Minute
	from, to := day.Add(-buffer), day.AddDate(0, 0, p.HorizonDays).Add(buffer)
	intervals, err := a.calendar.Busy(r.Context(), calendar.Query{Token: token, CalendarIDs: req.CalendarIDs, From: from, To: to})
	if err != nil {
		// Do not echo provider errors or the request, which may contain
		// sensitive calendar metadata or credentials.
		writeError(w, http.StatusBadGateway, "calendar refresh failed; existing busy blocks were kept")
		return
	}
	for i := range intervals {
		if intervals[i].Start.Before(from) || intervals[i].End.After(to) || intervals[i].Start.IsZero() || !intervals[i].End.After(intervals[i].Start) {
			writeError(w, http.StatusBadGateway, "calendar returned an invalid busy interval; existing blocks were kept")
			return
		}
		intervals[i].Source = calendar.GoogleSource
	}
	updated, err := a.store.Update(func(current *planner.State) error {
		p2 := current.Preferences
		if p2.Timezone != p.Timezone || p2.HorizonDays != p.HorizonDays || p2.BufferMinutes != p.BufferMinutes {
			return errChangedCalendarHorizon
		}
		kept := make([]planner.BusyInterval, 0, len(current.Busy)+len(intervals))
		for _, b := range current.Busy {
			if b.Source != calendar.GoogleSource {
				kept = append(kept, b)
			}
		}
		current.Busy = append(kept, intervals...)
		return nil
	})
	if errors.Is(err, errChangedCalendarHorizon) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	plan, err := planner.Schedule(updated, now)
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}
