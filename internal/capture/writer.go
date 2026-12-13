// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package capture keeps the request and response text of calls: masked, cut
// to a size limit, sealed with a key of its own and stored off the call path,
// then removed when the project's capture period ends.
package capture

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// BoxPurpose is the secretbox purpose of captures.
const BoxPurpose = "captures"

// ErrCannotOpen is what Read returns for a stored capture that does not open.
var ErrCannotOpen = errors.New("the capture cannot be decrypted")

// Registry is the part of the registry the writer reads: a project's capture_days.
type Registry interface {
	Snapshot(project string) (*core.Snapshot, error)
}

// Options tune a Writer. A zero field takes its default.
type Options struct {
	QueueSize     int           // captures waiting in memory; default 1000
	MaxTextBytes  int           // the longest request or response kept; a longer one keeps its first MaxTextBytes bytes; default 2 MiB
	MaxQueueBytes int64         // text waiting in memory, both texts counted; default 64 MiB
	FirstSweep    time.Duration // the first removal of expired captures after New; default 1m
	SweepEvery    time.Duration // the removals after it; default 1h
}

// Stats counts captures since New.
type Stats struct {
	Accepted  int64 `json:"accepted"`  // Capture returned true
	Refused   int64 `json:"refused"`   // Capture returned false for a row that was not sensitive: the queue was full or the writer closed
	Truncated int64 `json:"truncated"` // stored with a text cut to MaxTextBytes
	Written   int64 `json:"written"`   // stored
	Failed    int64 `json:"failed"`    // not stored: sealing or PutCapture failed, or Close ran out of time
	Removed   int64 `json:"removed"`   // deleted by sweeps
}

const (
	defaultDays = 30
	// slack is how much more than MaxTextBytes Capture copies, so a key that starts just
	// before the limit is masked whole before the text is cut.
	slack        = 4 << 10
	writeTimeout = 5 * time.Second
	failLogEvery = time.Minute // the shortest time between two "captures not stored" lines
	flagWhole    = 0
	flagCut      = 1
)

// A capture the store answers core.ErrBusy for is tried again busyRetry later, after the captures queued meanwhile,
// until busyFor has passed since it was first busy; then it counts as failed. The store waits a moment for the
// project's and the trace's locks before it answers so: a span write of a big trace holds the trace's lock for at
// most its request's insert timeout, and a trace deletion holds the project's lock a batch at a time, so a capture
// that waits gets in between two batches.
const (
	busyRetry = 100 * time.Millisecond
	busyFor   = 30 * time.Second
)

// The parts of a call, in the associated data of each sealed text.
const (
	partRequest  = "request"
	partResponse = "response"
)

// job is one accepted capture: its texts copied, at most MaxTextBytes + slack bytes each.
type job struct {
	c    core.Capture // CallID, Project, Operation, TraceID, CreatedAt, Request, Response
	cut  [2]bool      // the copy of the request, the response, already dropped the end of the text
	size int64        // the bytes of both texts

	// Set by the first write: the texts masked, cut and sealed (c.Request and c.Response are dropped then), so a
	// capture tried again is not sealed again.
	sealed    [2][]byte
	truncated bool
	busySince time.Time // when the store first answered core.ErrBusy; zero before
}

// Writer is the core.Capturer that masks, seals and stores texts off the call path.
type Writer struct {
	st    core.Store
	box   core.SecretBox
	reg   Registry
	clock core.Clock
	log   *slog.Logger
	o     Options

	ctx    context.Context // cancelled when Close ends: it stops the sweeps and any write in progress
	cancel context.CancelFunc
	jobs   chan job
	worker chan struct{} // closed when the worker has handled every job
	sweeps chan struct{} // closed when the sweep loop has stopped

	mu       sync.Mutex
	closed   bool
	queued   int64 // bytes of text queued or being written
	waiting  int   // captures set aside to be tried again (busy): they count against QueueSize too
	stats    Stats
	progress chan struct{} // closed and replaced each time a job is handled

	failEvery time.Duration // failLogEvery; tests shorten it
	busyRetry time.Duration // busyRetry; tests shorten it
	busyFor   time.Duration // busyFor; tests shorten it
	failing   int64         // writes failed since the last "captures not stored" line
	failErr   error         // the last of them
	failLine  *time.Timer   // writes that line when it fires; nil while none is due
}

