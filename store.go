package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	trackedMost = 2000
	trackedKeep = 180 * 24 * time.Hour
)

// tracked is one request made through the bot: who asked on Discord, where,
// and whether they were told it is available.
type tracked struct {
	AskID    int64     `json:"ask_id"`
	Kind     string    `json:"kind"`
	Ref      string    `json:"ref"`
	Name     string    `json:"name"`
	Albums   []string  `json:"albums,omitempty"`
	User     string    `json:"user"`
	Channel  string    `json:"channel"`
	At       time.Time `json:"at"`
	TitleID  int64     `json:"title_id,omitempty"`
	Notified bool      `json:"notified,omitempty"`
}

type store struct {
	path string
	mu   sync.Mutex
	list []tracked
}

func openStore(path string) (*store, error) {
	s := &store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var d struct {
		Requests []tracked `json:"requests"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return s, err
	}
	s.list = d.Requests
	return s, nil
}

func (s *store) save() error {
	s.mu.Lock()
	b, err := json.Marshal(struct {
		Requests []tracked `json:"requests"`
	}{s.list})
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// add records a request; the same person asking again for the same thing
// replaces the older record.
func (s *store) add(t tracked, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.list[:0]
	for _, o := range s.list {
		same := o.User == t.User && o.Kind == t.Kind && o.Ref == t.Ref && equalStrings(o.Albums, t.Albums)
		if !same && now.Sub(o.At) < trackedKeep {
			out = append(out, o)
		}
	}
	s.list = append(out, t)
	if extra := len(s.list) - trackedMost; extra > 0 {
		sort.SliceStable(s.list, func(i, j int) bool { return s.list[i].At.Before(s.list[j].At) })
		s.list = s.list[extra:]
	}
}

// mine are a person's requests, newest first, at most n.
func (s *store) mine(user string, n int) []tracked {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []tracked
	for i := len(s.list) - 1; i >= 0 && len(out) < n; i-- {
		if s.list[i].User == user {
			out = append(out, s.list[i])
		}
	}
	return out
}

// waiting are the requests not yet announced as available.
func (s *store) waiting() []tracked {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []tracked
	for _, t := range s.list {
		if !t.Notified {
			out = append(out, t)
		}
	}
	return out
}

// update changes the record of one request (by person, kind and id).
func (s *store) update(t tracked) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, o := range s.list {
		if o.User == t.User && o.Kind == t.Kind && o.Ref == t.Ref && equalStrings(o.Albums, t.Albums) {
			s.list[i] = t
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
