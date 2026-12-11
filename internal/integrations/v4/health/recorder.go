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
	StatusNeverExecuted = "No integration execution recorded yet"
)

// Writer is the write side of the health registry that a Recorder needs.
type Writer interface {
	Record(path, index string, entry Entry)
}

// Key identifies the registry record an integration instance writes to:
// config file path plus the 1-based index of the instance within that file.
// Config-protocol children carry their parent's Key.
type Key struct {
	Path  string
	Index string
}

// Recorder translates the events of one runner (stdout data, process exit,
// scheduling decisions) into registry writes, following the CDD recording
// rule. All the matches of a discovery-backed entry share one Recorder, so a
// discovery-evaluation cycle is a single round with a sticky failure.
//
// A nil *Recorder is valid and records nothing.
type Recorder struct {
	writer Writer
	key    Key
	now    func() time.Time

	mu           sync.Mutex
	startTime    int64
	done         <-chan struct{} // closed when the bound context is cancelled; nil never closes
	roundFailed  bool
	roundSawData int
	// roundOutputErr is the last invalid-output error of the round: an empty round reports it.
	roundOutputErr string
}

// NewRecorder returns a Recorder writing to writer under key. It returns nil
// (a no-op Recorder) when writer is nil or key has no path.
func NewRecorder(writer Writer, key Key) *Recorder {
	if writer == nil || key.Path == "" {
		return nil
	}

	return &Recorder{
		writer:         writer,
		key:            key,
		now:            time.Now,
		mu:             sync.Mutex{},
		startTime:      0,
		done:           nil,
		roundFailed:    false,
		roundSawData:   0,
		roundOutputErr: "",
	}
}

// BeginRound starts a new round, clearing the sticky failure, the "saw data"
// counter and the invalid-output error.
func (r *Recorder) BeginRound() {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.roundFailed = false
	r.roundSawData = 0
	r.roundOutputErr = ""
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
func (r *Recorder) NeverExecuted() {
	r.write(true, StatusNeverExecuted, "", nil)
}

// DataReceived records a real data line. The line is always counted as data
// seen in this round, but the record only turns healthy if the round hasn't
// already failed.
func (r *Recorder) DataReceived() {
	r.write(true, StatusSuccess, "", func() bool {
		r.roundSawData++

		return !r.roundFailed
	})
}

// Failed records a process error and locks the round as failed. lastError
// must already be obfuscated; discoveryIdentity is prefixed to it.
func (r *Recorder) Failed(discoveryIdentity, lastError string) {
	r.write(false, StatusFailed, discoveryIdentity+lastError, func() bool {
		r.roundFailed = true

		return true
	})
}

// InvalidOutput notes a stdout line that isn't valid integration output. The
// line isn't data and the record doesn't change: if the round ends empty,
// EndRound reports this error. lastError must already be obfuscated;
// discoveryIdentity is prefixed to it.
func (r *Recorder) InvalidOutput(discoveryIdentity, lastError string) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.roundOutputErr = discoveryIdentity + lastError
}

// EndRound records "reporting empty data" if every process of the round
// exited cleanly without sending a single data line, with the round's last
// invalid-output error, if any, as last_error.
func (r *Recorder) EndRound() {
	if r == nil {
		return
	}

	r.mu.Lock()
	outputErr := r.roundOutputErr
	r.mu.Unlock()

	r.write(false, StatusEmptyData, outputErr, func() bool {
		return !r.roundFailed && r.roundSawData == 0
	})
}

// write stores an entry when guard (evaluated under the lock, may be nil)
// allows it.
func (r *Recorder) write(healthy bool, status, lastError string, guard func() bool) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	select {
	case <-r.done:
		return
	default:
	}

	if guard != nil && !guard() {
		return
	}

	nowNano := r.now().UnixNano()
	if r.startTime == 0 {
		r.startTime = nowNano
	}

	r.writer.Record(r.key.Path, r.key.Index, Entry{
		Healthy:            healthy,
		Status:             status,
		LastError:          lastError,
		StartTimeUnixNano:  r.startTime,
		StatusTimeUnixNano: nowNano,
	})
}
