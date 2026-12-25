package calendar

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/nchebili/flight-training-planner/internal/planner"
)

const googleFreeBusyURL = "https://www.googleapis.com/calendar/v3/freeBusy"
const GoogleSource = "google-calendar"

// Query contains only the temporary access token and requested calendar IDs.
// The caller must never persist or log the token.
type Query struct {
	Token       string
	CalendarIDs []string
	From        time.Time
	To          time.Time
}

type FreeBusyProvider interface {
	Busy(context.Context, Query) ([]planner.BusyInterval, error)
}

type Google struct {
	client   *http.Client
	endpoint string
}

func NewGoogle() *Google {
	return &Google{
		endpoint: googleFreeBusyURL,
		client: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type calendarID struct {
	ID string `json:"id"`
}

type freeBusyRequest struct {
	TimeMin              time.Time    `json:"timeMin"`
	TimeMax              time.Time    `json:"timeMax"`
	TimeZone             string       `json:"timeZone"`
	CalendarExpansionMax int          `json:"calendarExpansionMax"`
	Items                []calendarID `json:"items"`
}

type freeBusyResult struct {
	Errors []struct {
		Reason string `json:"reason"`
	} `json:"errors"`
	Busy []struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	} `json:"busy"`
}

func (g *Google) Busy(ctx context.Context, q Query) ([]planner.BusyInterval, error) {
	if strings.TrimSpace(q.Token) == "" || q.From.IsZero() || !q.To.After(q.From) || q.To.Sub(q.From) > 100*24*time.Hour {
		return nil, fmt.Errorf("invalid calendar query")
	}
	if len(q.CalendarIDs) == 0 || len(q.CalendarIDs) > 50 {
		return nil, fmt.Errorf("provide between 1 and 50 calendar IDs")
	}
	payload := freeBusyRequest{TimeMin: q.From, TimeMax: q.To, TimeZone: "UTC", CalendarExpansionMax: 50}
	seen := map[string]bool{}
	for _, id := range q.CalendarIDs {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 320 {
			return nil, fmt.Errorf("invalid calendar ID")
		}
		if !seen[id] {
			payload.Items = append(payload.Items, calendarID{ID: id})
			seen[id] = true
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("could not prepare Google calendar request")
	}
	req.Header.Set("Authorization", "Bearer "+q.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Google calendar request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google Calendar returned HTTP %d", resp.StatusCode)
	}
	var result struct {
		TimeMin   time.Time                 `json:"timeMin"`
		TimeMax   time.Time                 `json:"timeMax"`
		Calendars map[string]freeBusyResult `json:"calendars"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("invalid Google free/busy response")
	}
	if !result.TimeMin.Equal(q.From) || !result.TimeMax.Equal(q.To) {
		return nil, fmt.Errorf("Google calendar response covers a different time range")
	}
	out := []planner.BusyInterval{}
	for _, item := range payload.Items {
		cal, ok := result.Calendars[item.ID]
		if !ok || len(cal.Errors) > 0 {
			// Failing closed avoids treating a missing calendar as free time.
			return nil, fmt.Errorf("could not retrieve all requested calendars")
		}
		for _, b := range cal.Busy {
			if b.Start.IsZero() || !b.End.After(b.Start) {
				return nil, fmt.Errorf("invalid busy interval from Google Calendar")
			}
			start, end := b.Start, b.End
			if start.Before(q.From) {
				start = q.From
			}
			if end.After(q.To) {
				end = q.To
			}
			if end.After(start) {
				out = append(out, planner.BusyInterval{Start: start.UTC(), End: end.UTC(), Source: GoogleSource})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}
