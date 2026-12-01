package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sync"
	"time"
)

// notifiedRetention must exceed briefLookbackDays so an email cannot age out
// of the store while it is still inside the IMAP search window.
const notifiedRetention = 30 * 24 * time.Hour

// notifiedStore remembers which Gmail messages (keyed by X-GM-MSGID in hex,
// the same value as the Gmail API message ID) were already reported to Telegram.
// A single process writes it, so an atomically replaced JSON file is enough.
type notifiedStore struct {
	mu   sync.Mutex
	path string
	ids  map[string]int64 // msg id -> unix time first notified
}

// openStore loads the store. existed is false when the file is missing or
// unreadable, which tells the caller to seed it.
func openStore(path string) (s *notifiedStore, existed bool, err error) {
	s = &notifiedStore{path: path, ids: make(map[string]int64)}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if err := json.Unmarshal(b, &s.ids); err != nil {
		s.ids = make(map[string]int64)
		return s, false, err
	}
	return s, true, nil
}

func (s *notifiedStore) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.ids[id]
	return ok
}

func (s *notifiedStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ids)
}

// filterNew returns the emails that were never notified.
func (s *notifiedStore) filterNew(ms []emailMeta) []emailMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []emailMeta
	for _, m := range ms {
		if _, ok := s.ids[m.MsgID]; !ok && m.MsgID != "" {
			out = append(out, m)
		}
	}
	return out
}

// mark records ids as notified, prunes old entries and saves the file.
func (s *notifiedStore) mark(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, id := range ids {
		if _, ok := s.ids[id]; !ok && id != "" {
			s.ids[id] = now.Unix()
		}
	}
	cutoff := now.Add(-notifiedRetention).Unix()
	for id, t := range s.ids {
		if t < cutoff {
			delete(s.ids, id)
		}
	}
	b, err := json.Marshal(s.ids)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func msgIDs(ms []emailMeta) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.MsgID)
	}
	return out
}
