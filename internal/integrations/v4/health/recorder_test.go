// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"context"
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

func TestRecorder_RecordingBranches(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex}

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
				r.BeginRound()
				r.DataReceived()
				r.EndRound()
			},
			healthy: true,
			status:  StatusSuccess,
			lastErr: "",
		},
		{
			name: "failure: process error",
			events: func(r *Recorder) {
				r.BeginRound()
				r.Failed("", "exit status 3")
				r.EndRound()
			},
			healthy: false,
			status:  StatusFailed,
			lastErr: "exit status 3",
		},
		{
			name: "empty report: clean exit without data",
			events: func(r *Recorder) {
				r.BeginRound()
				r.EndRound()
			},
			healthy: false,
			status:  StatusEmptyData,
			lastErr: "",
		},
		{
			name: "empty report: invalid output only, with its error",
			events: func(r *Recorder) {
				r.BeginRound()
				r.InvalidOutput("pod=redis-0 ", "invalid integration output: bad line")
				r.EndRound()
			},
			healthy: false,
			status:  StatusEmptyData,
			lastErr: "pod=redis-0 invalid integration output: bad line",
		},
		{
			name: "success: invalid output next to data",
			events: func(r *Recorder) {
				r.BeginRound()
				r.InvalidOutput("", "invalid integration output: bad line")
				r.DataReceived()
				r.EndRound()
			},
			healthy: true,
			status:  StatusSuccess,
			lastErr: "",
		},
		{
			name: "empty report: invalid output of an earlier round is cleared",
			events: func(r *Recorder) {
				r.BeginRound()
				r.InvalidOutput("", "invalid integration output: bad line")
				r.EndRound()
				r.BeginRound()
				r.EndRound()
			},
			healthy: false,
			status:  StatusEmptyData,
			lastErr: "",
		},
		{
			name: "failure: process error wins over invalid output",
			events: func(r *Recorder) {
				r.BeginRound()
				r.InvalidOutput("", "invalid integration output: bad line")
				r.Failed("", "exit status 3")
				r.EndRound()
			},
			healthy: false,
			status:  StatusFailed,
			lastErr: "exit status 3",
		},
		{
			name: "never executed",
			events: func(r *Recorder) {
				r.BeginRound()
				r.NeverExecuted()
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
	key := Key{Path: recPath, Index: recIndex}
	recorder := newTestRecorder(registry, key)

	recorder.DataReceived()

	first := entryOf(t, registry, key)

	recorder.DataReceived()

	second := entryOf(t, registry, key)

	assert.Equal(t, first.StartTimeUnixNano, second.StartTimeUnixNano)
	assert.Greater(t, second.StatusTimeUnixNano, first.StatusTimeUnixNano)
}

func TestRecorder_StickyFailure(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	// a failure followed by a late success within the same round stays failed.
	recorder.BeginRound()
	recorder.Failed("", "exit status 1")
	recorder.DataReceived()
	recorder.EndRound()

	entry := entryOf(t, registry, key)
	assert.False(t, entry.Healthy)
	assert.Equal(t, StatusFailed, entry.Status)
	assert.Equal(t, "exit status 1", entry.LastError)

	// a new round clears it.
	recorder.BeginRound()
	recorder.DataReceived()
	recorder.EndRound()

	entry = entryOf(t, registry, key)
	assert.True(t, entry.Healthy)
	assert.Equal(t, StatusSuccess, entry.Status)
	assert.Empty(t, entry.LastError)
}

func TestRecorder_FailureAfterSuccessInSameRound(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	recorder.BeginRound()
	recorder.DataReceived()
	recorder.Failed("", "exit status 2")
	recorder.EndRound()

	entry := entryOf(t, registry, key)
	assert.False(t, entry.Healthy)
	assert.Equal(t, StatusFailed, entry.Status)
}

func TestRecorder_DiscoveryAggregation(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex}

	k8sIdentity := DiscoveryIdentity(
		testCommandDiscovery,
		map[string]string{testPodName: testPodRedis0, "namespaceName": testNamespace},
	)
	dockerIdentity := DiscoveryIdentity("docker", map[string]string{"containerName": testRedisName})

	t.Run("all matches write to the same path+index", func(t *testing.T) {
		t.Parallel()

		registry := NewInMemoryRegistry()
		recorder := newTestRecorder(registry, key)

		recorder.BeginRound()
		recorder.DataReceived() // match 1
		recorder.DataReceived() // match 2
		recorder.EndRound()

		all := registry.ListAll()
		require.Len(t, all, 1)
		assert.Len(t, all[key.Path], 1)
	})

	t.Run("last_error carries the identity of the failing match", func(t *testing.T) {
		t.Parallel()

		registry := NewInMemoryRegistry()
		recorder := newTestRecorder(registry, key)

		recorder.BeginRound()
		recorder.DataReceived()
		recorder.Failed(k8sIdentity, "exit status 1")

		assert.Equal(t, "[pod=redis-0 namespace=prod] exit status 1", entryOf(t, registry, key).LastError)

		// the most recent failing match wins, and the round stays failed
		recorder.Failed(dockerIdentity, "exit status 7")
		recorder.DataReceived()
		recorder.EndRound()

		entry := entryOf(t, registry, key)
		assert.False(t, entry.Healthy)
		assert.Equal(t, "[container=redis] exit status 7", entry.LastError)
	})

	t.Run("data from one match avoids empty report for the whole round", func(t *testing.T) {
		t.Parallel()

		registry := NewInMemoryRegistry()
		recorder := newTestRecorder(registry, key)

		recorder.BeginRound()
		recorder.DataReceived() // match 1 reports; match 2 exits cleanly with nothing
		recorder.EndRound()

		assert.Equal(t, StatusSuccess, entryOf(t, registry, key).Status)
	})
}

