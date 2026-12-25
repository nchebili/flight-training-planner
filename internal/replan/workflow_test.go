package replan

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nchebili/flight-training-planner/internal/planner"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func TestWorkflowReplansOnSignalAndTimer(t *testing.T) {
	start := time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "planner.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := planner.DefaultState()
	s.Topics = []planner.Topic{{ID: "weather", Title: "Weather", Minutes: 60}}
	if err := store.Replace(s); err != nil {
		t.Fatal(err)
	}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetStartTime(start)
	env.RegisterWorkflow(Workflow)
	var calls atomic.Int32
	env.RegisterActivityWithOptions(func(ctx context.Context, now time.Time) (planner.Plan, error) {
		calls.Add(1)
		return (Activities{Store: store}).Build(ctx, now)
	}, activity.RegisterOptions{Name: BuildActivity})
	// Initially tonight's study window is available. An imported calendar
	// appointment fills it, and a signal forces a replan before tomorrow.
	busy := planner.BusyInterval{Start: start.Add(2 * time.Hour), End: start.Add(4 * time.Hour), Source: "manual"}
	env.RegisterDelayedCallback(func() {
		_, err := store.Update(func(s *planner.State) error { s.Busy = append(s.Busy, busy); return nil })
		if err != nil {
			t.Error(err)
		}
		env.SignalWorkflow(ChangedSignal, true)
	}, time.Minute)
	env.RegisterDelayedCallback(func() {
		value, err := env.QueryWorkflow(SnapshotQuery)
		if err != nil {
			t.Error(err)
			return
		}
		var snapshot Snapshot
		if err := value.Get(&snapshot); err != nil || !snapshot.Ready || len(snapshot.Plan.Sessions) == 0 {
			t.Errorf("missing snapshot: %+v %v", snapshot, err)
			return
		}
		if !snapshot.Plan.Sessions[0].Start.After(busy.End) {
			t.Errorf("calendar conflict remains %+v", snapshot.Plan.Sessions)
		}
	}, 2*time.Minute)
	// The timer should refresh again even without another signal.
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(StopSignal, true) }, 40*time.Minute)
	env.ExecuteWorkflow(Workflow, Input{RefreshEvery: 30 * time.Minute})
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected initial, signal and timer refresh; got %d", calls.Load())
	}
}

func TestWorkflowRetainsLastGoodPlanOnRefreshFailure(t *testing.T) {
	start := time.Date(2027, 1, 4, 16, 0, 0, 0, time.UTC)
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetStartTime(start)
	var calls atomic.Int32
	env.RegisterActivityWithOptions(func(_ context.Context, now time.Time) (planner.Plan, error) {
		if calls.Add(1) > 1 {
			return planner.Plan{}, errors.New("temporary storage failure")
		}
		return planner.Plan{GeneratedAt: now, Timezone: "UTC"}, nil
	}, activity.RegisterOptions{Name: BuildActivity})
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(ChangedSignal, true) }, time.Minute)
	env.RegisterDelayedCallback(func() {
		value, err := env.QueryWorkflow(SnapshotQuery)
		if err != nil {
			t.Error(err)
			return
		}
		var s Snapshot
		if err := value.Get(&s); err != nil || !s.Ready || s.LastError == "" || !s.Plan.GeneratedAt.Equal(start) {
			t.Errorf("last good plan lost: %+v %v", s, err)
		}
		env.SignalWorkflow(StopSignal, true)
	}, 5*time.Minute)
	env.ExecuteWorkflow(Workflow, Input{RefreshEvery: 30 * time.Minute})
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 4 {
		t.Fatalf("expected initial + 3 attempts, got %d", calls.Load())
	}
}
