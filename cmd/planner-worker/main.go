package main

import (
	"log"
	"os"

	"github.com/nchebili/flight-training-planner/internal/planner"
	"github.com/nchebili/flight-training-planner/internal/replan"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

func main() {
	path := os.Getenv("PLANNER_STATE")
	if path == "" {
		path = "data/planner.json"
	}
	store, err := planner.OpenFileStore(path)
	if err != nil {
		log.Fatal(err)
	}
	addr := os.Getenv("TEMPORAL_ADDRESS")
	if addr == "" {
		addr = "127.0.0.1:7233"
	}
	c, err := client.Dial(client.Options{HostPort: addr})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	w := worker.New(c, replan.TaskQueue, worker.Options{})
	w.RegisterWorkflow(replan.Workflow)
	w.RegisterActivityWithOptions(replan.Activities{Store: store}.Build, activity.RegisterOptions{Name: replan.BuildActivity})
	log.Printf("Planner worker listening on %s", replan.TaskQueue)
	if err := w.Run(worker.InterruptCh()); err != nil {
		log.Fatal(err)
	}
}