func TestRecorder_ConfigProtocolParentAndChildShareKey(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex}
	registry := NewInMemoryRegistry()

	// the child gets its own recorder (own round state) built from the parent's key.
	parent := newTestRecorder(registry, key)
	child := newTestRecorder(registry, key)

	parent.BeginRound()
	parent.DataReceived() // the config-protocol request line
	parent.EndRound()
	assert.True(t, entryOf(t, registry, key).Healthy)

	child.BeginRound()
	child.Failed("", "exit status 1")
	assert.False(t, entryOf(t, registry, key).Healthy, "child failure shows under the parent's key")
	assert.Len(t, registry.ListAll()[key.Path], 1, "single shared record")

	child.EndRound()
	child.BeginRound()
	child.DataReceived()
	assert.True(t, entryOf(t, registry, key).Healthy, "child recovery shows under the parent's key")
}

func TestRecorder_ChildDataMasksParentCrash(t *testing.T) {
	t.Parallel()

	// accepted trade-off in the CDD: a child reporting real data can mask a parent that already crashed.
	key := Key{Path: recPath, Index: recIndex}
	registry := NewInMemoryRegistry()
	parent := newTestRecorder(registry, key)
	child := newTestRecorder(registry, key)

	parent.BeginRound()
	parent.Failed("", "exit status 2")
	assert.False(t, entryOf(t, registry, key).Healthy)

	child.BeginRound()
	child.DataReceived()

	entry := entryOf(t, registry, key)
	assert.True(t, entry.Healthy, "documented limitation: child data overwrites the parent failure")
	assert.Equal(t, StatusSuccess, entry.Status)
}

func TestRecorder_CancelledContextAndNil(t *testing.T) {
	t.Parallel()

	key := Key{Path: recPath, Index: recIndex}
	registry := NewInMemoryRegistry()
	recorder := newTestRecorder(registry, key)

	ctx, cancel := context.WithCancel(context.Background())
	recorder.BindContext(ctx)
	recorder.DataReceived()
	registry.DeletePath(key.Path) // e.g. config file deleted

	cancel()
	recorder.DataReceived()
	recorder.Failed("", "boom")
	recorder.EndRound()

	_, found := registry.Get(key.Path, key.Index)
	assert.False(t, found, "recorder bound to a cancelled context must not resurrect the record")

	var none *Recorder

	assert.NotPanics(t, func() {
		none.BeginRound()
		none.DataReceived()
		none.Failed("", "x")
		none.NeverExecuted()
		none.EndRound()
		none.BindContext(context.Background())
	})

	assert.Nil(t, NewRecorder(nil, key))
	assert.Nil(t, NewRecorder(registry, Key{Path: "", Index: ""}))
}