var _ core.Capturer = (*Writer)(nil)

// New starts the writer. box is a secretbox built with BoxPurpose; *registry.Memory is a Registry.
func New(st core.Store, box core.SecretBox, reg Registry, clock core.Clock, log *slog.Logger, o Options) *Writer {
	if o.QueueSize <= 0 {
		o.QueueSize = 1000
	}
	if o.MaxTextBytes <= 0 {
		o.MaxTextBytes = 2 << 20
	}
	if o.MaxQueueBytes <= 0 {
		o.MaxQueueBytes = 64 << 20
	}
	if o.FirstSweep <= 0 {
		o.FirstSweep = time.Minute
	}
	if o.SweepEvery <= 0 {
		o.SweepEvery = time.Hour
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Writer{
		st: st, box: box, reg: reg, clock: clock, log: log, o: o,
		ctx: ctx, cancel: cancel,
		jobs:      make(chan job, o.QueueSize),
		worker:    make(chan struct{}),
		sweeps:    make(chan struct{}),
		progress:  make(chan struct{}),
		failEvery: failLogEvery,
		busyRetry: busyRetry,
		busyFor:   busyFor,
	}
	go w.run()
	go w.sweepLoop()
	return w
}

// Capture queues a copy of the texts and returns true, or returns false when
// the row is sensitive, the queue is full or the writer is closed. It never
// blocks and never touches the database.
func (w *Writer) Capture(_ context.Context, row core.CallRow, request, response []byte) bool {
	// The pipeline already skips sensitive operations; this second check keeps any caller from storing their text.
	if row.Sensitive {
		return false
	}
	// What would be copied: at most MaxTextBytes + slack bytes of each text, ending at a character boundary.
	req, resp := cut(request, w.o.MaxTextBytes+slack), cut(response, w.o.MaxTextBytes+slack)
	size := int64(len(req) + len(resp))
	// Check for room before copying, so a full queue (the database down) costs no copy, and again after.
	w.mu.Lock()
	full := w.full(size)
	if full {
		w.stats.Refused++
	}
	w.mu.Unlock()
	if full {
		return false
	}
	// The operation and the trace go with it: the store skips the capture when the operation is sensitive, or the trace
	// capture off, by the time it is written.
	j := job{c: core.Capture{CallID: row.CallID, Project: row.Project, Operation: row.Operation, TraceID: row.TraceID,
		CreatedAt: w.clock.Now()}, size: size}
	j.c.Request, j.cut[0] = append([]byte(nil), req...), len(req) < len(request)
	j.c.Response, j.cut[1] = append([]byte(nil), resp...), len(resp) < len(response)

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.full(size) {
		w.stats.Refused++
		return false
	}
	select {
	case w.jobs <- j: // under the mutex, so it never races Close closing the channel
		w.queued += j.size
		w.stats.Accepted++
		return true
	default:
		w.stats.Refused++
		return false
	}
}

// full reports whether a capture of size bytes finds no room: the writer is closed, or the
// queue, with the captures set aside to be tried again, holds QueueSize captures or would pass
// MaxQueueBytes. The caller holds w.mu.
func (w *Writer) full(size int64) bool {
	return w.closed || len(w.jobs)+w.waiting >= cap(w.jobs) || w.queued+size > w.o.MaxQueueBytes
}

// cut returns b's first n bytes, fewer when byte n is inside a UTF-8 character: the
// cut steps back to the character's start (at most 3 bytes, so bytes that are not
// UTF-8 are still cut at n).
func cut(b []byte, n int) []byte {
	if n >= len(b) {
		return b
	}
	for i := n; i > 0 && i > n-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			return b[:i]
		}
	}
	return b[:n]
}

