// Package replan wires the deterministic planner to Temporal. No OAuth token
// crosses a Temporal boundary: activities read the local availability snapshot
// that the calendar adapters already imported.
package replan

import (
	"context"
	"fmt"
	"time"

	"github.com/nchebili/flight-training-planner/internal/planner"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const (
	TaskQueue     = "flight-study"
	WorkflowID    = "flight-study-replan"
	ChangedSignal = "state-changed"
	StopSignal    = "stop"
	SnapshotQuery = "latest-plan"
	BuildActivity = "build-study-plan"
)

type Snapshot struct {
	Plan      planner.Plan `json:"plan"`
	Ready     bool         `json:"ready"`
	LastError string       `json:"lastError,omitempty"`
}

type Input struct {
	RefreshEvery time.Duration
	Previous     Snapshot
}

// Activities only load state. The HTTP server remains the single writer.
// Atomic state-file replacement makes concurrent reads safe across processes.
type Activities struct{ Store *planner.FileStore }

func (a Activities) Build(ctx context.Context, now time.Time) (planner.Plan, error) {
	if err := ctx.Err(); err != nil {
		return planner.Plan{}, err
	}
	if a.Store == nil {
		return planner.Plan{}, fmt.Errorf("state store unavailable")
	}
	state, err := a.Store.Load()
	if err != nil {
		return planner.Plan{}, fmt.Errorf("could not read planner snapshot")
	}
	return planner.Schedule(state, now)
}

// Workflow recomputes after state-change signals and on a durable timer, so
// a skipped block moves into the remaining schedule even if a process restarts.
// Repeated signals are coalesced. A failed refresh retains the last valid plan.
func Workflow(ctx workflow.Context, in Input) error {
	if in.RefreshEvery <= 0 {
		in.RefreshEvery = 30 * time.Minute
	}
	current := in.Previous
	if err := workflow.SetQueryHandler(ctx, SnapshotQuery, func() (Snapshot, error) { return current, nil }); err != nil {
		return err
	}
	changes := workflow.GetSignalChannel(ctx, ChangedSignal)
	stop := workflow.GetSignalChannel(ctx, StopSignal)
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 15 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: 5 * time.Second, MaximumAttempts: 3},
	})
	for cycles := 0; ; cycles++ {
		var ignored bool
		if stop.ReceiveAsync(&ignored) {
			return nil
		}
		for changes.ReceiveAsync(&ignored) {
		}
		// Keep histories bounded; a new execution reads the latest file.
		// We only continue at the main loop boundary, after draining signals.
		if cycles >= 100 || workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			return workflow.NewContinueAsNewError(ctx, Workflow, Input{RefreshEvery: in.RefreshEvery, Previous: current})
		}
		var plan planner.Plan
		err := workflow.ExecuteActivity(actCtx, BuildActivity, workflow.Now(ctx)).Get(actCtx, &plan)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			current.LastError = "Unable to refresh plan; retaining the last successful snapshot."
		} else {
			current = Snapshot{Plan: plan, Ready: true}
		}
		var stopped bool
		timerCtx, cancel := workflow.WithCancel(ctx)
		selector := workflow.NewSelector(ctx)
		selector.AddFuture(workflow.NewTimer(timerCtx, in.RefreshEvery), func(workflow.Future) {})
		selector.AddReceive(changes, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &ignored) })
		selector.AddReceive(stop, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &ignored); stopped = true })
		selector.Select(ctx)
		cancel()
		if stopped {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}
