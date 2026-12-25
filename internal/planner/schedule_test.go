package planner

import (
	"reflect"
	"testing"
	"time"
)

func fixture(t *testing.T) (State, time.Time) {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 4, 17, 0, 0, 0, loc)
	s := DefaultState()
	s.Preferences.Timezone = loc.String()
	s.Preferences.HorizonDays = 1
	s.Preferences.Windows = []Window{{time.Monday, 18 * 60, 21 * 60}}
	return s, now
}

func TestScheduleAvoidsBusyIntervals(t *testing.T) {
	s, now := fixture(t)
	s.Preferences.DailyMaxMinutes = 120
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 120}}
	s.Busy = []BusyInterval{{Start: now.Add(2 * time.Hour), End: now.Add(2*time.Hour + 30*time.Minute)}}
	got, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	bufferedStart := s.Busy[0].Start.Add(-10 * time.Minute)
	bufferedEnd := s.Busy[0].End.Add(10 * time.Minute)
	var total int
	for _, block := range got.Sessions {
		if block.Start.Before(bufferedEnd) && block.End.After(bufferedStart) {
			t.Errorf("overlaps appointment with buffer: %+v", block)
		}
		total += int(block.End.Sub(block.Start) / time.Minute)
	}
	if total != 120 || len(got.Unscheduled) != 0 {
		t.Fatalf("wanted 120 minutes scheduled, got %d %+v", total, got.Unscheduled)
	}
}

func TestSchedulePrerequisitesAndDeadlines(t *testing.T) {
	s, now := fixture(t)
	s.Topics = []Topic{
		{ID: "b", Title: "Planning", Minutes: 45, Priority: 3, Prerequisites: []string{"a"}, TargetDate: "2027-01-03"},
		{ID: "a", Title: "Weather", Minutes: 45},
		{ID: "c", Title: "Other", Minutes: 45},
	}
	plan, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) != 2 || plan.Sessions[0].TopicID != "a" || plan.Sessions[1].TopicID != "b" || !plan.Sessions[1].Late {
		t.Fatalf("incorrect prerequisite order or late flag: %+v", plan.Sessions)
	}
	if len(plan.Unscheduled) != 1 || plan.Unscheduled[0].TopicID != "c" {
		t.Fatalf("incorrect remaining: %+v", plan.Unscheduled)
	}
}

func TestScheduleDoesNotDoubleCountCompletedStudy(t *testing.T) {
	s, now := fixture(t)
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 90}, {ID: "b", Title: "Other", Minutes: 90}}
	s.Log = []StudyLog{{ID: "log", TopicID: "a", Minutes: 45, StudiedAt: now.Add(-time.Hour)}}
	plan, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) != 1 || plan.Sessions[0].TopicID != "a" || plan.Sessions[0].End.Sub(plan.Sessions[0].Start) != 45*time.Minute {
		t.Fatalf("daily cap did not account for completed study: %+v", plan.Sessions)
	}
}

func TestScheduleMergesOverlappingWindows(t *testing.T) {
	s, now := fixture(t)
	s.Preferences.DailyMaxMinutes = 240
	s.Preferences.Windows = append(s.Preferences.Windows, Window{time.Monday, 19 * 60, 22 * 60})
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 300}}
	plan, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	var total int
	for i, block := range plan.Sessions {
		if i > 0 && block.Start.Before(plan.Sessions[i-1].End) {
			t.Fatal("overlapping study sessions")
		}
		total += int(block.End.Sub(block.Start) / time.Minute)
	}
	if total != 240 || plan.Unscheduled[0].Minutes != 60 {
		t.Fatalf("unexpected schedule: %+v", plan)
	}
	again, err := Schedule(s, now)
	if err != nil || !reflect.DeepEqual(plan, again) {
		t.Fatal("plan is not deterministic")
	}
}

func TestScheduleShortFinalBlock(t *testing.T) {
	s, now := fixture(t)
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 50}}
	got, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sessions) != 2 || got.Sessions[1].End.Sub(got.Sessions[1].Start) != 5*time.Minute || len(got.Unscheduled) != 0 {
		t.Fatalf("short remainder not scheduled: %+v", got)
	}
}

func TestScheduleAcrossDaylightSaving(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2027, 3, 13, 0, 0, 0, 0, loc)
	s := DefaultState()
	s.Preferences.Timezone = loc.String()
	s.Preferences.HorizonDays = 2
	s.Preferences.DailyMaxMinutes = 60
	s.Preferences.Windows = []Window{{time.Saturday, 18 * 60, 20 * 60}, {time.Sunday, 18 * 60, 20 * 60}}
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 120}}
	plan, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) != 4 || plan.Sessions[0].Start.Hour() != 18 || plan.Sessions[2].Start.Hour() != 18 {
		t.Fatalf("local wall-clock start changed: %+v", plan.Sessions)
	}
	_, firstOffset := plan.Sessions[0].Start.Zone()
	_, secondOffset := plan.Sessions[2].Start.Zone()
	if secondOffset-firstOffset != 3600 {
		t.Fatal("schedule did not account for daylight saving offset")
	}
}

func TestScheduleRespectsCurrentTime(t *testing.T) {
	s, now := fixture(t)
	now = now.Add(time.Hour + 10*time.Minute + 20*time.Second)
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 45}}
	plan, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) == 0 || plan.Sessions[0].Start.Before(now) || plan.Sessions[0].Start.Second() != 0 {
		t.Fatalf("plan starts in the past: %+v", plan)
	}
}

func TestScheduleReturnsStudyTimezoneAfterCalendarConflict(t *testing.T) {
	s, now := fixture(t)
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 45}}
	s.Busy = []BusyInterval{{Start: now.UTC(), End: now.Add(90 * time.Minute).UTC()}}
	plan, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sessions) != 1 || plan.Sessions[0].Start.Location().String() != s.Preferences.Timezone {
		t.Fatalf("expected local zone: %+v", plan.Sessions)
	}
}

func TestRescheduledSessionMovesWithoutLosingProgress(t *testing.T) {
	s, now := fixture(t)
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 90}}
	first, err := Schedule(s, now)
	if err != nil || len(first.Sessions) != 2 {
		t.Fatalf("expected initial plan: %+v, %v", first, err)
	}
	block := first.Sessions[0]
	s.Deferrals = []Deferral{{SessionID: block.ID, TopicID: block.TopicID, Start: block.Start, End: block.End, Reason: "reschedule"}}
	next, err := Schedule(s, now)
	if err != nil || len(next.Sessions) != 2 || len(next.Unscheduled) != 0 {
		t.Fatalf("expected replanned sessions: %+v, %v", next, err)
	}
	if next.Sessions[0].Start.Before(block.End) {
		t.Fatal("study was placed back in deferred time")
	}
	if s.RemainingMinutes()["a"] != 90 {
		t.Fatal("deferral was counted as completed study")
	}
}

func TestMissedSessionRollsForward(t *testing.T) {
	s, now := fixture(t)
	s.Topics = []Topic{{ID: "a", Title: "Weather", Minutes: 70}}
	first, err := Schedule(s, now)
	if err != nil {
		t.Fatal(err)
	}
	missed := first.Sessions[0]
	s.Deferrals = []Deferral{{SessionID: missed.ID, TopicID: missed.TopicID, Start: missed.Start, End: missed.End, Reason: "missed"}}
	next, err := Schedule(s, missed.End.Add(time.Minute))
	if err != nil || len(next.Sessions) != 2 {
		t.Fatalf("could not recover missed block: %+v, %v", next, err)
	}
	if !next.Sessions[0].Start.After(missed.End) {
		t.Fatal("missed time reused")
	}
}
