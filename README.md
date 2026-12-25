# Flight Training Planner

A small project for fitting private pilot ground study around a full-time job, trips, and other commitments. The idea is to turn a list of remaining study topics and available calendar time into a schedule, without having to rearrange everything manually when plans change.

This is a work in progress.

## Local development

Requires Go 1.25 or newer.

```sh
go run ./cmd/server
go test ./...
```

The API listens on `127.0.0.1:8080` by default. Set `PLANNER_ADDR` to change the address. The health check is `GET /health`.

## Next steps

- Study topics and completion tracking
- Schedule generation based on weekly availability and calendar conflicts
- Replanning after missed or canceled sessions
- A simple dashboard and read-only calendar integration

The planner is for personal study organization, not flight scheduling, flight instruction, or operational decisions. Use your instructor's syllabus and requirements.

### Google Calendar availability

`POST /api/calendar/google` takes JSON with `accessToken` (a temporary
Google OAuth access token with read-only free/busy access) and `calendarIds`
(an array, e.g. `["primary"]`). It reads availability for the configured
planning horizon and returns the revised plan. It never writes to Google or
stores the access token. Imported Google busy blocks are replaced only after an
entire successful refresh; manually entered busy blocks and study progress are
preserved. The local API has no authentication; do not expose it publicly.
OAuth consent and obtaining a token are not yet handled by the dashboard.

For an offline calendar import, send `POST /api/calendar/ics` with JSON
`{"ics":"<contents of an .ics file>"}`. A successful import replaces the
previous file snapshot, preserving Google and manual blocks. The importer
handles ordinary all-day events, recurring daily/weekly/monthly/yearly events,
EXDATE/RDATE, individual amendments and cancellations. It uses IANA timezones
(or the planner timezone for floating times), and rejects unsupported recurrence
ranges, custom timezone identifiers and invalid files without clearing existing
availability. Only busy timestamps are saved, not event titles or attendees.
