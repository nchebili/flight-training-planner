package calendar

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	ical "github.com/emersion/go-ical"
	"github.com/nchebili/flight-training-planner/internal/planner"
	"github.com/teambition/rrule-go"
)

const ICSSource = "ics-import"
const maxICSBytes = 4 << 20
const maxOccurrences = 100000

type series struct {
	master    *ical.Event
	overrides []ical.Event
}

// ImportICS returns only busy times within the requested range. It deliberately
// discards names, descriptions, attendees and calendar IDs. Unsupported
// recurrence/timezone features fail the entire import rather than create
// misleading availability.
func ImportICS(ctx context.Context, data string, loc *time.Location, from, to time.Time) ([]planner.BusyInterval, error) {
	if len(data) == 0 || len(data) > maxICSBytes || loc == nil || !to.After(from) || to.Sub(from) > 100*24*time.Hour {
		return nil, fmt.Errorf("invalid calendar import")
	}
	dec := ical.NewDecoder(strings.NewReader(data))
	cal, err := dec.Decode()
	if err != nil {
		return nil, fmt.Errorf("invalid iCalendar file")
	}
	if _, err := dec.Decode(); err != io.EOF {
		return nil, fmt.Errorf("expected one VCALENDAR")
	}
	for _, component := range cal.Children {
		if component.Name == "VFREEBUSY" {
			return nil, fmt.Errorf("VFREEBUSY files are unsupported; export VEVENT calendar data instead")
		}
	}
	groups := map[string]*series{}
	for _, e := range cal.Events() {
		uid, err := e.Props.Text(ical.PropUID)
		if err != nil || uid == "" {
			return nil, fmt.Errorf("calendar event missing UID")
		}
		if groups[uid] == nil {
			groups[uid] = &series{}
		}
		g := groups[uid]
		if e.Props.Get(ical.PropRecurrenceID) != nil {
			g.overrides = append(g.overrides, e)
		} else {
			if g.master != nil {
				return nil, fmt.Errorf("duplicate calendar event UID")
			}
			copy := e
			g.master = &copy
		}
	}
	busy := []planner.BusyInterval{}
	appendBusy := func(start, end time.Time) {
		if !end.After(from) || !start.Before(to) {
			return
		}
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			busy = append(busy, planner.BusyInterval{Start: start.UTC(), End: end.UTC(), Source: ICSSource})
		}
	}
	count := 0
	for _, g := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if g.master == nil {
			return nil, fmt.Errorf("recurrence exception is missing its original event")
		}
		m := *g.master
		excluded := map[time.Time]bool{}
		for _, o := range g.overrides {
			prop := o.Props.Get(ical.PropRecurrenceID)
			if prop.Params.Get(ical.ParamRange) != "" {
				return nil, fmt.Errorf("recurrence range overrides are unsupported")
			}
			t, err := prop.DateTime(loc)
			if err != nil {
				return nil, fmt.Errorf("invalid recurrence exception time")
			}
			key := t.UTC()
			if excluded[key] {
				return nil, fmt.Errorf("duplicate recurrence exception")
			}
			excluded[key] = true
			isBusy, err := eventBusy(o)
			if err != nil {
				return nil, err
			}
			if isBusy {
				start, end, _, err := eventTimes(o, loc)
				if err != nil {
					return nil, err
				}
				appendBusy(start, end)
			}
		}
		isBusy, err := eventBusy(m)
		if err != nil {
			return nil, err
		}
		if !isBusy {
			continue
		}
		start, end, days, err := eventTimes(m, loc)
		if err != nil {
			return nil, err
		}
		// The start and explicit recurrence dates belong to the set even
		// without an RRULE. Exceptions remove occurrences by instant.
		set := rrule.Set{}
		set.RDate(start)
		for _, property := range []string{ical.PropExceptionDates, ical.PropRecurrenceDates} {
			for _, prop := range m.Props[property] {
				for _, value := range strings.Split(prop.Value, ",") {
					p := prop
					p.Value = value
					at, err := p.DateTime(loc)
					if err != nil {
						return nil, fmt.Errorf("invalid or unsupported recurrence date")
					}
					if property == ical.PropExceptionDates {
						set.ExDate(at)
					} else {
						set.RDate(at)
					}
				}
			}
		}
		if len(m.Props[ical.PropRecurrenceRule]) > 1 || m.Props.Get("EXRULE") != nil {
			return nil, fmt.Errorf("multiple or legacy recurrence rules are unsupported")
		}
		if prop := m.Props.Get(ical.PropRecurrenceRule); prop != nil {
			opt, err := rrule.StrToROptionInLocation(prop.Value, start.Location())
			if err != nil || opt.Freq > rrule.DAILY {
				return nil, fmt.Errorf("invalid or unsupported recurrence frequency")
			}
			opt.Dtstart = start
			rule, err := rrule.NewRRule(*opt)
			if err != nil {
				return nil, fmt.Errorf("invalid recurrence rule")
			}
			set.RRule(rule)
		}
		next := set.Iterator()
		for at, ok := next(); ok && at.Before(to); at, ok = next() {
			count++
			if count > maxOccurrences {
				return nil, fmt.Errorf("calendar recurrence expansion limit exceeded")
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if excluded[at.UTC()] {
				continue
			}
			finish := at.Add(end.Sub(start))
			if days > 0 {
				finish = at.AddDate(0, 0, days)
			}
			appendBusy(at, finish)
		}
	}
	sort.Slice(busy, func(i, j int) bool {
		if busy[i].Start.Equal(busy[j].Start) {
			return busy[i].End.Before(busy[j].End)
		}
		return busy[i].Start.Before(busy[j].Start)
	})
	return busy, nil
}

