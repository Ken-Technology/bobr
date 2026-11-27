// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// spillStore is a core.Store whose InsertCalls keeps the rows it takes, fails while fail is set, and
// blocks until its context ends while hold is set.
type spillStore struct {
	core.Store
	mu     sync.Mutex
	stored map[string]int // row id: times stored
	fail   bool
	hold   bool
}

func newSpillStore() *spillStore { return &spillStore{stored: map[string]int{}} }

func (s *spillStore) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	s.mu.Lock()
	hold, fail := s.hold, s.fail
	s.mu.Unlock()
	if hold {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if fail {
		return 0, errors.New("the database is down")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rows {
		s.stored[r.ID]++
	}
	return int64(len(rows)), nil
}

func (s *spillStore) set(fail, hold bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail, s.hold = fail, hold
}

func (s *spillStore) count(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stored[id]
}

func (s *spillStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.stored)
}

func spillRow(i int) core.CallRow {
	return core.CallRow{ID: core.NewID(), CallID: core.NewID(), Attempt: 1, Project: "demo", Operation: fmt.Sprintf("op.%d", i),
		Status: "ok", StartedAt: time.Now().UTC()}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 10 seconds: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func closeNow(t *testing.T, w *Writer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = w.Close(ctx)
}

// TestFailedSpillWriteLeavesNoHalfLine: a spill write that fails halfway is cut back off, so the rows
// spilled after it are whole lines that all replay.
func TestFailedSpillWriteLeavesNoHalfLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spill.ndjson")
	st := newSpillStore()
	st.set(true, false) // every insert fails: every batch spills
	// No idle tick: a replay would move the file while the test measures it. Flush writes each batch.
	w := New(st, slog.New(slog.DiscardHandler), Options{SpillPath: path, Backoff: []time.Duration{}, FlushInterval: time.Hour})
	defer closeNow(t, w)
	ctx := context.Background()

	first := spillRow(1)
	w.Record(first)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	// The disk fills halfway through the next spill.
	w.mu.Lock()
	w.writeFile = func(f *os.File, b []byte) (int, error) {
		n, _ := f.Write(b[:len(b)/2])
		return n, errors.New("no space left on device")
	}
	w.mu.Unlock()
	w.Record(spillRow(2))
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() {
		t.Fatalf("the spill file is %d bytes after the failed write, want %d as before it", after.Size(), before.Size())
	}
	if s := w.Stats(); s.Lost != 1 || s.Spilled != 1 {
		t.Fatalf("stats %+v, want 1 spilled and 1 lost", s)
	}

	// The disk has room again: the next rows spill whole, then every spilled row replays.
	w.mu.Lock()
	w.writeFile = (*os.File).Write
	w.mu.Unlock()
	later := []core.CallRow{spillRow(3), spillRow(4)}
	for _, r := range later {
		w.Record(r)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	st.set(false, false)
	w.Record(spillRow(5)) // a good insert replays the spill file
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	for _, r := range append([]core.CallRow{first}, later...) {
		if st.count(r.ID) != 1 {
			t.Fatalf("spilled row %s stored %d times, want 1", r.Operation, st.count(r.ID))
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the spill file is still there after its replay: %v", err)
	}
}

// TestSpillWaitsForTheLock: a spill waits while another writer holds <spill file>.lock, as another
// process's replay does around its rename, then appends its row once the lock is free.
func TestSpillWaitsForTheLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no flock here: lock_other.go takes no lock")
	}
	path := filepath.Join(t.TempDir(), "spill.ndjson")
	st := newSpillStore()
	st.set(false, true) // the insert never answers
	w := New(st, slog.New(slog.DiscardHandler), Options{SpillPath: path, QueueSize: 1, BatchSize: 1,
		InsertTimeout: time.Minute, Backoff: []time.Duration{}, FlushInterval: time.Hour})
	defer closeNow(t, w)

	// One row in the insert that never answers, one in the queue: the queue is full. The goroutine took
	// the first row after its start-up replay, so it holds no lock now.
	w.Record(spillRow(1))
	waitUntil(t, "the first row taken into the insert", func() bool { return len(w.rows) == 0 })
	w.Record(spillRow(2))

	unlock, err := lockFile(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(unlock) }
	defer release()
	row := spillRow(3)
	recorded := make(chan struct{})
	go func() { defer close(recorded); w.Record(row) }()
	select {
	case <-recorded:
		t.Fatal("the row spilled while another writer held the lock")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the spill file was written while another writer held the lock: %v", err)
	}

	release()
	select {
	case <-recorded:
	case <-time.After(10 * time.Second):
		t.Fatal("the row did not spill within 10 seconds of the lock being free")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(b); strings.Count(got, "\n") != 1 || !strings.Contains(got, row.ID) {
		t.Fatalf("the spill file holds %q, want the third row alone", got)
	}
}

// TestTwoWritersShareASpillFile: one writer spills while another, on the same path (as a second process
// would), replays the file again and again; no row is lost.
func TestTwoWritersShareASpillFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spill.ndjson")
	log := slog.New(slog.DiscardHandler)

	// a's store never answers, and its queue holds one row: every row from the third on spills at once,
	// through the spill file a keeps open.
	stA := newSpillStore()
	stA.set(false, true)
	a := New(stA, log, Options{SpillPath: path, QueueSize: 1, InsertTimeout: time.Minute, Backoff: []time.Duration{}})
	stB := newSpillStore()
	b := New(stB, log, Options{SpillPath: path, FlushInterval: time.Millisecond})
	defer closeNow(t, b)

	const n = 3000
	ids := make([]string, n)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range n {
			r := spillRow(i)
			ids[i] = r.ID
			a.Record(r)
			if i%50 == 0 {
				time.Sleep(time.Millisecond) // let b's replays land between spills
			}
		}
	}()
	// b replays whenever its goroutine is idle, as if it had spilled itself.
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		b.mu.Lock()
		b.pending = true
		b.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	closeNow(t, a) // its two rows in flight spill too
	if s := a.Stats(); s.Lost != 0 {
		t.Fatalf("a lost %d rows", s.Lost)
	}
	waitUntil(t, "every row stored through b", func() bool {
		b.mu.Lock()
		b.pending = true
		b.mu.Unlock()
		return stB.len() >= n
	})
	for i, id := range ids {
		if c := stB.count(id); c != 1 {
			t.Fatalf("row %d stored %d times, want 1", i, c)
		}
	}
}
