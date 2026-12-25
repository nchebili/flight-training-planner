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
