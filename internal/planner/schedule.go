package planner

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"time"
)

type Session struct {
	ID      string    `json:"id"`
	TopicID string    `json:"topicId"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Late    bool      `json:"late"`
}

type Unscheduled struct {
	TopicID string `json:"topicId"`
	Minutes int    `json:"minutes"`
	Reason  string `json:"reason"`
}

type Plan struct {
	GeneratedAt time.Time     `json:"generatedAt"`
	Timezone    string        `json:"timezone"`
	Sessions    []Session     `json:"sessions"`
	Unscheduled []Unscheduled `json:"unscheduled"`
}

type interval struct {
	start, end time.Time
}

// Schedule builds a proposed study plan from the caller's current state and
// clock. It never records completion or changes the input.
func Schedule(state State, now time.Time) (Plan, error) {
	if now.IsZero() {
		return Plan{}, fmt.Errorf("planning time is required")
	}
	if err := state.Validate(); err != nil {
		return Plan{}, err
	}
	p := state.Preferences
	loc, _ := time.LoadLocation(p.Timezone)
	local := now.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	// Start at the next whole minute, never before the requested time.
	earliest := now.Truncate(time.Minute)
	if earliest.Before(now) {
		earliest = earliest.Add(time.Minute)
	}
	out := Plan{GeneratedAt: now, Timezone: p.Timezone, Sessions: []Session{}, Unscheduled: []Unscheduled{}}

	remaining := state.RemainingMinutes()
	topics := append([]Topic(nil), state.Topics...)
	sort.SliceStable(topics, func(i, j int) bool {
		a, b := topics[i], topics[j]
		if a.TargetDate != b.TargetDate {
			if a.TargetDate == "" {
				return false
			}
			if b.TargetDate == "" {
				return true
			}
			return a.TargetDate < b.TargetDate
		}
		return a.Priority > b.Priority
	})
	busy := make([]interval, 0, len(state.Busy))
	buffer := time.Duration(p.BufferMinutes) * time.Minute
	for _, b := range state.Busy {
		busy = append(busy, interval{b.Start.Add(-buffer), b.End.Add(buffer)})
	}
	// A deferred block stays unavailable, without the appointment buffer.
	// Its study minutes remain in the backlog and can move to other times.
	for _, d := range state.Deferrals {
		busy = append(busy, interval{d.Start, d.End})
	}
	busy = mergeIntervals(busy)
	completedPerDay := map[string]int{}
	for _, log := range state.Log {
		completedPerDay[log.StudiedAt.In(loc).Format(time.DateOnly)] += log.Minutes
	}

	for offset := 0; offset < p.HorizonDays; offset++ {
		date := day.AddDate(0, 0, offset)
		dayKey := date.Format(time.DateOnly)
		budget := max(0, p.DailyMaxMinutes-completedPerDay[dayKey])
		var windows []interval
		for _, w := range p.Windows {
			if w.Weekday != date.Weekday() {
				continue
			}
			start, okStart := wallTime(date, w.StartMinute)
			end, okEnd := wallTime(date, w.EndMinute)
			// A nonexistent wall time during a DST change should not silently
			// become a different availability window.
			if !okStart || !okEnd || !end.After(start) {
				continue
			}
			if start.Before(earliest) {
				start = earliest
			}
			if end.After(start) {
				windows = append(windows, interval{start, end})
			}
		}
		for _, slot := range subtractIntervals(mergeIntervals(windows), busy) {
			cursor := slot.start.In(loc)
			// Busy boundaries may have seconds; round up so durations are integral.
			if rounded := cursor.Truncate(time.Minute); cursor.After(rounded) {
				cursor = rounded.Add(time.Minute)
			}
			for budget > 0 {
				available := int(slot.end.Sub(cursor) / time.Minute)
				if available <= 0 {
					break
				}
				limit := min(available, budget, p.BlockMinutes)
				index := -1
				minutes := 0
				for i, topic := range topics {
					left := remaining[topic.ID]
					if left <= 0 || !prerequisitesDone(topic, remaining) {
						continue
					}
					n := min(left, limit)
					// Allow a short final block rather than leaving a tiny topic
					// unfinished, but never fragment a longer topic below min.
					if n < p.MinBlockMinutes && n != left {
						continue
					}
					index, minutes = i, n
					break
				}
				if index < 0 {
					break
				}
				t := topics[index]
				end := cursor.Add(time.Duration(minutes) * time.Minute)
				out.Sessions = append(out.Sessions, Session{
					ID: sessionID(t.ID, cursor), TopicID: t.ID, Start: cursor, End: end,
					Late: t.TargetDate != "" && dayKey > t.TargetDate,
				})
				remaining[t.ID] -= minutes
				budget -= minutes
				cursor = end
			}
		}
	}

	for _, topic := range topics {
		if left := remaining[topic.ID]; left > 0 {
			reason := "not_enough_time"
			if !prerequisitesDone(topic, remaining) {
				reason = "prerequisite"
			}
			out.Unscheduled = append(out.Unscheduled, Unscheduled{topic.ID, left, reason})
		}
	}
	return out, nil
}

func sessionID(topic string, start time.Time) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s", topic, start.UTC().Format(time.RFC3339Nano))))
	return fmt.Sprintf("%x", digest[:16])
}

func prerequisitesDone(topic Topic, remaining map[string]int) bool {
	for _, id := range topic.Prerequisites {
		if remaining[id] > 0 {
			return false
		}
	}
	return true
}

func wallTime(day time.Time, minute int) (time.Time, bool) {
	if minute == 1440 {
		day = day.AddDate(0, 0, 1)
		minute = 0
	}
	t := time.Date(day.Year(), day.Month(), day.Day(), minute/60, minute%60, 0, 0, day.Location())
	return t, t.Hour() == minute/60 && t.Minute() == minute%60 && t.Day() == day.Day()
}

func mergeIntervals(values []interval) []interval {
	sort.Slice(values, func(i, j int) bool { return values[i].start.Before(values[j].start) })
	var result []interval
	for _, v := range values {
		if len(result) == 0 || v.start.After(result[len(result)-1].end) {
			result = append(result, v)
		} else if v.end.After(result[len(result)-1].end) {
			result[len(result)-1].end = v.end
		}
	}
	return result
}

// Both inputs are sorted, merged, half-open intervals.
func subtractIntervals(windows, busy []interval) []interval {
	var result []interval
	for _, w := range windows {
		cursor := w.start
		for _, b := range busy {
			if !b.end.After(cursor) {
				continue
			}
			if !b.start.Before(w.end) {
				break
			}
			if b.start.After(cursor) {
				result = append(result, interval{cursor, b.start})
			}
			if b.end.After(cursor) {
				cursor = b.end
			}
			if !cursor.Before(w.end) {
				break
			}
		}
		if cursor.Before(w.end) {
			result = append(result, interval{cursor, w.end})
		}
	}
	return result
}
