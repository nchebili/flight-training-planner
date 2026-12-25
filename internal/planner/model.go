package planner

import (
	"fmt"
	"strings"
	"time"
)

type Topic struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Minutes       int      `json:"minutes"`
	Priority      int      `json:"priority"`
	TargetDate    string   `json:"targetDate,omitempty"` // YYYY-MM-DD in the study timezone.
	Prerequisites []string `json:"prerequisites,omitempty"`
}

// Record actual study time separately from a proposed schedule.
type StudyLog struct {
	ID        string    `json:"id"`
	TopicID   string    `json:"topicId"`
	Minutes   int       `json:"minutes"`
	StudiedAt time.Time `json:"studiedAt"`
}

// Windows describe local wall-clock time, not UTC; the planner converts each day.
type Window struct {
	Weekday     time.Weekday `json:"weekday"`
	StartMinute int          `json:"startMinute"`
	EndMinute   int          `json:"endMinute"`
}

type Preferences struct {
	Timezone        string   `json:"timezone"`
	Windows         []Window `json:"windows"`
	DailyMaxMinutes int      `json:"dailyMaxMinutes"`
	BlockMinutes    int      `json:"blockMinutes"`
	MinBlockMinutes int      `json:"minBlockMinutes"`
	BufferMinutes   int      `json:"bufferMinutes"`
	HorizonDays     int      `json:"horizonDays"`
}

type BusyInterval struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Source string    `json:"source,omitempty"`
}

