#!/usr/bin/env python3
"""Make a fictional calendar for trying the local planner. No accounts needed."""

import argparse
import datetime as dt
import sys


def calendar(start: dt.date, canceled: bool) -> str:
    # Floating times deliberately use the study timezone chosen in the planner.
    # The late meeting and trip cover default study windows.
    events = []
    stamp = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")

    def event(uid, day, begin, end, title):
        date = day.strftime("%Y%m%d")
        events.extend([
            "BEGIN:VEVENT",
            f"UID:{uid}@planner.example",
            f"DTSTAMP:{stamp}",
            f"DTSTART:{date}T{begin}",
            f"DTEND:{date}T{end}",
            f"SUMMARY:{title}",
            "END:VEVENT",
        ])

    for i in range(7):
        day = start + dt.timedelta(days=i)
        if day.weekday() < 5:
            event(f"work-{i}", day, "090000", "170000", "Work")
    # Use the actual weekday's default study window for two fictional conflicts.
    first_time = ("180000", "200000") if start.weekday() < 5 else ("100000", "120000")
    event("late-meeting", start, *first_time, "Evening commitment")
    travel = start + dt.timedelta(days=1)
    second_time = ("180000", "200000") if travel.weekday() < 5 else ("100000", "120000")
    if not canceled:
        event("travel", travel, *second_time, "Travel")
    return "\r\n".join(["BEGIN:VCALENDAR", "VERSION:2.0",
                        "PRODID:-//Flight Training Planner//Fictional Demo//EN",
                        *events, "END:VCALENDAR", ""])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--start", type=dt.date.fromisoformat,
                        default=dt.date.today() + dt.timedelta(days=1))
    parser.add_argument("--canceled", action="store_true",
                        help="remove the fictional trip from the calendar snapshot")
    args = parser.parse_args()
    sys.stdout.buffer.write(calendar(args.start, args.canceled).encode("utf-8"))