func eventBusy(e ical.Event) (bool, error) {
	status, err := e.Status()
	if err != nil {
		return false, fmt.Errorf("invalid calendar event status")
	}
	if status == ical.EventCancelled {
		return false, nil
	}
	transp, err := e.Props.Text(ical.PropTransparency)
	if err != nil {
		return false, fmt.Errorf("invalid event transparency")
	}
	switch strings.ToUpper(transp) {
	case "", "OPAQUE":
		return true, nil
	case "TRANSPARENT":
		return false, nil
	default:
		return false, fmt.Errorf("unknown event transparency")
	}
}

func eventTimes(e ical.Event, loc *time.Location) (time.Time, time.Time, int, error) {
	start, err := e.DateTimeStart(loc)
	if err != nil || start.IsZero() {
		return time.Time{}, time.Time{}, 0, fmt.Errorf("event missing valid start")
	}
	end, err := e.DateTimeEnd(loc)
	if err != nil || end.Before(start) {
		return time.Time{}, time.Time{}, 0, fmt.Errorf("invalid event end")
	}
	days := 0
	if prop := e.Props.Get(ical.PropDateTimeStart); prop != nil && (prop.ValueType() == ical.ValueDate || len(prop.Value) == 8) {
		if e.Props.Get(ical.PropDateTimeEnd) == nil && e.Props.Get(ical.PropDuration) == nil {
			end = start.AddDate(0, 0, 1)
		}
		// Calendar date arithmetic avoids shortening an all-day recurrence
		// when daylight saving changes make the local day 23 or 25 hours.
		endLocal := end.In(start.Location())
		a := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
		b := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, time.UTC)
		days = int(b.Sub(a) / (24 * time.Hour))
		if dp := e.Props.Get(ical.PropDuration); dp != nil {
			dur, err := dp.Duration()
			if err != nil || dur%(24*time.Hour) != 0 || dur <= 0 {
				return time.Time{}, time.Time{}, 0, fmt.Errorf("unsupported all-day duration")
			}
			days = int(dur / (24 * time.Hour))
			end = start.AddDate(0, 0, days)
		}
		if days <= 0 {
			return time.Time{}, time.Time{}, 0, fmt.Errorf("invalid all-day event duration")
		}
	}
	return start, end, days, nil
}
