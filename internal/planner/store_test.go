package planner

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFileStorePersistsState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "planner.json")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil || len(state.Topics) != 0 {
		t.Fatalf("default state: %+v, %v", state, err)
	}
	state.Topics = append(state.Topics, Topic{ID: "weather", Title: "Weather", Minutes: 60})
	if err := store.Replace(state); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.Load()
	if err != nil || len(got.Topics) != 1 || got.Topics[0].ID != "weather" {
		t.Fatalf("saved state: %+v, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0077 != 0 {
		t.Fatal("planner data file permissions allow access by other users")
	}
}

func TestFileStoreRejectsInvalidUpdate(t *testing.T) {
	store, err := OpenFileStore(filepath.Join(t.TempDir(), "planner.json"))
	if err != nil {
		t.Fatal(err)
	}
	before := DefaultState()
	if err := store.Replace(before); err != nil {
		t.Fatal(err)
	}
	_, err = store.Update(func(s *State) error {
		s.Topics = []Topic{{ID: "invalid", Minutes: -1}}
		return nil
	})
	if err == nil {
		t.Fatal("invalid state was accepted")
	}
	got, err := store.Load()
	if err != nil || len(got.Topics) != 0 {
		t.Fatalf("previous state was overwritten: %+v, %v", got, err)
	}
}

func TestFileStoreDoesNotOverwriteCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "planner.json")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Replace(DefaultState()); err == nil {
		t.Fatal("corruption was not reported")
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "broken" {
		t.Fatalf("corrupt file was overwritten: %q, %v", raw, err)
	}
}

func TestFileStoreConcurrentUpdates(t *testing.T) {
	store, err := OpenFileStore(filepath.Join(t.TempDir(), "planner.json"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.Update(func(s *State) error {
				s.Topics = append(s.Topics, Topic{ID: fmt.Sprint(i), Title: "Topic", Minutes: 30})
				return nil
			})
			if err != nil {
				t.Errorf("update: %v", err)
			}
		}()
	}
	wg.Wait()
	s, err := store.Load()
	if err != nil || len(s.Topics) != 8 {
		t.Fatalf("lost updates: %v, %v", s.Topics, err)
	}
}
