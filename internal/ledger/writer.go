// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package ledger writes call rows to the store off the call path. A row the
// store cannot take now goes to a local NDJSON spill file, which is written to
// the store later.
package ledger

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Options tune a Writer. A zero field takes its default.
type Options struct {
	QueueSize     int             // rows waiting in memory; default 10000
	BatchSize     int             // rows per InsertCalls; default 500
	FlushInterval time.Duration   // the longest a row waits for its batch to fill; default 200ms
	InsertTimeout time.Duration   // each InsertCalls attempt; default 10s
	Backoff       []time.Duration // the waits before each retry of a failed batch; nil means 250ms, 1s, 4s
	WarnEvery     time.Duration   // at most one "rows spilled" and one "rows lost" line per period; default 10s
	SpillPath     string          // the NDJSON file for rows the store cannot take now; "" means a file in a temporary folder made on the first spill
}

// Stats counts rows since New.
type Stats struct {
	Recorded int64 `json:"recorded"` // every Record call
	Written  int64 `json:"written"`  // rows InsertCalls took, from the queue or from the spill file
	Spilled  int64 `json:"spilled"`  // rows appended to the spill file: the queue was full, the writer was closed, or a batch failed after its last retry
	Replayed int64 `json:"replayed"` // rows written from a spill file, one an earlier process left included
	Lost     int64 `json:"lost"`     // rows neither written nor spilled: the spill file could not be written
}

// Writer is a core.Ledger that queues rows in memory and writes them in batches from one goroutine.
type Writer struct {
	st     core.Store
	log    *slog.Logger
	o      Options
	rows   chan core.CallRow
	kick   chan struct{} // Flush asks the goroutine to write what it holds now
	done   chan struct{} // closed when the goroutine has returned
	ctx    context.Context
	cancel context.CancelFunc
	logged sync.Once

	mu        sync.Mutex
	closed    bool
	stats     Stats
	settled   int64         // recorded rows written from the queue, spilled or lost
	progress  chan struct{} // closed and replaced each time settled grows
	path      string        // the spill file; "" until the first spill when Options.SpillPath is ""
	tmpDir    string        // the folder made for the spill file when Options.SpillPath is ""
	file      *os.File      // the spill file, open for appending; nil when closed
	pending   bool          // the spill file may hold rows not replayed yet
	spillNote note
	lostNote  note
}

// note rate-limits one log message.
type note struct {
	rows int64     // rows since the last line
	last time.Time // when the last line was logged
}

var _ core.Ledger = (*Writer)(nil)

// New starts the writer's goroutine, which first replays the spill file. Close stops it.
func New(st core.Store, log *slog.Logger, o Options) *Writer {
	if o.QueueSize <= 0 {
		o.QueueSize = 10000
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = 200 * time.Millisecond
	}
	if o.InsertTimeout <= 0 {
		o.InsertTimeout = 10 * time.Second
	}
	if o.Backoff == nil {
		o.Backoff = []time.Duration{250 * time.Millisecond, time.Second, 4 * time.Second}
	}
	if o.WarnEvery <= 0 {
		o.WarnEvery = 10 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Writer{st: st, log: log, o: o, rows: make(chan core.CallRow, o.QueueSize), kick: make(chan struct{}, 1),
		done: make(chan struct{}), ctx: ctx, cancel: cancel, progress: make(chan struct{}), path: o.SpillPath}
	go w.run()
	return w
}

// Record queues row and returns at once. When the queue is full, or after Close, the row is spilled.
func (w *Writer) Record(row core.CallRow) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stats.Recorded++
	reason := "closed"
	if !w.closed {
		select {
		case w.rows <- row:
			return
		default:
			reason = "queue_full"
		}
	}
	w.spillLocked([]core.CallRow{row}, reason, nil)
	if w.closed && w.file != nil {
		// Close may have closed the file already; nothing would close it again.
		_ = w.file.Close()
		w.file = nil
	}
}

