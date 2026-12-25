package replan

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
)

// Notify starts the workflow if absent or signals the running workflow. The
// payload carries only a boolean, not the calendar content or credentials.
func Notify(ctx context.Context, c client.Client) error {
	_, err := c.SignalWithStartWorkflow(ctx, WorkflowID, ChangedSignal, true,
		client.StartWorkflowOptions{ID: WorkflowID, TaskQueue: TaskQueue},
		Workflow, Input{RefreshEvery: 30 * time.Minute})
	return err
}
