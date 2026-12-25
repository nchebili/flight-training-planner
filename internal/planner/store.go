package planner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const maxStateBytes = 16 << 20

// FileStore is a single-process store. Reads and updates are serialized,
// and a completed write replaces the file atomically.
type FileStore struct {
	path string
	mu   sync.Mutex
}

func OpenFileStore(path string) (*FileStore, error) {
	if path == "" {
		return nil, fmt.Errorf("state file path is required")
	}
	store := &FileStore{path: path}
	if _, err := store.Load(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *FileStore) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *FileStore) Replace(state State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Do not overwrite a file that has become unreadable or corrupt.
	if _, err := s.load(); err != nil {
		return err
	}
	return s.save(state)
}

func (s *FileStore) Update(edit func(*State) error) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.load()
	if err != nil {
		return State{}, err
	}
	if err := edit(&state); err != nil {
		return State{}, err
	}
	if err := s.save(state); err != nil {
		return State{}, err
	}
	return state, nil
}

func (s *FileStore) load() (State, error) {
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultState(), nil
	}
	if err != nil {
		return State{}, fmt.Errorf("open planner state: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return State{}, err
	}
	if info.Size() > maxStateBytes {
		return State{}, fmt.Errorf("planner state exceeds size limit")
	}
	decoder := json.NewDecoder(io.LimitReader(f, maxStateBytes+1))
	decoder.DisallowUnknownFields()
	var state State
	if err := decoder.Decode(&state); err != nil {
		return State{}, fmt.Errorf("decode planner state: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return State{}, fmt.Errorf("planner state contains unexpected trailing data")
	}
	if err := state.Validate(); err != nil {
		return State{}, fmt.Errorf("invalid saved planner state: %w", err)
	}
	return state, nil
}

func (s *FileStore) save(state State) error {
	if err := state.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxStateBytes {
		return fmt.Errorf("planner state exceeds size limit")
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".planner-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path)
}