// Deferral records a missed or intentionally moved study block.
// Only actual completed minutes reduce a topic's remaining work.
type Deferral struct {
	SessionID string    `json:"sessionId"`
	TopicID   string    `json:"topicId"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Reason    string    `json:"reason"`
}

type State struct {
	Topics      []Topic        `json:"topics"`
	Log         []StudyLog     `json:"log"`
	Preferences Preferences    `json:"preferences"`
	Busy        []BusyInterval `json:"busy"`
	Deferrals   []Deferral     `json:"deferrals,omitempty"`
}

func DefaultState() State {
	windows := []Window{}
	for _, day := range []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday} {
		windows = append(windows, Window{Weekday: day, StartMinute: 18 * 60, EndMinute: 20 * 60})
	}
	for _, day := range []time.Weekday{time.Saturday, time.Sunday} {
		windows = append(windows, Window{Weekday: day, StartMinute: 10 * 60, EndMinute: 12 * 60})
	}
	return State{
		Topics: []Topic{}, Log: []StudyLog{}, Busy: []BusyInterval{},
		Preferences: Preferences{
			Timezone: "UTC", Windows: windows, DailyMaxMinutes: 90,
			BlockMinutes: 45, MinBlockMinutes: 15, BufferMinutes: 10, HorizonDays: 14,
		},
	}
}

func (p Preferences) Validate() error {
	if p.Timezone == "" || p.Timezone == "Local" {
		return fmt.Errorf("an explicit IANA timezone is required")
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return fmt.Errorf("invalid timezone %q: %w", p.Timezone, err)
	}
	if p.DailyMaxMinutes < 1 || p.DailyMaxMinutes > 24*60 {
		return fmt.Errorf("daily max must be 1 to 1440 minutes")
	}
	if p.BlockMinutes < 1 || p.BlockMinutes > p.DailyMaxMinutes || p.MinBlockMinutes < 1 || p.MinBlockMinutes > p.BlockMinutes {
		return fmt.Errorf("block length must fit daily max and minimum block must fit block length")
	}
	if p.BufferMinutes < 0 || p.BufferMinutes > 120 {
		return fmt.Errorf("calendar buffer must be 0 to 120 minutes")
	}
	if p.HorizonDays < 1 || p.HorizonDays > 90 {
		return fmt.Errorf("planning horizon must be 1 to 90 days")
	}
	for _, w := range p.Windows {
		if w.Weekday < time.Sunday || w.Weekday > time.Saturday || w.StartMinute < 0 || w.StartMinute >= w.EndMinute || w.EndMinute > 24*60 {
			return fmt.Errorf("invalid availability window: %+v", w)
		}
	}
	return nil
}

func (s State) Validate() error {
	if err := s.Preferences.Validate(); err != nil {
		return err
	}
	if len(s.Topics) > 500 {
		return fmt.Errorf("at most 500 topics are supported")
	}
	topics := make(map[string]Topic, len(s.Topics))
	for _, t := range s.Topics {
		if strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.Title) == "" || len(t.ID) > 128 || len(t.Title) > 300 {
			return fmt.Errorf("each topic requires an ID and title")
		}
		if _, ok := topics[t.ID]; ok {
			return fmt.Errorf("duplicate topic ID %q", t.ID)
		}
		if t.Minutes < 1 || t.Minutes > 100000 || t.Priority < 0 || t.Priority > 3 {
			return fmt.Errorf("invalid estimate or priority for topic %q", t.ID)
		}
		if t.TargetDate != "" {
			if _, err := time.Parse(time.DateOnly, t.TargetDate); err != nil {
				return fmt.Errorf("invalid target date for topic %q", t.ID)
			}
		}
		topics[t.ID] = t
	}
	// A DFS validates references and rejects prerequisite cycles in linear time.
	visited := map[string]uint8{}
	var visit func(string) error
	visit = func(id string) error {
		switch visited[id] {
		case 1:
			return fmt.Errorf("prerequisite cycle at %q", id)
		case 2:
			return nil
		}
		t, ok := topics[id]
		if !ok {
			return fmt.Errorf("unknown prerequisite %q", id)
		}
		visited[id] = 1
		seen := map[string]bool{}
		for _, p := range t.Prerequisites {
			if seen[p] {
				return fmt.Errorf("duplicate prerequisite %q for %q", p, id)
			}
			seen[p] = true
			if err := visit(p); err != nil {
				return err
			}
		}
		visited[id] = 2
		return nil
	}
	for _, t := range s.Topics {
		if err := visit(t.ID); err != nil {
			return err
		}
	}
	logIDs := map[string]bool{}
	for _, record := range s.Log {
		if strings.TrimSpace(record.ID) == "" || logIDs[record.ID] || record.Minutes < 1 || record.Minutes > 1440 || record.StudiedAt.IsZero() {
			return fmt.Errorf("invalid or duplicate study record %q", record.ID)
		}
		if _, ok := topics[record.TopicID]; !ok {
			return fmt.Errorf("study record references missing topic %q", record.TopicID)
		}
		logIDs[record.ID] = true
	}
	deferredIDs := map[string]bool{}
	for _, d := range s.Deferrals {
		if _, ok := topics[d.TopicID]; !ok {
			return fmt.Errorf("deferral references missing topic %q", d.TopicID)
		}
		if err := d.Validate(); err != nil {
			return err
		}
		if deferredIDs[d.SessionID] {
			return fmt.Errorf("duplicate deferral %q", d.SessionID)
		}
		deferredIDs[d.SessionID] = true
	}
	for _, b := range s.Busy {
		if b.Start.IsZero() || !b.End.After(b.Start) {
			return fmt.Errorf("busy interval requires an end after its start")
		}
	}
	return nil
}

func (s State) RemainingMinutes() map[string]int {
	remaining := make(map[string]int, len(s.Topics))
	for _, t := range s.Topics {
		remaining[t.ID] = t.Minutes
	}
	for _, l := range s.Log {
		if n, ok := remaining[l.TopicID]; ok {
			remaining[l.TopicID] = max(0, n-l.Minutes)
		}
	}
	return remaining
}

func (d Deferral) Validate() error {
	if d.Start.IsZero() || !d.End.After(d.Start) || d.End.Sub(d.Start) > 24*time.Hour || d.SessionID != sessionID(d.TopicID, d.Start) {
		return fmt.Errorf("invalid study block deferral")
	}
	if d.Reason != "missed" && d.Reason != "reschedule" {
		return fmt.Errorf("deferral reason must be missed or reschedule")
	}
	return nil
}
