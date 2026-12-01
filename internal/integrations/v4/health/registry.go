// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Package health implements an in-memory registry holding the latest health
// record for every tracked on-host integration instance.
package health

import (
	"maps"
	"sync"
)

// HealthEntry is the health state of one integration instance at the last
// time it was evaluated.
//
//nolint:revive
type HealthEntry struct {
	Healthy            bool   `json:"healthy"`               // whether the last recorded outcome was a success
	Status             string `json:"status"`                // short human-readable status
	LastError          string `json:"last_error"`            // last error observed, empty if none
	StartTimeUnixNano  int64  `json:"start_time_unix_nano"`  // when tracking began
	StatusTimeUnixNano int64  `json:"status_time_unix_nano"` // when this status was last updated
}

type healthRegistry interface {
	Get(path, index string) (HealthEntry, bool)
	ListByPath(path string) (map[string]HealthEntry, bool)
	ListAll() map[string]map[string]HealthEntry
	Record(path, index string, entry HealthEntry)
	Delete(path, index string)
	DeletePath(path string)
}

// InMemoryHealthRegistry is backed by a process-local map. It holds no
// state beyond the current process, and is cleared when the agent
// restarts.
type InMemoryHealthRegistry struct {
	mu   sync.RWMutex
	data map[string]map[string]HealthEntry
}

var _ healthRegistry = (*InMemoryHealthRegistry)(nil)

// NewInMemoryHealthRegistry returns an empty InMemoryHealthRegistry.
func NewInMemoryHealthRegistry() *InMemoryHealthRegistry {
	return &InMemoryHealthRegistry{
		mu:   sync.RWMutex{},
		data: make(map[string]map[string]HealthEntry),
	}
}

func (r *InMemoryHealthRegistry) Record(path, index string, entry HealthEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.data == nil {
		r.data = make(map[string]map[string]HealthEntry)
	}

	if r.data[path] == nil {
		r.data[path] = make(map[string]HealthEntry)
	}

	r.data[path][index] = entry
}

func (r *InMemoryHealthRegistry) Get(path, index string) (HealthEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	instances, found := r.data[path]
	if !found {
		var empty HealthEntry

		return empty, false
	}

	entry, found := instances[index]

	return entry, found
}

// ListByPath returns a copy, safe for the caller to mutate without
// affecting the registry.
func (r *InMemoryHealthRegistry) ListByPath(path string) (map[string]HealthEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	instances, found := r.data[path]
	if !found {
		return nil, false
	}

	out := make(map[string]HealthEntry, len(instances))
	maps.Copy(out, instances)

	return out, true
}

// ListAll returns a copy, safe for the caller to mutate without affecting
// the registry.
func (r *InMemoryHealthRegistry) ListAll() map[string]map[string]HealthEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make(map[string]map[string]HealthEntry, len(r.data))

	for path, instances := range r.data {
		copied := make(map[string]HealthEntry, len(instances))
		maps.Copy(copied, instances)

		out[path] = copied
	}

	return out
}

// Delete also removes path itself once its last instance is gone, so an
// empty path doesn't linger in ListAll.
func (r *InMemoryHealthRegistry) Delete(path, index string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	instances, found := r.data[path]
	if !found {
		return
	}

	delete(instances, index)

	if len(instances) == 0 {
		delete(r.data, path)
	}
}

// DeletePath is used both when path's config file is deleted outright, and
// to clear path's instances ahead of re-indexing on a config reload.
func (r *InMemoryHealthRegistry) DeletePath(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.data, path)
}
