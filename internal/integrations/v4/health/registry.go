// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Package health implements an in-memory registry holding the latest health
// record for every tracked on-host integration instance.
package health

import (
	"maps"
	"sync"

	"github.com/newrelic/infrastructure-agent/pkg/log"
)

//nolint:gochecknoglobals // component logger, as in the rest of the agent
var hlog = log.WithComponent("integrations.health")

// Entry is the health state of one integration instance at the last
// time it was evaluated.
type Entry struct {
	Healthy            bool   `json:"healthy"`               // whether the last recorded outcome was a success
	Status             string `json:"status"`                // short human-readable status
	LastError          string `json:"last_error"`            // last error observed, empty if none
	StartTimeUnixNano  int64  `json:"start_time_unix_nano"`  // when tracking began
	StatusTimeUnixNano int64  `json:"status_time_unix_nano"` // when this status was last updated
}

// InMemoryRegistry is backed by a process-local map. It holds no
// state beyond the current process, and is cleared when the agent
// restarts.
type InMemoryRegistry struct {
	// mu guards data and generations.
	mu   sync.RWMutex
	data map[string]map[string]Entry
	// generations counts the DeletePath calls of each path; see Generation.
	generations map[string]uint64
}

// NewInMemoryRegistry returns an empty InMemoryRegistry.
func NewInMemoryRegistry() *InMemoryRegistry {
	return &InMemoryRegistry{
		mu:          sync.RWMutex{},
		data:        make(map[string]map[string]Entry),
		generations: make(map[string]uint64),
	}
}

// Record stores entry as the latest health of the instance key identifies. It drops the entry if key is of
// an older generation of its path: that instance was stopped by a delete or a reload of its config file.
func (r *InMemoryRegistry) Record(key Key, entry Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if key.Generation != r.generations[key.Path] {
		hlog.WithField("path", key.Path).WithField("index", key.Index).
			Debug("Dropping the health record of an instance stopped by a config change.")

		return
	}

	if r.data == nil {
		r.data = make(map[string]map[string]Entry)
	}

	if r.data[key.Path] == nil {
		r.data[key.Path] = make(map[string]Entry)
	}

	r.data[key.Path][key.Index] = entry
}

// Generation returns the current generation of path, which DeletePath advances. The keys of the instances
// loaded from path carry it, so instances stopped by a delete or a reload, and the config-protocol children
// they started, can't write their records back: their writes may land after the records are deleted.
func (r *InMemoryRegistry) Generation(path string) uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.generations[path]
}

// Get returns the entry of the instance at index within path, and whether it exists.
func (r *InMemoryRegistry) Get(path, index string) (Entry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	instances, found := r.data[path]
	if !found {
		var empty Entry

		return empty, false
	}

	entry, found := instances[index]

	return entry, found
}

// ListByPath returns a copy, safe for the caller to mutate without
// affecting the registry.
func (r *InMemoryRegistry) ListByPath(path string) (map[string]Entry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	instances, found := r.data[path]
	if !found {
		return nil, false
	}

	out := make(map[string]Entry, len(instances))
	maps.Copy(out, instances)

	return out, true
}

// ListAll returns a copy, safe for the caller to mutate without affecting
// the registry.
func (r *InMemoryRegistry) ListAll() map[string]map[string]Entry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make(map[string]map[string]Entry, len(r.data))

	for path, instances := range r.data {
		copied := make(map[string]Entry, len(instances))
		maps.Copy(copied, instances)

		out[path] = copied
	}

	return out
}

// Delete removes the entry at index within path, and path itself once its
// last instance is gone, so an empty path doesn't linger in ListAll.
func (r *InMemoryRegistry) Delete(path, index string) {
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

// DeletePath removes every entry of path and advances its generation, so the
// instances loaded before can't write again. Used when path's config file is
// deleted, and ahead of re-indexing its instances on a reload.
func (r *InMemoryRegistry) DeletePath(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.data, path)

	if r.generations == nil {
		r.generations = make(map[string]uint64)
	}

	r.generations[path]++

	hlog.WithField("path", path).WithField("generation", r.generations[path]).Debug("Deleted the health records.")
}