// run writes the queued captures one at a time until Close closes the queue and every capture is handled. A capture
// whose trace or project another write holds (core.ErrBusy) is set aside and tried again busyRetry later, after the
// captures queued meanwhile, so one trace never holds back the captures of other traces. The captures of one trace
// wait together: a capture queued while another of its trace is set aside goes behind it untried, and a round tries a
// trace's captures in order until one is busy again. Each try of a busy trace waits a moment in the store, so a busy
// trace costs the others one such wait a round, however many of its captures wait.
func (w *Writer) run() {
	defer close(w.worker)
	jobs := w.jobs
	var busy []*job              // set aside, oldest first
	aside := map[[2]string]int{} // the captures in busy, by project and trace
	var due <-chan time.Time     // fires when busy is to be tried again; nil while busy is empty
	setAside := func(j *job) {
		busy = append(busy, j)
		aside[j.key()]++
	}
	for jobs != nil || len(busy) > 0 {
		select {
		case j, ok := <-jobs:
			if !ok {
				jobs = nil
				continue
			}
			if aside[j.key()] > 0 {
				if w.behind(&j) {
					setAside(&j)
				}
			} else if w.handle(&j) {
				setAside(&j)
			}
		case <-due:
			due = nil
			again := busy
			busy, aside = nil, map[[2]string]int{}
			held := map[[2]string]bool{} // the traces found busy in this round
			for _, j := range again {
				if held[j.key()] {
					if w.behind(j) {
						setAside(j)
					}
				} else if w.handle(j) {
					held[j.key()] = true
					setAside(j)
				}
			}
		}
		if len(busy) > 0 && due == nil {
			due = time.After(w.busyRetry)
		}
	}
}

// key is the project and the trace of j's capture: the captures of one key wait for the same locks.
func (j *job) key() [2]string { return [2]string{j.c.Project, j.c.TraceID} }

// handle writes j and counts it, or reports true when j is to be tried again (settle).
func (w *Writer) handle(j *job) (again bool) {
	truncated, err := w.write(j)
	return w.settle(j, truncated, err)
}

// behind keeps j set aside untried, behind a capture of its trace that the store found busy, as if the store had
// answered core.ErrBusy for it too (settle).
func (w *Writer) behind(j *job) (again bool) {
	return w.settle(j, false, core.Errorf(core.ErrBusy, "a capture of the same trace waits for its lock"))
}

