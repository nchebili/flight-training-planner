package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/nchebili/flight-training-planner/internal/calendar"
	"github.com/nchebili/flight-training-planner/internal/httpapi"
	"github.com/nchebili/flight-training-planner/internal/planner"
	"github.com/nchebili/flight-training-planner/internal/replan"
	"go.temporal.io/sdk/client"
)

func main() {
	addr := os.Getenv("PLANNER_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	if !httpapi.LoopbackAddress(addr) {
		log.Fatal("PLANNER_ADDR must specify a loopback host and port")
	}
	path := os.Getenv("PLANNER_STATE")
	if path == "" {
		path = "data/planner.json"
	}
	store, err := planner.OpenFileStore(path)
	if err != nil {
		log.Fatal(err)
	}
	handler := httpapi.New(store, time.Now)
	if os.Getenv("PLANNER_TEMPORAL") == "1" {
		address := os.Getenv("TEMPORAL_ADDRESS")
		if address == "" {
			address = "127.0.0.1:7233"
		}
		c, err := client.Dial(client.Options{HostPort: address})
		if err != nil {
			log.Fatal(err)
		}
		defer c.Close()
		notify := func(ctx context.Context) error { return replan.Notify(ctx, c) }
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = notify(ctx)
		cancel()
		if err != nil {
			log.Fatal("start background planner: ", err)
		}
		handler = httpapi.NewConfigured(store, time.Now, calendar.NewGoogle(), notify)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.LocalOnly(handler),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      25 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}