// Flush waits until every row recorded before it has been written, spilled or lost.
func (w *Writer) Flush(ctx context.Context) error {
	w.mu.Lock()
	target := w.stats.Recorded
	w.mu.Unlock()
	select {
	case w.kick <- struct{}{}:
	default: // a kick is already waiting
	}
	for {
		w.mu.Lock()
		settled, progress := w.settled >= target, w.progress
		w.mu.Unlock()
		if settled {
			return nil
		}
		select {
		case <-progress:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Close stops taking rows, writes every queued row and stops the goroutine. When ctx ends first,
// it spills the rows left and returns ctx.Err().
func (w *Writer) Close(ctx context.Context) error {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.rows)
	}
	w.mu.Unlock()
	var err error
	select {
	case <-w.done:
	case <-ctx.Done():
		w.cancel() // the insert in progress ends; the goroutine spills what is left
		<-w.done
		err = ctx.Err()
	}
	w.cancel()
	w.logged.Do(func() {
		w.mu.Lock()
		w.closeFileLocked()
		s := w.stats
		w.mu.Unlock()
		w.log.Info("ledger closed", "recorded", s.Recorded, "written", s.Written, "spilled", s.Spilled,
			"replayed", s.Replayed, "lost", s.Lost)
	})
	return err
}

// Stats returns the counters.
func (w *Writer) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

func (w *Writer) run() {
	defer close(w.done)
	w.replay()
	tick := time.NewTicker(w.o.FlushInterval)
	defer tick.Stop()
	var batch []core.CallRow
	add := func(row core.CallRow) {
		if batch = append(batch, row); len(batch) >= w.o.BatchSize {
			w.write(batch)
			batch = nil
		}
	}
	for {
		select {
		case row, ok := <-w.rows:
			if !ok {
				w.write(batch)
				return
			}
			add(row)
		case <-tick.C:
			w.write(batch)
			batch = nil
		case <-w.kick:
			for more := true; more; {
				select {
				case row, ok := <-w.rows:
					if !ok {
						more = false // closed: the next turn of the loop sees it and returns
					} else {
						add(row)
					}
				default:
					more = false
				}
			}
			w.write(batch)
			batch = nil
		}
	}
}

// write stores one batch from the queue. A batch that still fails after the retries is spilled.
// After a good insert it replays the spill file, before the batch counts as settled.
func (w *Writer) write(batch []core.CallRow) {
	if len(batch) == 0 {
		return
	}
	err := w.insert(batch)
	w.mu.Lock()
	if err != nil {
		reason := "insert_failed"
		if w.ctx.Err() != nil {
			reason = "closed" // Close ran out of time and cut the insert off
		}
		w.spillLocked(batch, reason, err)
		w.mu.Unlock()
		return
	}
	pending := w.pending
	w.mu.Unlock()
	if pending {
		w.replay()
	}
	w.mu.Lock()
	w.stats.Written += int64(len(batch))
	w.settled += int64(len(batch))
	w.signalLocked()
	w.mu.Unlock()
}

// insert calls InsertCalls, retrying after each wait in Options.Backoff, each try with its own InsertTimeout.
func (w *Writer) insert(batch []core.CallRow) error {
	if len(batch) == 0 {
		return nil
	}
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(w.ctx, w.o.InsertTimeout)
		_, err := w.st.InsertCalls(ctx, batch)
		cancel()
		if err == nil || attempt == len(w.o.Backoff) || w.ctx.Err() != nil {
			return err
		}
		select {
		case <-time.After(w.o.Backoff[attempt]):
		case <-w.ctx.Done():
		}
	}
}

// spillLocked appends recorded rows to the spill file. The caller holds w.mu.
// Rows the file cannot take are lost, and that logs at Error.
func (w *Writer) spillLocked(rows []core.CallRow, reason string, cause error) {
	var buf bytes.Buffer
	err := w.openLocked()
	enc := json.NewEncoder(&buf)
	for _, row := range rows {
		if err == nil {
			err = enc.Encode(row) // one line per row
		}
	}
	if err == nil {
		_, err = w.file.Write(buf.Bytes())
	}
	w.settled += int64(len(rows))
	if err != nil {
		w.stats.Lost += int64(len(rows))
		w.noteLocked(&w.lostNote, slog.LevelError, "ledger rows lost", len(rows), w.stats.Lost, reason, err)
	} else {
		w.stats.Spilled += int64(len(rows))
		w.pending = true
		w.noteLocked(&w.spillNote, slog.LevelWarn, "ledger rows spilled", len(rows), w.stats.Spilled, reason, cause)
	}
	w.signalLocked()
}

