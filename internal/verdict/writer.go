// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package verdict stores the verdicts of evaluation calls off the call path, and sweeps them when they
// expire.
package verdict

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Registry is the part of the registry the writer reads: a project's verdict_days.
type Registry interface {
	Snapshot(project string) (*core.Snapshot, error)
}

// Options tune a Writer. A zero field takes its default.
type Options struct {
	QueueSize  int           // verdict rows waiting in memory; default 10000
	BatchSize  int           // the most rows one InsertVerdicts gets; default 1000
	FlushEvery time.Duration // the longest a row waits before a write starts; default 1s
}

// Stats counts verdict rows since New.
type Stats struct {
	Accepted int64 `json:"accepted"` // rows Add queued
	Dropped  int64 `json:"dropped"`  // rows Add dropped: the queue was full or the writer closed
	Written  int64 `json:"written"`  // rows stored
	Failed   int64 `json:"failed"`   // rows InsertVerdicts refused, or Close ran out of time for
}

const (
	defaultDays  = 30
	writeTimeout = 5 * time.Second
	warnEvery    = time.Minute // the shortest time between two Warnings of one kind
)

// Writer is the core.VerdictSink that stores verdicts. It starts its goroutine in New.
type Writer struct {
	st    core.VerdictStore
	reg   Registry
	clock core.Clock
	log   *slog.Logger
	o     Options

	ctx    context.Context // cancelled when Close runs out of time, or when it ends: it stops a write in progress
	cancel context.CancelFunc
	wake   chan struct{} // Add's signal that rows are queued; size 1
	stop   chan struct{} // closed by Close
	done   chan struct{} // closed when the goroutine has returned

	mu       sync.Mutex
	closed   bool
	queue    []core.VerdictBatch // what Add accepted and the goroutine has not taken yet, in order
	pending  int                 // rows queued or being written: what QueueSize bounds
	stats    Stats
	dropping int64     // rows dropped for a full queue since the last such Warning
	failing  int64     // rows not stored since the last such Warning
	failErr  error     // the last error of those
	dropWarn time.Time // when each Warning was last logged
	failWarn time.Time
	atStop   int64 // rows not stored because Close ran out of time
}

var _ core.VerdictSink = (*Writer)(nil)

// New starts the writer. *registry.Memory is a Registry.
func New(st core.VerdictStore, reg Registry, clock core.Clock, log *slog.Logger, o Options) *Writer {
	if o.QueueSize <= 0 {
		o.QueueSize = 10000
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 1000
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Writer{st: st, reg: reg, clock: clock, log: log, o: o, ctx: ctx, cancel: cancel,
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go w.run()
	return w
}

// Add queues one call's verdicts and returns at once. It never blocks and never calls the store or the registry.
// When the writer is closed, or the batch does not fit in the queue, the whole batch is dropped.
func (w *Writer) Add(b core.VerdictBatch) {
	n := len(b.Rows)
	if n == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		w.stats.Dropped += int64(n)
		return
	}
	if w.pending+n > w.o.QueueSize {
		w.stats.Dropped += int64(n)
		w.dropping += int64(n)
		return
	}
	w.queue = append(w.queue, b)
	w.pending += n
	w.stats.Accepted += int64(n)
	select {
	case w.wake <- struct{}{}:
	default: // a wake is already waiting
	}
}

// Close stops taking verdicts and waits until the queued ones are stored. When ctx ends first, it stops the write
// in progress, counts the rows not stored as failed, logs how many at Warn and returns an error that says so.
// A second Close returns nil.
func (w *Writer) Close(ctx context.Context) error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	w.mu.Unlock()
	close(w.stop)
	select {
	case <-w.done:
	case <-ctx.Done():
		w.cancel() // the goroutine gives up on the rest and counts it
		<-w.done
	}
	w.cancel()
	w.mu.Lock()
	n := w.atStop
	w.mu.Unlock()
	if n == 0 {
		return nil
	}
	msg := fmt.Sprintf("verdicts: %d verdicts not stored at stop", n)
	w.log.Warn(msg)
	return errors.New(msg)
}

// Stats returns the counts since New.
func (w *Writer) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

// run writes what is queued each time Add signals, every FlushEvery, and once more at Close, then returns.
func (w *Writer) run() {
	defer close(w.done)
	tick := time.NewTicker(w.o.FlushEvery)
	defer tick.Stop()
	for {
		stopping := false
		select {
		case <-w.wake:
		case <-tick.C:
		case <-w.stop:
			stopping = true
		}
		w.writeQueued()
		w.warn(stopping)
		if stopping {
			return
		}
	}
}

