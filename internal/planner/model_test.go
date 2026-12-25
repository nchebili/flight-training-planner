package planner

import (
	"testing"
	"time"
)

func TestStateValidation(t *testing.T) {
	tests := []struct {
		name string
		edit func(*State)
	}{
		{"duplicate topic", func(s *State) { s.Topics = append(s.Topics, s.Topics[0]) }},
		{"unknown prerequisite", func(s *State) { s.Topics[0].Prerequisites = []string{"missing"} }},
		{"cycle", func(s *State) { s.Topics[0].Prerequisites = []string{"b"} }},
		{"invalid target date", func(s *State) { s.Topics[0].TargetDate = "2027-02-30" }},
		{"invalid timezone", func(s *State) { s.Preferences.Timezone = "Planet/Mars" }},
		{"invalid window", func(s *State) { s.Preferences.Windows[0].StartMinute = 1500 }},
		{"invalid block", func(s *State) { s.Preferences.MinBlockMinutes = 100 }},
		{"missing topic in log", func(s *State) { s.Log = []StudyLog{{ID: "1", TopicID: "missing", Minutes: 10, StudiedAt: time.Now()}} }},
		{"reversed interval", func(s *State) { s.Busy = []BusyInterval{{Start: time.Now(), End: time.Now().Add(-time.Hour)}} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := DefaultState()
			s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 60}, {ID: "b", Title: "Planning", Minutes: 45, Prerequisites: []string{"a"}}}
			if err := s.Validate(); err != nil {
				t.Fatalf("valid state rejected: %v", err)
			}
			tt.edit(&s)
			if err := s.Validate(); err == nil {
				t.Fatal("invalid state accepted")
			}
		})
	}
}

func TestRemainingMinutes(t *testing.T) {
	s := DefaultState()
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 90}, {ID: "b", Title: "Planning", Minutes: 30}, {ID: "c", Title: "Other", Minutes: 15}}
	now := time.Now()
	s.Log = []StudyLog{
		{ID: "1", TopicID: "a", Minutes: 15, StudiedAt: now},
		{ID: "2", TopicID: "a", Minutes: 30, StudiedAt: now},
		{ID: "3", TopicID: "b", Minutes: 45, StudiedAt: now},
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	got := s.RemainingMinutes()
	if got["a"] != 45 || got["b"] != 0 || got["c"] != 15 {
		t.Fatalf("remaining = %#v", got)
	}
}
