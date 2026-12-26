# Flight Training Planner

A small project for fitting private pilot ground study around a full-time job, trips, and other commitments. The idea is to turn a list of remaining study topics and available calendar time into a schedule, without having to rearrange everything manually when plans change.

A local-first application; no hosting or account is required.

## Local development

Requires Go 1.26 or newer.

```sh
go run ./cmd/server
go test ./...
```

The API listens on `127.0.0.1:8080` by default. Set `PLANNER_ADDR` to another loopback address and port. Non-loopback listeners and cross-origin requests are rejected; the app has no public account authentication. The health check is `GET /health`.

## What is included

- Go API and an embedded static dashboard
- Calendar-aware scheduling, study progress, and deferred session recovery
- Local calendar imports and optional durable Temporal replanning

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

### Durable replanning (optional Temporal mode)

The normal API runs without Temporal. To try background replanning locally,
install the [Temporal CLI](https://docs.temporal.io/cli) and run these in separate
terminals from the project root:

```sh
temporal server start-dev
go run ./cmd/planner-worker
PLANNER_TEMPORAL=1 go run ./cmd/server
```

Use the same `PLANNER_STATE` file for the worker and HTTP server. The API is
the only writer. Whenever a state change, calendar import, or deferral is
saved, the API signals a long-running workflow to recompute the plan. A durable
30-minute timer also refreshes from the latest local snapshot; activity retries
retain the last good plan on error. Workflow history is bounded with
Continue-As-New. Query the latest background plan using:

```sh
temporal workflow query --workflow-id flight-study-replan --type latest-plan
```

The workflow does not store or refresh OAuth credentials; Google and file
imports remain explicit local operations. Only the derived study plan is
recorded in Temporal history. Keep this dev server local, since even derived
plans can reveal personal study schedules. The SDK's time-skipping tests check
signal-triggered replanning, timers and failure recovery.

To exercise a real local Temporal server and worker in an integration test:

```sh
PLANNER_TEMPORAL_INTEGRATION=1 go test ./internal/replan -run TestLocalTemporalIntegration -v
```

The opt-in test uses the SDK's local dev server (which downloads a compatible
Temporal CLI if necessary), saves fictional study data, sends a workflow signal,
waits for the revised plan, and stops the worker and server. Set
`TEMPORAL_CLI` to use an existing CLI executable.

## Browser dashboard

Start the server with `go run ./cmd/server`, then open
`http://127.0.0.1:8080/` in your browser. No frontend build is needed.
Add your own study topics (or try the fictional sample syllabus), choose
weekly study windows and a timezone, and import a calendar file or manually
block off busy hours. Log actual study minutes or move a planned block;
the schedule recalculates after each change. If plans change again, use
**Moved study blocks → Restore time** to release a previously deferred slot.
Calendar and study data are
stored locally, not sent to a hosted service.

The calendar importer replaces the previous snapshot of that source.
Re-import if your schedule changes or you change the planning horizon.
Manual date/time fields use your browser's timezone; study windows use the
explicit planner timezone. A stale dashboard edit is rejected rather than
overwriting newer progress. The dashboard loads the state and calculated plan
from one snapshot. If a topic changes in another tab while its editor is open,
cancel the old edit and reopen the updated topic before saving.

### Dashboard integration tests

With Node 24.15+ and Go installed, run:

```sh
npm ci --ignore-scripts
npm test
```

The test runs the shipped JavaScript in a DOM emulator against an isolated,
real Go server. It exercises topic creation, availability changes, moving
and restoring a planned session, logging study time, importing a fictional calendar, and
reloading persisted progress, and rejecting a stale edit across two tabs.
This checks client behavior, not screenshots
or browser layout. The production dashboard still has no npm runtime or
frontend build dependency.

## Try a fictional week

You don't need access to a real calendar to try the scheduling flow. The
example generator creates a week's work appointments and two commitments
that conflict with the default study hours. It can also generate a revised
snapshot with the trip canceled.

In a terminal, start a separate planner with an empty temporary state:

```sh
demo_dir=$(mktemp -d)
PLANNER_STATE="$demo_dir/planner.json" go run ./cmd/server
```

In a second terminal, generate the two calendar snapshots (Python 3):

```sh
python3 examples/sample_calendar.py > /tmp/planner-week.ics
python3 examples/sample_calendar.py --canceled > /tmp/planner-week-revised.ics
```

1. Open [the local dashboard](http://127.0.0.1:8080), click **Try sample topics**,
   and set your study timezone under Availability.
2. Import `planner-week.ics`. The next two days' normal study windows are
   blocked, so the remaining study time moves to later openings. The example
   contains floating local times, interpreted in your chosen study timezone.
3. Log 30 minutes of actual study and import `planner-week-revised.ics`.
   The canceled trip frees its time slot, and your logged progress stays.
4. Move an upcoming study block, then restore the time under
   **Moved study blocks**. It becomes available for planning again.
5. Refresh the page. Your progress and commitments are still there.

This is a personal study planner, not a calendar or flight booking tool.
The example uses fictional events, without connecting any account.
