// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	recPath  = "/etc/newrelic-infra/integrations.d/redis-config.yaml"
	recIndex = "1"
)

func newTestRecorder(registry *InMemoryRegistry, key Key) *Recorder {
	recorder := NewRecorder(registry, key)
	tick := int64(0)
	recorder.now = func() time.Time {
		tick++

		return time.Unix(0, tick)
	}

	return recorder
}

func entryOf(t *testing.T, registry *InMemoryRegistry, key Key) Entry {
	t.Helper()

	entry, found := registry.Get(key.Path, key.Index)
	require.True(t, found, "expected an entry for %v", key)

	return entry
}

//nolint:funlen // one table case per recording branch
func TestRecorder_RecordingBranches(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}

	cases := []struct {
		name    string
		events  func(r *Recorder)
		healthy bool
		status  string
		lastErr string
	}{
		{
			name: "success: data line",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.DataReceived()
				round.EndRound()
			},
			healthy: true,
			status:  StatusSuccess,
			lastErr: "",
		},
		{
			name: "failure: process error",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.Failed("", "exit status 3")
				round.EndRound()
			},
			healthy: false,
			status:  StatusFailed,
			lastErr: "exit status 3",
		},
		{
			name: "empty report: clean exit without data",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.EndRound()
			},
			healthy: false,
			status:  StatusEmptyData,
			lastErr: "",
		},
		{
			name: "empty report: invalid output only, with its error",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.InvalidOutput("pod=redis-0 ", "invalid integration output: bad line")
				round.EndRound()
			},
			healthy: false,
			status:  StatusEmptyData,
			lastErr: "pod=redis-0 invalid integration output: bad line",
		},
		{
			name: "success: invalid output next to data",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.InvalidOutput("", "invalid integration output: bad line")
				round.DataReceived()
				round.EndRound()
			},
			healthy: true,
			status:  StatusSuccess,
			lastErr: "",
		},
		{
			name: "empty report: invalid output of an earlier round is cleared",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.InvalidOutput("", "invalid integration output: bad line")
				round.EndRound()
				round = r.BeginRound()
				round.EndRound()
			},
			healthy: false,
			status:  StatusEmptyData,
			lastErr: "",
		},
		{
			name: "failure: process error wins over invalid output",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.InvalidOutput("", "invalid integration output: bad line")
				round.Failed("", "exit status 3")
				round.EndRound()
			},
			healthy: false,
			status:  StatusFailed,
			lastErr: "exit status 3",
		},
		{
			name: "never executed",
			events: func(r *Recorder) {
				round := r.BeginRound()
				round.NeverExecuted()
			},
			healthy: true,
			status:  StatusNeverExecuted,
			lastErr: "",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			registry := NewInMemoryRegistry()
			testCase.events(newTestRecorder(registry, key))

			entry := entryOf(t, registry, key)
			assert.Equal(t, testCase.healthy, entry.Healthy)
			assert.Equal(t, testCase.status, entry.Status)
			assert.Equal(t, testCase.lastErr, entry.LastError)
			assert.NotZero(t, entry.StatusTimeUnixNano)
			assert.NotZero(t, entry.StartTimeUnixNano)
		})
	}
}

func TestRecorder_StartTimeIsStable(t *testing.T) {
	t.Parallel()

	registry := NewInMemoryRegistry()
	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	recorder := newTestRecorder(registry, key)

	round := recorder.BeginRound()
	round.DataReceived()

	first := entryOf(t, registry, key)

	round.DataReceived()

	second := entryOf(t, registry, key)

	assert.Equal(t, first.StartTimeUnixNano, second.StartTimeUnixNano)
	assert.Greater(t, second.StatusTimeUnixNano, first.StatusTimeUnixNano)
}

