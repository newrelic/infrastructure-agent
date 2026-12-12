// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"context"
	"sync"
	"time"
)

// Statuses written to the registry.
const (
	StatusSuccess       = "execution successful"
	StatusFailed        = "execution failed"
	StatusEmptyData     = "reporting empty data"
	StatusNeverExecuted = "no integration execution recorded yet"
)

// Key identifies the registry record an integration instance writes to:
// config file path plus the 1-based index of the instance within that file.
// Config-protocol children carry their parent's Key.
type Key struct {
	Path  string
	Index string
	// Generation is the registry generation of Path when the instance was loaded: once a delete or a reload of
	// the config file advances it, the instance's writes are dropped. See InMemoryRegistry.Generation.
	Generation uint64
}

// Recorder translates the events of one runner (stdout data, process exit,
// scheduling decisions) into registry writes, following the CDD recording
// rule. All the matches of a discovery-backed entry share one Recorder, so a
// discovery-evaluation cycle is a single round with a sticky failure.
//
// A nil *Recorder is valid and records nothing.
type Recorder struct {
	registry *InMemoryRegistry
	key      Key
	now      func() time.Time

	// mu guards startTime, done and the round fields.
	mu        sync.Mutex
	startTime int64
	done      <-chan struct{} // closed when the bound context is cancelled; nil never closes
	// round counts the BeginRound calls: only the events of the latest round are recorded.
	round        uint64
	roundFailed  bool
	roundSawData int
	// roundOutputErr is the last invalid-output error of the round: an empty round reports it.
	roundOutputErr string
}

// NewRecorder returns a Recorder writing to registry under key. It returns nil
// (a no-op Recorder) when registry is nil or key has no path.
func NewRecorder(registry *InMemoryRegistry, key Key) *Recorder {
	if registry == nil || key.Path == "" {
		return nil
	}

	return &Recorder{
		registry:       registry,
		key:            key,
		now:            time.Now,
		mu:             sync.Mutex{},
		startTime:      0,
		done:           nil,
		round:          0,
		roundFailed:    false,
		roundSawData:   0,
		roundOutputErr: "",
	}
}

// Round records the events of one round. Once BeginRound starts the next round, the events of this one are
// dropped, so a process that outlives its round, like one killed by a timeout, can't change the next round's
// record. The zero Round records nothing.
type Round struct {
	recorder *Recorder
	id       uint64
}

// BeginRound starts a new round, clearing the sticky failure, the "saw data"
// counter and the invalid-output error, and returns it.
func (r *Recorder) BeginRound() Round {
	if r == nil {
		return Round{recorder: nil, id: 0}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.round++
	r.roundFailed = false
	r.roundSawData = 0
	r.roundOutputErr = ""

	return Round{recorder: r, id: r.round}
}

// BindContext makes every write after ctx is cancelled a no-op, so goroutines
// outliving a cancelled runner can't resurrect a record that the config
// watcher has deleted. Pass the runner's own context, not a timeout-derived
// one: a timeout kill is a real failure and must still be recorded.
func (r *Recorder) BindContext(ctx context.Context) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.done = ctx.Done()
}

// NeverExecuted records that the instance did not run this round (unmet
// `when:` conditions, or discovery matched nothing).
func (rd Round) NeverExecuted() {
	rd.write(true, StatusNeverExecuted, func(*Recorder) (string, bool) { return "", true })
}

// DataReceived records a real data line. The line is always counted as data
// seen in this round, but the record only turns healthy if the round hasn't
// already failed.
func (rd Round) DataReceived() {
	rd.write(true, StatusSuccess, func(r *Recorder) (string, bool) {
		r.roundSawData++

		return "", !r.roundFailed
	})
}

// ConfigRequested notes a config-protocol request line. It counts as data, so the round doesn't end as
// "reporting empty data", but writes nothing: the children it requests report under the same key, and a
// success written by the parent would hide their failures.
func (rd Round) ConfigRequested() {
	rd.write(false, "", func(r *Recorder) (string, bool) {
		r.roundSawData++

		return "", false
	})
}

// Failed records a process error and locks the round as failed. lastError
// must already be obfuscated; discoveryIdentity is prefixed to it.
func (rd Round) Failed(discoveryIdentity, lastError string) {
	rd.write(false, StatusFailed, func(r *Recorder) (string, bool) {
		r.roundFailed = true

		return discoveryIdentity + lastError, true
	})
}

// InvalidOutput notes a stdout line that isn't valid integration output. The
// line isn't data and the record doesn't change: if the round ends empty,
// EndRound reports this error. lastError must already be obfuscated;
// discoveryIdentity is prefixed to it.
func (rd Round) InvalidOutput(discoveryIdentity, lastError string) {
	rd.write(false, "", func(r *Recorder) (string, bool) {
		r.roundOutputErr = discoveryIdentity + lastError

		return "", false
	})
}

// EndRound records "reporting empty data" if every process of the round
// exited cleanly without sending a single data line, with the round's last
// invalid-output error, if any, as last_error.
func (rd Round) EndRound() {
	rd.write(false, StatusEmptyData, func(r *Recorder) (string, bool) {
		return r.roundOutputErr, !r.roundFailed && r.roundSawData == 0
	})
}

// write runs event under the lock, unless the round has been replaced or the bound context cancelled, and
// records status with the last error event returns, if event asks for it.
func (rd Round) write(healthy bool, status string, event func(r *Recorder) (lastError string, record bool)) {
	rec := rd.recorder
	if rec == nil {
		return
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()

	if rd.id != rec.round {
		hlog.WithField("path", rec.key.Path).WithField("index", rec.key.Index).
			Debug("Dropping a health event of a round that has been replaced.")

		return
	}

	select {
	case <-rec.done:
		return
	default:
	}

	lastError, record := event(rec)
	if !record {
		return
	}

	nowNano := rec.now().UnixNano()
	if rec.startTime == 0 {
		rec.startTime = nowNano
	}

	rec.registry.Record(rec.key, Entry{
		Healthy:            healthy,
		Status:             status,
		LastError:          lastError,
		StartTimeUnixNano:  rec.startTime,
		StatusTimeUnixNano: nowNano,
	})
}
