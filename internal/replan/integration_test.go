package replan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nchebili/flight-training-planner/internal/planner"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

// This test starts the SDK's local development server. It is opt-in so normal
// test runs never download a Temporal CLI binary or start a service.
func TestLocalTemporalIntegration(t *testing.T) {
	if os.Getenv("PLANNER_TEMPORAL_INTEGRATION") != "1" {
		t.Skip("set PLANNER_TEMPORAL_INTEGRATION=1 to run the local dev server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	server, err := testsuite.StartDevServer(ctx, testsuite.DevServerOptions{
		ExistingPath: os.Getenv("TEMPORAL_CLI"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := server.Stop(); err != nil {
			t.Error(err)
		}
	}()
	store, err := planner.OpenFileStore(filepath.Join(t.TempDir(), "planner.json"))
	if err != nil {
		t.Fatal(err)
	}
	w := worker.New(server.Client(), TaskQueue, worker.Options{})
	w.RegisterWorkflow(Workflow)
	w.RegisterActivityWithOptions(Activities{Store: store}.Build, activity.RegisterOptions{Name: BuildActivity})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	if err := Notify(ctx, server.Client()); err != nil {
		t.Fatal(err)
	}
	wait := func(predicate func(Snapshot) bool) Snapshot {
		t.Helper()
		for {
			value, err := server.Client().QueryWorkflow(ctx, WorkflowID, "", SnapshotQuery)
			var snapshot Snapshot
			if err == nil && value.Get(&snapshot) == nil && predicate(snapshot) {
				return snapshot
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for background plan: %v; last snapshot: %+v", ctx.Err(), snapshot)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	initial := wait(func(s Snapshot) bool { return s.Ready })
	_, err = store.Update(func(s *planner.State) error {
		s.Topics = append(s.Topics, planner.Topic{ID: "test", Title: "Demo", Minutes: 30})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := Notify(ctx, server.Client()); err != nil {
		t.Fatal(err)
	}
	wait(func(s Snapshot) bool {
		return s.Ready && s.Plan.GeneratedAt.After(initial.Plan.GeneratedAt) && len(s.Plan.Sessions) > 0
	})
	if err := server.Client().SignalWorkflow(ctx, WorkflowID, "", StopSignal, true); err != nil {
		t.Fatal(err)
	}
	if err := server.Client().GetWorkflow(ctx, WorkflowID, "").Get(ctx, nil); err != nil {
		t.Fatal(err)
	}
}
