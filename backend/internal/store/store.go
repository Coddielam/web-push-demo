// Package store persists Web Push subscriptions.
//
// FileStore writes one JSON file on the local disk. Cloud Run storage is
// private to the instance that wrote it, so this experiment is meant to run
// as a single instance. A shared database can replace FileStore later; the
// HTTP API only depends on Upsert, Delete, and List.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Keys are the browser's PushSubscription keys.
type Keys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// Subscription is one browser push endpoint.
type Subscription struct {
	Endpoint  string    `json:"endpoint"`
	Keys      Keys      `json:"keys"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

type fileData struct {
	Subscriptions []Subscription `json:"subscriptions"`
}

// FileStore is a mutex-guarded JSON file of subscriptions.
type FileStore struct {
	path  string
	mu    sync.Mutex
	items map[string]Subscription
}

// Open reads an existing file, or starts empty when the file is absent.
func Open(path string) (*FileStore, error) {
	store := &FileStore{path: path, items: map[string]Subscription{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return store, nil
	}
	var data fileData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	for _, sub := range data.Subscriptions {
		if sub.Endpoint == "" {
			continue
		}
		store.items[sub.Endpoint] = sub
	}
	return store, nil
}

// Upsert inserts or replaces a subscription by endpoint.
func (s *FileStore) Upsert(_ context.Context, sub Subscription) error {
	if sub.Endpoint == "" {
		return errors.New("missing endpoint")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if current, ok := s.items[sub.Endpoint]; ok && !current.CreatedAt.IsZero() {
		sub.CreatedAt = current.CreatedAt
	} else {
		sub.CreatedAt = now
	}
	sub.UpdatedAt = now
	s.items[sub.Endpoint] = sub
	return s.saveLocked()
}

// Delete removes a subscription. A missing endpoint is not an error.
func (s *FileStore) Delete(_ context.Context, endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[endpoint]; !ok {
		return nil
	}
	delete(s.items, endpoint)
	return s.saveLocked()
}

// List returns a copy of every subscription, ordered by endpoint.
func (s *FileStore) List(context.Context) ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Subscription, 0, len(s.items))
	for _, sub := range s.items {
		out = append(out, sub)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Endpoint < out[j].Endpoint
	})
	return out, nil
}

func (s *FileStore) saveLocked() error {
	data := fileData{Subscriptions: make([]Subscription, 0, len(s.items))}
	for _, sub := range s.items {
		data.Subscriptions = append(data.Subscriptions, sub)
	}
	sort.Slice(data.Subscriptions, func(i, j int) bool {
		return data.Subscriptions[i].Endpoint < data.Subscriptions[j].Endpoint
	})
	body, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "subscriptions-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
