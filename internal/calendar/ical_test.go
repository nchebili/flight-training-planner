package calendar

import (
	"context"
	"strings"
	"testing"
	"time"
)

func icsFile(events string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\n" + strings.ReplaceAll(strings.TrimSpace(events), "\n", "\r\n") + "\r\nEND:VCALENDAR\r\n"
}
func dateUTC(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC)
}

func TestICSRecurrenceAndExceptions(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	data := icsFile(`
BEGIN:VEVENT
UID:meeting
DTSTART;TZID=America/New_York:20270307T090000
DTEND;TZID=America/New_York:20270307T100000
RRULE:FREQ=WEEKLY;COUNT=4
EXDATE;TZID=America/New_York:20270314T090000,20270328T090000
RDATE;TZID=America/New_York:20270310T090000
SUMMARY:Private appointment
END:VEVENT
BEGIN:VEVENT
UID:meeting
RECURRENCE-ID;TZID=America/New_York:20270321T090000
DTSTART;TZID=America/New_York:20270321T110000
DTEND;TZID=America/New_York:20270321T120000
END:VEVENT
BEGIN:VEVENT
UID:transparent
DTSTART:20270308T150000Z
DTEND:20270308T160000Z
TRANSP:TRANSPARENT
END:VEVENT
`)
	busy, err := ImportICS(context.Background(), data, loc, dateUTC(2027, 3, 1, 0, 0), dateUTC(2027, 4, 1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Time{dateUTC(2027, 3, 7, 14, 0), dateUTC(2027, 3, 10, 14, 0), dateUTC(2027, 3, 21, 15, 0)}
	if len(busy) != len(want) {
		t.Fatalf("busy = %+v", busy)
	}
	for i, b := range busy {
		if !b.Start.Equal(want[i]) || b.End.Sub(b.Start) != time.Hour || b.Source != ICSSource {
			t.Errorf("busy %d = %+v", i, b)
		}
	}
}
func TestICSAllDayAcrossDST(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	data := icsFile(`
BEGIN:VEVENT
UID:all-day
DTSTART;VALUE=DATE:20270314
RRULE:FREQ=DAILY;COUNT=2
END:VEVENT
`)
	busy, err := ImportICS(context.Background(), data, loc, dateUTC(2027, 3, 13, 0, 0), dateUTC(2027, 3, 17, 0, 0))
	if err != nil || len(busy) != 2 {
		t.Fatalf("busy=%+v err=%v", busy, err)
	}
	if busy[0].End.Sub(busy[0].Start) != 23*time.Hour || busy[1].End.Sub(busy[1].Start) != 24*time.Hour || !busy[0].End.Equal(busy[1].Start) {
		t.Fatalf("wrong local date boundaries %+v", busy)
	}
}
func TestICSUnsupportedAndCancelled(t *testing.T) {
	invalid := icsFile(`
BEGIN:VEVENT
UID:fast
DTSTART:20270101T000000Z
DURATION:PT1M
RRULE:FREQ=SECONDLY
END:VEVENT
`)
	from, to := dateUTC(2027, 1, 1, 0, 0), dateUTC(2027, 1, 3, 0, 0)
	if _, err := ImportICS(context.Background(), invalid, time.UTC, from, to); err == nil {
		t.Fatal("unsupported recurrence did not fail")
	}
	cancelled := icsFile(`
BEGIN:VEVENT
UID:a
DTSTART:20270101T090000Z
DURATION:PT1H
RRULE:FREQ=DAILY;COUNT=2
END:VEVENT
BEGIN:VEVENT
UID:a
RECURRENCE-ID:20270102T090000Z
STATUS:CANCELLED
END:VEVENT
`)
	busy, err := ImportICS(context.Background(), cancelled, time.UTC, from, to)
	if err != nil || len(busy) != 1 {
		t.Fatalf("canceled event not excluded: %+v %v", busy, err)
	}
}
