package main

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

// State garde la trace des articles déjà publiés (évite les doublons).
type State struct {
	path      string
	Published map[string]Entry `json:"published"`
}

type Entry struct {
	RemoteID    string    `json:"remote_id,omitempty"`
	PublishedAt time.Time `json:"published_at"`
}

func LoadState(path string) (*State, error) {
	s := &State{path: path, Published: map[string]Entry{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, err
	}
	if s.Published == nil {
		s.Published = map[string]Entry{}
	}
	return s, nil
}

func (s *State) Has(id string) bool { _, ok := s.Published[id]; return ok }

func (s *State) Add(id, remoteID string) error {
	s.Published[id] = Entry{RemoteID: remoteID, PublishedAt: time.Now().UTC()}
	return s.save()
}

// écriture atomique : fichier temporaire puis rename
func (s *State) save() error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