func TestRecorder_StickyFailure(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	// a failure followed by a late success within the same round stays failed.
	round := recorder.BeginRound()
	round.Failed("", "exit status 1")
	round.DataReceived()
	round.EndRound()

	entry := entryOf(t, registry, key)
	assert.False(t, entry.Healthy)
	assert.Equal(t, StatusFailed, entry.Status)
	assert.Equal(t, "exit status 1", entry.LastError)

	// a new round clears it.
	round = recorder.BeginRound()
	round.DataReceived()
	round.EndRound()

	entry = entryOf(t, registry, key)
	assert.True(t, entry.Healthy)
	assert.Equal(t, StatusSuccess, entry.Status)
	assert.Empty(t, entry.LastError)
}

func TestRecorder_FailureAfterSuccessInSameRound(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	round := recorder.BeginRound()
	round.DataReceived()
	round.Failed("", "exit status 2")
	round.EndRound()

	entry := entryOf(t, registry, key)
	assert.False(t, entry.Healthy)
	assert.Equal(t, StatusFailed, entry.Status)
}

func TestRecorder_DiscoveryAggregation(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}

	k8sIdentity := DiscoveryIdentity(
		testCommandDiscovery,
		map[string]string{annotationPodName: testPodRedis0, "namespaceName": testNamespace},
	)
	dockerIdentity := DiscoveryIdentity("docker", map[string]string{"containerName": testRedisName})

	t.Run("all matches write to the same path+index", func(t *testing.T) {
		t.Parallel()

		registry := NewInMemoryRegistry()
		recorder := newTestRecorder(registry, key)

		round := recorder.BeginRound()
		round.DataReceived() // match 1
		round.DataReceived() // match 2
		round.EndRound()

		all := registry.ListAll()
		require.Len(t, all, 1)
		assert.Len(t, all[key.Path], 1)
	})

	t.Run("last_error carries the identity of the failing match", func(t *testing.T) {
		t.Parallel()

		registry := NewInMemoryRegistry()
		recorder := newTestRecorder(registry, key)

		round := recorder.BeginRound()
		round.DataReceived()
		round.Failed(k8sIdentity, "exit status 1")

		assert.Equal(t, "[pod=redis-0 namespace=prod] exit status 1", entryOf(t, registry, key).LastError)

		// the most recent failing match wins, and the round stays failed
		round.Failed(dockerIdentity, "exit status 7")
		round.DataReceived()
		round.EndRound()

		entry := entryOf(t, registry, key)
		assert.False(t, entry.Healthy)
		assert.Equal(t, "[container=redis] exit status 7", entry.LastError)
	})

	t.Run("data from one match avoids empty report for the whole round", func(t *testing.T) {
		t.Parallel()

		registry := NewInMemoryRegistry()
		recorder := newTestRecorder(registry, key)

		round := recorder.BeginRound()
		round.DataReceived() // match 1 reports; match 2 exits cleanly with nothing
		round.EndRound()

		assert.Equal(t, StatusSuccess, entryOf(t, registry, key).Status)
	})
}

func TestRecorder_ConfigProtocolParentAndChildShareKey(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()

	// the child gets its own recorder (own round state) built from the parent's key.
	parent := newTestRecorder(registry, key)
	child := newTestRecorder(registry, key)

	// the config-protocol request line is data, but only the children it requests report.
	parentRound := parent.BeginRound()
	parentRound.ConfigRequested()
	parentRound.EndRound()

	_, found := registry.Get(key.Path, key.Index)
	assert.False(t, found, "neither success nor an empty report before the child reports")

	childRound := child.BeginRound()
	childRound.Failed("", "exit status 1")
	assert.False(t, entryOf(t, registry, key).Healthy, "child failure shows under the parent's key")
	assert.Len(t, registry.ListAll()[key.Path], 1, "single shared record")

	// the parent re-sends its config request: the child's failure stays.
	parentRound = parent.BeginRound()
	parentRound.ConfigRequested()
	parentRound.EndRound()
	assert.Equal(t, StatusFailed, entryOf(t, registry, key).Status, "the parent must not hide the child's failure")

	childRound.EndRound()
	childRound = child.BeginRound()
	childRound.DataReceived()
	assert.True(t, entryOf(t, registry, key).Healthy, "child recovery shows under the parent's key")
}