// openLocked opens the spill file for appending, making the temporary folder first when no path was given.
// A file that ends in a half line (a crash cut a write short) gets a newline first, so the next row starts
// a line of its own and only the half line is skipped on replay.
func (w *Writer) openLocked() error {
	if w.file != nil {
		return nil
	}
	if w.path == "" {
		dir, err := os.MkdirTemp("", "bobr-ledger-")
		if err != nil {
			return err
		}
		w.tmpDir, w.path = dir, filepath.Join(dir, "spill.ndjson")
	}
	f, err := os.OpenFile(w.path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			_, _ = f.Write([]byte{'\n'})
		}
	}
	w.file = f
	return nil
}

// replay writes the spill file to the store. It runs in the writer's goroutine only. The file is
// renamed to <path>.replay first, so rows spilled meanwhile start a new file; the .replay file is
// removed once every row in it is stored, and kept for the next try when an insert fails. A .replay
// file an earlier try kept goes first, then the spill file itself.
func (w *Writer) replay() {
	for {
		w.mu.Lock()
		src := w.path + ".replay"
		err := fs.ErrNotExist
		leftover := false
		if w.path != "" {
			if _, err = os.Stat(src); err == nil {
				leftover = true
			} else if errors.Is(err, fs.ErrNotExist) {
				if w.file != nil {
					_ = w.file.Close()
					w.file = nil
				}
				err = os.Rename(w.path, src)
			}
		}
		w.pending = false
		w.mu.Unlock()
		if errors.Is(err, fs.ErrNotExist) {
			return // nothing to replay
		}
		var n int64
		if err == nil {
			n, err = w.replayFile(src)
		}
		w.mu.Lock()
		if err != nil {
			w.pending = true
			w.mu.Unlock()
			w.log.Warn("ledger spill not replayed", "error", err.Error())
			return
		}
		w.stats.Replayed += n
		w.stats.Written += n
		w.mu.Unlock()
		w.log.Info("ledger spill replayed", "rows", n)
		if !leftover {
			return // rows spilled since the rename wait for the next good insert
		}
	}
}

// replayFile inserts the rows of src in batches and removes it when all are stored.
func (w *Writer) replayFile(src string) (int64, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 64<<20)
	var n int64
	var batch []core.CallRow
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var row core.CallRow
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			w.log.Warn("ledger spill line skipped", "error", err.Error())
			continue
		}
		if batch = append(batch, row); len(batch) == w.o.BatchSize {
			if err := w.insert(batch); err != nil {
				return 0, err
			}
			n, batch = n+int64(len(batch)), nil
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	if err := w.insert(batch); err != nil {
		return 0, err
	}
	return n + int64(len(batch)), os.Remove(src)
}

// closeFileLocked closes the spill file, removes it when it is empty, and removes the folder
// made for it when nothing is left in it.
func (w *Writer) closeFileLocked() {
	if w.file != nil {
		_ = w.file.Sync()
		_ = w.file.Close()
		w.file = nil
	}
	if w.path == "" {
		return
	}
	if fi, err := os.Stat(w.path); err == nil && fi.Size() == 0 {
		_ = os.Remove(w.path)
	}
	if w.tmpDir != "" && os.Remove(w.tmpDir) == nil { // fails, and keeps the folder, while it still holds a file
		w.tmpDir, w.path = "", "" // a row spilled after Close makes a new folder
	}
}

// noteLocked counts rows for one log message and logs it at most once per WarnEvery. Never row content.
func (w *Writer) noteLocked(nt *note, level slog.Level, msg string, rows int, total int64, reason string, err error) {
	nt.rows += int64(rows)
	if now := time.Now(); now.Sub(nt.last) >= w.o.WarnEvery {
		attrs := []any{"rows", nt.rows, "total", total, "reason", reason}
		if err != nil {
			attrs = append(attrs, "error", err.Error())
		}
		w.log.Log(context.Background(), level, msg, attrs...)
		nt.rows, nt.last = 0, now
	}
}

// signalLocked wakes every Flush waiting on progress.
func (w *Writer) signalLocked() {
	close(w.progress)
	w.progress = make(chan struct{})
}
