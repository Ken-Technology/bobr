// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package ledger writes call rows to the store off the call path. A row the
// store cannot take now goes to a local NDJSON spill file, which is written to
// the store later. A row the database refuses for what it holds (a number too
// large for its column) is moved to <spill file>.rejected for a person to read.
// Writers that share a spill file, in one process or several, take an flock on
// <spill file>.lock around each write to it and around the replay's rename.
package ledger

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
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

// Counts is the writer's five row counters.
type Counts struct {
	Recorded int64 `json:"recorded"` // every Record call
	Written  int64 `json:"written"`  // rows InsertCalls took, from the queue or from the spill file
	Spilled  int64 `json:"spilled"`  // rows appended to the spill file: the queue was full, the writer was closed, or a batch failed after its last retry
	Replayed int64 `json:"replayed"` // rows written from a spill file, one an earlier process left included
	Lost     int64 `json:"lost"`     // rows neither written nor spilled: the spill file could not be written
}

// Stats counts rows since New: every row in Counts, and each project's rows, by the row's Project, in Projects.
type Stats struct {
	Counts
	Projects map[string]Counts `json:"projects,omitempty"`
}

// plus is c and d added up.
func (c Counts) plus(d Counts) Counts {
	return Counts{Recorded: c.Recorded + d.Recorded, Written: c.Written + d.Written, Spilled: c.Spilled + d.Spilled,
		Replayed: c.Replayed + d.Replayed, Lost: c.Lost + d.Lost}
}

// add adds c to the totals and to project's counts.
func (s *Stats) add(project string, c Counts) {
	s.Counts = s.Counts.plus(c)
	if s.Projects == nil {
		s.Projects = map[string]Counts{}
	}
	s.Projects[project] = s.Projects[project].plus(c)
}

// perProject counts rows by project.
func perProject(rows []core.CallRow) map[string]int64 {
	n := map[string]int64{}
	for _, r := range rows {
		n[r.Project]++
	}
	return n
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

	mu         sync.Mutex
	closed     bool
	stats      Stats
	settled    int64         // recorded rows written from the queue, spilled or lost
	progress   chan struct{} // closed and replaced each time settled grows
	path       string        // the spill file; "" until the first spill when Options.SpillPath is ""
	tmpDir     string        // the folder made for the spill file when Options.SpillPath is ""
	file       *os.File      // the spill file, open for appending; nil when closed
	pending    bool          // the spill file may hold rows not replayed yet
	nextReplay time.Time     // after a failed replay, the next one waits until then
	rejected   int64         // rows moved to <path>.rejected, for the log
	spillNote  note
	lostNote   note
	rejectNote note
	replayNote note

	writeFile func(*os.File, []byte) (int, error) // writes to the spill file: (*os.File).Write, or a test's stand-in
}

// note rate-limits one log message.
type note struct {
	n    int64     // what was counted since the last line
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
		done: make(chan struct{}), ctx: ctx, cancel: cancel, progress: make(chan struct{}), path: o.SpillPath,
		writeFile: (*os.File).Write}
	go w.run()
	return w
}

// Record queues row and returns at once. When the queue is full, or after Close, the row is spilled.
func (w *Writer) Record(row core.CallRow) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stats.add(row.Project, Counts{Recorded: 1})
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
	s := w.stats
	s.Projects = maps.Clone(s.Projects)
	return s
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
			if len(batch) > 0 {
				w.write(batch)
				batch = nil
			} else if w.replayDue() {
				w.replay() // an idle writer still writes back what it spilled, once the store takes rows again
			}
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

// write stores one batch from the queue. The rows it could not store are spilled: those of a batch that
// still fails after the retries, and those the store refused alone (the replay moves them aside). After a
// good insert it replays the spill file, before the batch counts as settled.
func (w *Writer) write(batch []core.CallRow) {
	if len(batch) == 0 {
		return
	}
	refused, refusal, left, err := w.put(batch)
	if len(left) == 0 {
		err = refusal
	}
	unstored := append(refused, left...)
	stored := int64(len(batch) - len(unstored))
	w.mu.Lock()
	if len(unstored) > 0 {
		reason := "insert_failed"
		if w.ctx.Err() != nil {
			reason = "closed" // Close ran out of time and cut the insert off
		}
		w.spillLocked(unstored, reason, err)
	}
	w.mu.Unlock()
	if stored == 0 {
		return
	}
	if w.replayDue() {
		w.replay()
	}
	written := perProject(batch)
	for _, r := range unstored {
		written[r.Project]--
	}
	w.mu.Lock()
	for project, n := range written {
		if n > 0 {
			w.stats.add(project, Counts{Written: n})
		}
	}
	w.settled += stored
	w.signalLocked()
	w.mu.Unlock()
}