// settle counts j's write, which answered err, or reports true when err is core.ErrBusy and j is to be tried again: it
// has not been busy for busyFor yet and Close has not run out of time.
func (w *Writer) settle(j *job, truncated bool, err error) (again bool) {
	if errors.Is(err, core.ErrBusy) && w.ctx.Err() == nil {
		first := j.busySince.IsZero()
		if first {
			j.busySince = time.Now()
		}
		if time.Since(j.busySince) < w.busyFor {
			if first {
				w.mu.Lock()
				w.waiting++
				w.mu.Unlock()
			}
			return true
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queued -= j.size
	if !j.busySince.IsZero() {
		w.waiting--
	}
	if err != nil {
		w.stats.Failed++
		// Once Close has run out of time, the rest are not counted for the log: the server logs one line.
		if w.ctx.Err() == nil {
			w.noteFailure(err)
		}
	} else {
		w.stats.Written++
		if truncated {
			w.stats.Truncated++
		}
	}
	close(w.progress)
	w.progress = make(chan struct{})
	return false
}

// noteFailure counts a failed write for the next "captures not stored" line, and starts the timer that writes
// it when none is running: while the store fails, the log gets one line a minute, not one per call. The
// caller holds w.mu.
func (w *Writer) noteFailure(err error) {
	w.failing++
	w.failErr = err
	if w.failLine == nil {
		w.failLine = time.AfterFunc(w.failEvery, w.logFailures)
	}
}

// logFailures writes one "captures not stored" line, when writes failed since the last one: how many, and the
// last error. Never a text, its size or any part of it.
func (w *Writer) logFailures() {
	w.mu.Lock()
	n, err := w.failing, w.failErr
	if w.failLine != nil {
		w.failLine.Stop() // nothing to stop when it is the timer that called
	}
	w.failing, w.failErr, w.failLine = 0, nil, nil
	w.mu.Unlock()
	if n > 0 {
		w.log.Warn("captures not stored", "count", n, "error", err)
	}
}

// write masks, cuts and seals both texts, the first time, and stores them, and reports whether a text was cut.
func (w *Writer) write(j *job) (truncated bool, err error) {
	if err := w.ctx.Err(); err != nil {
		return false, err // Close ran out of time: give up on the rest
	}
	if j.sealed[0] == nil {
		days := defaultDays
		if w.reg != nil {
			if snap, err := w.reg.Snapshot(j.c.Project); err == nil && snap != nil && snap.Settings.CaptureDays > 0 {
				days = snap.Settings.CaptureDays
			}
		}
		j.c.ExpiresAt = j.c.CreatedAt.AddDate(0, 0, days) // a Duration of days*24h overflows past 106,751 days
		for i, text := range [][]byte{j.c.Request, j.c.Response} {
			masked := []byte(redact.Text(string(text)))
			kept := cut(masked, w.o.MaxTextBytes)
			flag := byte(flagWhole)
			if j.cut[i] || len(kept) < len(masked) {
				flag, j.truncated = flagCut, true
			}
			plain := make([]byte, 0, 1+len(kept))
			plain = append(append(plain, flag), kept...)
			if j.sealed[i], err = w.box.Seal(plain, aad(j.c.Project, j.c.CallID, i)); err != nil {
				j.sealed = [2][]byte{}
				return false, err
			}
		}
		j.c.Request, j.c.Response = nil, nil // the store gets the sealed texts only
	}
	ctx, cancel := context.WithTimeout(w.ctx, writeTimeout)
	defer cancel()
	return j.truncated, w.st.PutCapture(ctx, j.c, j.sealed[0], j.sealed[1])
}

// aad binds a sealed text to its project, call and part (0 the request, 1 the response),
// so a sealed text copied to another call or part does not open.
func aad(project, callID string, part int) []byte {
	name := partRequest
	if part == 1 {
		name = partResponse
	}
	return []byte(project + "\x00" + callID + "\x00" + name)
}

// Read returns a stored capture of the project, opened: core.ErrNotFound when there is none
// (or it expired), ErrCannotOpen when it does not open, another error from the store as it came.
func (w *Writer) Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error) {
	// Postgres finds a UUID in any case, but the texts were sealed under the lower-case id bobr made.
	callID = strings.ToLower(callID)
	sealedReq, sealedResp, err := w.st.GetCapture(ctx, project, callID)
	if err != nil {
		return nil, nil, false, err
	}
	var texts [2][]byte
	for i, sealed := range [][]byte{sealedReq, sealedResp} {
		plain, err := w.box.Open(sealed, aad(project, callID, i))
		if err != nil || len(plain) == 0 || plain[0] > flagCut {
			return nil, nil, false, ErrCannotOpen
		}
		texts[i] = plain[1:]
		truncated = truncated || plain[0] == flagCut
	}
	return texts[0], texts[1], truncated, nil
}

// Flush waits until every capture accepted before it has been stored or given up on.
func (w *Writer) Flush(ctx context.Context) error {
	w.mu.Lock()
	target := w.stats.Accepted
	for w.stats.Written+w.stats.Failed < target {
		progress := w.progress
		w.mu.Unlock()
		select {
		case <-progress:
		case <-ctx.Done():
			return ctx.Err()
		}
		w.mu.Lock()
	}
	w.mu.Unlock()
	return nil
}

// Close stops taking captures, stores the queued ones, stops the sweeps and logs the failed writes the
// next "captures not stored" line would have counted. When ctx ends first, it gives up on the rest,
// counts them as failed and returns ctx.Err().
func (w *Writer) Close(ctx context.Context) error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.jobs)
	w.mu.Unlock()

	var err error
	select {
	case <-w.worker:
	case <-ctx.Done():
		err = ctx.Err()
		w.cancel() // ends the write in progress; the worker counts the rest as failed
		<-w.worker
	}
	w.cancel()
	<-w.sweeps
	w.logFailures() // the failures the next line would have counted
	return err
}

// Sweep deletes the captures that expired by the clock's now and returns how many.
func (w *Writer) Sweep(ctx context.Context) (int64, error) {
	n, err := w.st.DeleteExpiredCaptures(ctx, w.clock.Now())
	if n > 0 {
		w.mu.Lock()
		w.stats.Removed += n
		w.mu.Unlock()
		w.log.Info("captures removed", "count", n)
	}
	return n, err
}

// sweepLoop runs Sweep FirstSweep after New, then every SweepEvery, until Close.
func (w *Writer) sweepLoop() {
	defer close(w.sweeps)
	t := time.NewTimer(w.o.FirstSweep)
	defer t.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-t.C:
		}
		if _, err := w.Sweep(w.ctx); err != nil && w.ctx.Err() == nil {
			w.log.Warn("capture sweep failed", "error", err)
		}
		t.Reset(w.o.SweepEvery)
	}
}

// Stats returns the counts since New.
func (w *Writer) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}