// writeQueued takes everything queued and writes it in order, at most BatchSize rows per InsertVerdicts. Each
// InsertVerdicts holds whole calls only, so a call whose rows fail to store (two of its ids the store cleans to
// one) never takes another call's rows with it. A call over BatchSize alone is written in parts of its own.
func (w *Writer) writeQueued() {
	w.mu.Lock()
	batches := w.queue
	w.queue = nil
	w.mu.Unlock()
	if len(batches) == 0 {
		return
	}
	var part []core.VerdictRow
	days := map[string]int{} // verdict_days by project, read once per round
	for _, b := range batches {
		rows := w.fill(b, days)
		if len(part) > 0 && len(part)+len(rows) > w.o.BatchSize {
			w.write(part)
			part = nil
		}
		if len(rows) > w.o.BatchSize {
			for own := range slices.Chunk(rows, w.o.BatchSize) {
				w.write(own)
			}
			continue
		}
		part = append(part, rows...)
	}
	if len(part) > 0 {
		w.write(part)
	}
}

// fill is the rows of b with the batch's fields: the call's ids, the probability source, CreatedAt and
// ExpiresAt, verdict_days after CreatedAt. days caches verdict_days by project.
func (w *Writer) fill(b core.VerdictBatch, days map[string]int) []core.VerdictRow {
	created := b.At.UTC()
	if b.At.IsZero() {
		created = w.clock.Now().UTC()
	}
	d, ok := days[b.Project]
	if !ok {
		d = w.days(b.Project)
		days[b.Project] = d
	}
	expires := created.AddDate(0, 0, d) // d x 24 h: the time is UTC
	rows := make([]core.VerdictRow, 0, len(b.Rows))
	for _, r := range b.Rows {
		r.CallID, r.Project, r.Operation, r.Vendor, r.VendorModel = b.CallID, b.Project, b.Operation, b.Vendor, b.VendorModel
		r.Source = cmp.Or(r.Source, b.Source, core.ProbabilityVendor)
		r.CreatedAt, r.ExpiresAt = created, expires
		rows = append(rows, r)
	}
	return rows
}

// days is the project's verdict_days, or 30 when it is 0 or the snapshot cannot be read.
func (w *Writer) days(project string) int {
	if w.reg == nil {
		return defaultDays
	}
	if snap, err := w.reg.Snapshot(project); err == nil && snap != nil && snap.Settings.VerdictDays > 0 {
		return snap.Settings.VerdictDays
	}
	return defaultDays
}

// write stores rows with one InsertVerdicts. Nothing is retried: a failure counts the rows as failed. Once Close
// has run out of time, it skips the store and counts the rows for Close's line.
func (w *Writer) write(rows []core.VerdictRow) {
	err := w.ctx.Err()
	if err == nil {
		ctx, cancel := context.WithTimeout(w.ctx, writeTimeout)
		err = w.st.InsertVerdicts(ctx, rows)
		cancel()
	}
	n := int64(len(rows))
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending -= len(rows)
	switch {
	case err == nil:
		w.stats.Written += n
	case w.ctx.Err() != nil:
		w.stats.Failed += n
		w.atStop += n
	default:
		w.stats.Failed += n
		w.failing += n
		w.failErr = err
	}
}

// warn logs the Warnings that are due: rows dropped for a full queue and rows not stored, each with the count
// since its last line, at most once per warnEvery each. At the stop (final) it logs what is left whenever it is.
// Never at Error: a lost verdict needs no person.
func (w *Writer) warn(final bool) {
	now := w.clock.Now()
	due := func(last time.Time) bool { return final || last.IsZero() || now.Sub(last) >= warnEvery }
	w.mu.Lock()
	var dropped, failed int64
	var err error
	if w.dropping > 0 && due(w.dropWarn) {
		dropped, w.dropping, w.dropWarn = w.dropping, 0, now
	}
	if w.failing > 0 && due(w.failWarn) {
		failed, err, w.failing, w.failErr, w.failWarn = w.failing, w.failErr, 0, nil, now
	}
	w.mu.Unlock()
	if dropped > 0 {
		w.log.Warn(fmt.Sprintf("verdicts: the queue was full; dropped %d verdicts", dropped))
	}
	if failed > 0 {
		w.log.Warn(fmt.Sprintf("verdicts: could not store %d verdicts: %v", failed, err))
	}
}