// put stores rows. When the store refuses the batch for what a row holds, it tries the rows one at a time,
// so one row the database cannot take never holds up the rows beside it. It returns the rows the store
// refused alone with the last refusal, and, when the store failed for another reason, the rows not stored
// with that error.
func (w *Writer) put(rows []core.CallRow) (refused []core.CallRow, refusal error, left []core.CallRow, err error) {
	if err = w.insert(rows); err == nil {
		return nil, nil, nil, nil
	}
	if !refusedRow(err) {
		return nil, nil, rows, err
	}
	if len(rows) == 1 {
		return rows, err, nil, nil
	}
	for i, row := range rows {
		switch err := w.insert([]core.CallRow{row}); {
		case err == nil:
		case refusedRow(err):
			refused, refusal = append(refused, row), err
		default:
			return refused, refusal, rows[i:], err
		}
	}
	return refused, refusal, nil, nil
}

// insert calls InsertCalls, retrying after each wait in Options.Backoff, each try with its own InsertTimeout.
// A batch the store refuses for what a row holds is not retried: every try would fail the same way.
func (w *Writer) insert(batch []core.CallRow) error {
	if len(batch) == 0 {
		return nil
	}
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(w.ctx, w.o.InsertTimeout)
		_, err := w.st.InsertCalls(ctx, batch)
		cancel()
		if err == nil || refusedRow(err) || attempt == len(w.o.Backoff) || w.ctx.Err() != nil {
			return err
		}
		select {
		case <-time.After(w.o.Backoff[attempt]):
		case <-w.ctx.Done():
		}
	}
}

// spillLocked appends recorded rows to the spill file. The caller holds w.mu.
// Rows the file cannot take are lost, and that logs at Error. A row that does not encode as JSON
// (a NaN or infinite number) is lost alone; the rows beside it are still spilled.
func (w *Writer) spillLocked(rows []core.CallRow, reason string, cause error) {
	var buf bytes.Buffer
	var lost int64
	var lostErr error
	spilledBy, lostBy := map[string]int64{}, map[string]int64{} // by project
	for _, row := range rows {
		line, err := json.Marshal(row)
		if err != nil {
			lost, lostErr = lost+1, err
			lostBy[row.Project]++
			continue
		}
		buf.Write(append(line, '\n')) // one line per row
		spilledBy[row.Project]++
	}
	spilled := int64(len(rows)) - lost
	if spilled > 0 {
		if err := w.appendLocked(buf.Bytes()); err != nil {
			spilled, lost, lostErr = 0, int64(len(rows)), err
			spilledBy, lostBy = nil, perProject(rows)
		}
	}
	w.settled += int64(len(rows))
	for project, n := range spilledBy {
		w.stats.add(project, Counts{Spilled: n})
	}
	for project, n := range lostBy {
		w.stats.add(project, Counts{Lost: n})
	}
	if spilled > 0 {
		w.pending = true
		attrs := []any{"total", w.stats.Spilled, "reason", reason}
		if cause != nil {
			attrs = append(attrs, "error", errText(cause))
		}
		w.noteLocked(&w.spillNote, slog.LevelWarn, "ledger rows spilled", "rows", spilled, attrs...)
	}
	if lost > 0 {
		w.noteLocked(&w.lostNote, slog.LevelError, "ledger rows lost", "rows", lost,
			"total", w.stats.Lost, "reason", reason, "error", errText(lostErr))
	}
	w.signalLocked()
}