func TestRecorder_EventsOfAReplacedRoundAreDropped(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	// round 1 times out, and round 2 starts before its process' exit error arrives.
	timedOut := recorder.BeginRound()
	timedOut.Failed("", "integration timed out")

	next := recorder.BeginRound()
	next.DataReceived()

	timedOut.Failed("", "signal: killed")
	timedOut.EndRound()

	entry := entryOf(t, registry, key)
	assert.Equal(t, StatusSuccess, entry.Status, "round 1's late events must not change round 2: %s", entry.LastError)

	next.EndRound()
	assert.Equal(t, StatusSuccess, entryOf(t, registry, key).Status)
}

func TestRecorder_ChildDataMasksParentCrash(t *testing.T) {
	t.Parallel()

	// accepted trade-off in the CDD: a child reporting real data can mask a parent that already crashed.
	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()
	parent := newTestRecorder(registry, key)
	child := newTestRecorder(registry, key)

	parentRound := parent.BeginRound()
	parentRound.Failed("", "exit status 2")
	assert.False(t, entryOf(t, registry, key).Healthy)

	childRound := child.BeginRound()
	childRound.DataReceived()

	entry := entryOf(t, registry, key)
	assert.True(t, entry.Healthy, "documented limitation: child data overwrites the parent failure")
	assert.Equal(t, StatusSuccess, entry.Status)
}

func TestRecorder_CancelledContextAndNil(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	ctx, cancel := context.WithCancel(context.Background())
	recorder.BindContext(ctx)
	round := recorder.BeginRound()
	round.DataReceived()
	registry.DeletePath(key.Path) // e.g. config file deleted

	cancel()
	round.DataReceived()
	round.Failed("", "boom")
	round.EndRound()

	_, found := registry.Get(key.Path, key.Index)
	assert.False(t, found, "recorder bound to a cancelled context must not resurrect the record")

	var none *Recorder

	assert.NotPanics(t, func() {
		round := none.BeginRound()
		round.DataReceived()
		round.ConfigRequested()
		round.Failed("", "x")
		round.InvalidOutput("", "x")
		round.NeverExecuted()
		round.EndRound()
		none.BindContext(context.Background())
	})

	assert.Nil(t, NewRecorder(nil, key))
	assert.Nil(t, NewRecorder(registry, Key{Path: "", Index: "", Generation: 0}))
}

func TestRecorder_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex, Generation: 0}
	registry := NewInMemoryRegistry()
	recorder := NewRecorder(registry, key)
	recorder.BindContext(context.Background())

	const (
		workerCount  = 50
		opsPerWorker = 100
	)

	var waitGroup sync.WaitGroup

	for worker := range workerCount {
		waitGroup.Go(func() {
			for iteration := range opsPerWorker {
				round := recorder.BeginRound()

				switch (worker + iteration) % 5 {
				case 0:
					round.DataReceived()
				case 1:
					round.Failed("", "exit status 1")
				case 2:
					round.InvalidOutput("", "invalid character")
				case 3:
					round.NeverExecuted()
				}

				round.EndRound()
				registry.Get(key.Path, key.Index)
				registry.ListAll()
			}
		})
	}

	waitGroup.Wait()

	healthyByStatus := map[string]bool{
		StatusSuccess:       true,
		StatusNeverExecuted: true,
		StatusFailed:        false,
		StatusEmptyData:     false,
	}

	entry := entryOf(t, registry, key)
	wantHealthy, valid := healthyByStatus[entry.Status]
	require.True(t, valid, "unexpected status %q", entry.Status)
	assert.Equal(t, wantHealthy, entry.Healthy, "healthy flag must match status %q", entry.Status)
}
