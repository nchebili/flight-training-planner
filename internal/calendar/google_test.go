package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGoogleFreeBusy(t *testing.T) {
	from := time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)
	to := from.Add(48 * time.Hour)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("unexpected request")
		}
		var req freeBusyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if len(req.Items) != 2 || !req.TimeMin.Equal(from) || !req.TimeMax.Equal(to) {
			t.Fatalf("bad query: %+v", req)
		}
		fmt.Fprintf(w, `{"timeMin":"%s","timeMax":"%s","calendars":{"one":{"busy":[{"start":"%s","end":"%s"}]},"two":{"busy":[]}}}`,
			from.Format(time.RFC3339), to.Format(time.RFC3339), from.Add(-time.Hour).Format(time.RFC3339), from.Add(time.Hour).Format(time.RFC3339))
	}))
	defer server.Close()
	g := &Google{client: server.Client(), endpoint: server.URL}
	got, err := g.Busy(context.Background(), Query{"test-token", []string{"one", "two", "one"}, from, to})
	if err != nil || len(got) != 1 || !got[0].Start.Equal(from) || got[0].Source != GoogleSource {
		t.Fatalf("busy intervals: %+v, %v", got, err)
	}
}

func TestGoogleRejectsPartialResponse(t *testing.T) {
	from := time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"timeMin":"%s","timeMax":"%s","calendars":{"one":{"busy":[]},"two":{"errors":[{"reason":"notFound"}]}}}`, from.Format(time.RFC3339), to.Format(time.RFC3339))
	}))
	defer server.Close()
	g := &Google{client: server.Client(), endpoint: server.URL}
	if _, err := g.Busy(context.Background(), Query{"token", []string{"one", "two"}, from, to}); err == nil {
		t.Fatal("partial free/busy was treated as complete")
	}
}