// appendLocked appends b to the spill file. It holds <path>.lock while it writes, so another writer's
// replay never renames the file mid-write, and it writes to the file at the path: when another writer
// renamed the open one for its replay, it opens the path again. A write that fails is cut back off, so no
// half line is left to swallow the next row, and the file is closed, for the next spill to open again.
func (w *Writer) appendLocked(b []byte) error {
	if err := w.pathLocked(); err != nil {
		return err
	}
	unlock, err := lockFile(w.path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if w.file != nil && !sameFile(w.file, w.path) {
		_ = w.file.Close()
		w.file = nil
	}
	if err := w.openLocked(); err != nil {
		return err
	}
	fi, err := w.file.Stat()
	if err != nil {
		return err
	}
	if _, err := w.writeFile(w.file, b); err != nil {
		_ = w.file.Truncate(fi.Size())
		_ = w.file.Close()
		w.file = nil
		return err
	}
	return nil
}

// sameFile reports whether f is the file at path.
func sameFile(f *os.File, path string) bool {
	a, err := f.Stat()
	if err != nil {
		return false
	}
	b, err := os.Stat(path)
	return err == nil && os.SameFile(a, b)
}

// pathLocked sets the spill file's path, to a file in a temporary folder when no path was given, and
// makes its folder, only this user's, when it is missing.
func (w *Writer) pathLocked() error {
	if w.path == "" {
		if w.closed {
			// Nothing would replay or remove a temporary folder made after Close.
			return errors.New("the writer is closed and has no spill file")
		}
		dir, err := os.MkdirTemp("", "bobr-ledger-")
		if err != nil {
			return err
		}
		w.tmpDir, w.path = dir, filepath.Join(dir, "spill.ndjson")
	}
	return os.MkdirAll(filepath.Dir(w.path), 0o700)
}

// openLocked opens the spill file for appending, after pathLocked. A file that ends in a half line (a
// crash cut a write short) gets a newline first, so the next row starts a line of its own and only the
// half line is skipped on replay.
func (w *Writer) openLocked() error {
	if w.file != nil {
		return nil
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

// replayDue reports whether the spill file may hold rows, and no failed replay asks to wait.
func (w *Writer) replayDue() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pending && !time.Now().Before(w.nextReplay)
}

// replay writes the spill file to the store. It runs in the writer's goroutine only. The file is
// renamed to <path>.replay first, so rows spilled meanwhile start a new file; the .replay file is
// removed once every row in it is stored or moved aside, and kept for the next try when an insert
// fails. A .replay file an earlier try kept goes first, then the spill file itself. After a failure
// the next replay waits for the longest backoff, at least FlushInterval.
//
// The rename and the open of the .replay file hold <path>.lock, which every spill write holds too, so
// a writer in another process that shares the path never writes to a file once it is renamed: it opens
// the path again. Reading the renamed file needs no lock, and the inserts hold none, so a spill in
// another process never waits for them.
func (w *Writer) replay() {
	for {
		w.mu.Lock()
		base := w.path
		src := base + ".replay"
		err := fs.ErrNotExist
		leftover := false
		var f *os.File
		if base != "" {
			var unlock func()
			if unlock, err = lockFile(base + ".lock"); err == nil {
				if _, err = os.Stat(src); err == nil {
					leftover = true
				} else if errors.Is(err, fs.ErrNotExist) {
					if w.file != nil {
						_ = w.file.Close()
						w.file = nil
					}
					err = os.Rename(base, src)
				}
				if err == nil {
					f, err = os.Open(src)
				}
				unlock()
			}
		}
		w.pending = false
		w.mu.Unlock()
		if errors.Is(err, fs.ErrNotExist) {
			return // nothing to replay
		}
		var n map[string]int64
		if err == nil {
			n, err = w.replayFile(base, f)
		}
		w.mu.Lock()
		if err != nil {
			w.pending = true
			wait := w.o.FlushInterval
			for _, b := range w.o.Backoff {
				wait = max(wait, b)
			}
			w.nextReplay = time.Now().Add(wait)
			w.noteLocked(&w.replayNote, slog.LevelWarn, "ledger spill not replayed", "tries", 1, "error", errText(err))
			w.mu.Unlock()
			return
		}
		var rows int64
		for project, k := range n {
			if k > 0 {
				w.stats.add(project, Counts{Replayed: k, Written: k})
				rows += k
			}
		}
		w.mu.Unlock()
		w.log.Info("ledger spill replayed", "rows", rows)
		if !leftover {
			return // rows spilled since the rename wait for the next good insert or idle tick
		}
	}
}

// replayFile inserts the rows of f, <base>.replay open for reading, in batches, and removes the file
// when all are stored, and returns how many rows it stored, by project. A row the store refuses alone is
// moved to <base>.rejected, so it never holds up the rows behind it.
func (w *Writer) replayFile(base string, f *os.File) (map[string]int64, error) {
	src := base + ".replay"
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 64<<20)
	n := map[string]int64{} // rows stored, by project
	var batch []core.CallRow
	store := func() error {
		refused, refusal, left, err := w.put(batch)
		if len(left) > 0 {
			return err
		}
		if len(refused) > 0 {
			if err := w.reject(base+".rejected", refused, refusal); err != nil {
				return err
			}
		}
		for _, r := range batch {
			n[r.Project]++
		}
		for _, r := range refused {
			n[r.Project]--
		}
		batch = nil
		return nil
	}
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
			if err := store(); err != nil {
				return nil, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := store(); err != nil {
		return nil, err
	}
	// Under the lock, and only the file read here: a writer that shares the path may have replayed the
	// same leftover and removed it, and another may have renamed a newer spill file to this name since.
	unlock, err := lockFile(base + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if sameFile(f, src) {
		if err := os.Remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return n, nil
}

// reject appends rows the store refused alone to path, for a person to read, and logs it at Error.
// Nothing replays that file.
func (w *Writer) reject(path string, rows []core.CallRow, refusal error) error {
	var buf bytes.Buffer
	for _, row := range rows {
		line, err := json.Marshal(row)
		if err != nil {
			return err
		}
		buf.Write(append(line, '\n'))
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rejected += int64(len(rows))
	w.noteLocked(&w.rejectNote, slog.LevelError, "ledger rows rejected", "rows", int64(len(rows)),
		"total", w.rejected, "file", path, "error", errText(refusal))
	return nil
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
	// Under the lock: a writer that shares the path may be about to write to the file.
	if unlock, err := lockFile(w.path + ".lock"); err == nil {
		if fi, err := os.Stat(w.path); err == nil && fi.Size() == 0 {
			_ = os.Remove(w.path)
		}
		unlock()
	}
	if w.tmpDir != "" {
		// The folder is this writer's alone, so no other writer can be holding its lock file.
		_ = os.Remove(w.path + ".lock")
		if os.Remove(w.tmpDir) == nil { // fails, and keeps the folder, while it still holds a file
			w.tmpDir, w.path = "", "" // a row spilled after Close makes a new folder
		}
	}
}

// noteLocked adds n to what one log message counts and logs it at most once per WarnEvery, with the count
// since the last line under the key counted, then attrs. Never row content: attrs hold counts, reasons,
// paths and errText.
func (w *Writer) noteLocked(nt *note, level slog.Level, msg, counted string, n int64, attrs ...any) {
	nt.n += n
	if now := time.Now(); now.Sub(nt.last) >= w.o.WarnEvery {
		w.log.Log(context.Background(), level, msg, append([]any{counted, nt.n}, attrs...)...)
		nt.n, nt.last = 0, now
	}
}

// refusedRow reports whether err is the database refusing what a row holds (SQLSTATE class 22, a data
// exception such as a number too large for its column, or 23, a constraint), which the same row hits on
// every try, rather than a database that is down, slow or busy.
func refusedRow(err error) bool {
	code := sqlState(err)
	return strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23")
}

// sqlState is the SQLSTATE code of a database error, "" for any other error.
func sqlState(err error) string {
	var e interface{ SQLState() string }
	if errors.As(err, &e) {
		return e.SQLState()
	}
	return ""
}

// errText is err for a log line. A refusal is its SQLSTATE only: the database's message may quote a value
// from the row.
func errText(err error) string {
	if refusedRow(err) {
		return "the database refused a row, SQLSTATE " + sqlState(err)
	}
	return err.Error()
}

// signalLocked wakes every Flush waiting on progress.
func (w *Writer) signalLocked() {
	close(w.progress)
	w.progress = make(chan struct{})
}
