package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/nchebili/flight-training-planner/internal/httpapi"
	"github.com/nchebili/flight-training-planner/internal/planner"
)

func main() {
	addr := os.Getenv("PLANNER_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	path := os.Getenv("PLANNER_STATE")
	if path == "" {
		path = "data/planner.json"
	}
	store, err := planner.OpenFileStore(path)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.New(store, time.Now),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}
