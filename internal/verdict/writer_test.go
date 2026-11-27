// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package verdict_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// memStore is a core.VerdictStore in memory. InsertVerdicts waits for gate to close when gate is set (or for its
// context), signals entered when it is set, and fails with err when it is set.
type memStore struct {
	mu      sync.Mutex
	rows    []core.VerdictRow
	sizes   []int // the rows of each InsertVerdicts that stored
	gate    chan struct{}
	entered chan struct{}
	err     error

	sweptAt  time.Time
	swept    int64
	sweepErr error
}

func (s *memStore) set(gate, entered chan struct{}, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gate, s.entered, s.err = gate, entered, err
}

func (s *memStore) InsertVerdicts(ctx context.Context, rows []core.VerdictRow) error {
	s.mu.Lock()
	gate, entered, err := s.gate, s.entered, s.err
	s.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, rows...)
	s.sizes = append(s.sizes, len(rows))
	return nil
}

func (s *memStore) stored() []core.VerdictRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]core.VerdictRow(nil), s.rows...)
}

func (s *memStore) ListVerdicts(context.Context, string, string) ([]core.VerdictRow, error) {
	return nil, nil
}

func (s *memStore) SweepVerdicts(_ context.Context, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweptAt = now
	return s.swept, s.sweepErr
}

func (s *memStore) ListVerdictDaily(context.Context, core.VerdictFilter) ([]core.VerdictDaily, error) {
	return nil, nil
}

// fakeRegistry answers a snapshot with verdict_days for each project it has, and an error for any other.
type fakeRegistry map[string]int

func (r fakeRegistry) Snapshot(project string) (*core.Snapshot, error) {
	days, ok := r[project]
	if !ok {
		return nil, errors.New("no such project")
	}
	return &core.Snapshot{Project: project, Settings: core.SettingsSpec{VerdictDays: days}}, nil
}

// testClock is a core.Clock the test moves.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// logLines is a slog.Handler that keeps each record's level and message.
type logLines struct {
	mu    sync.Mutex
	lines []logLine
}

type logLine struct {
	level slog.Level
	msg   string
}

func (h *logLines) Enabled(context.Context, slog.Level) bool { return true }
func (h *logLines) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *logLines) WithGroup(string) slog.Handler            { return h }
func (h *logLines) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, logLine{r.Level, r.Message})
	return nil
}

// with returns the lines whose message holds s.
func (h *logLines) with(s string) []logLine {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []logLine
	for _, l := range h.lines {
		if strings.Contains(l.msg, s) {
			out = append(out, l)
		}
	}
	return out
}

func (h *logLines) all() []logLine {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]logLine(nil), h.lines...)
}

// waitFor polls cond every 5 ms for up to 5 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func f64(f float64) *float64 { return &f }

// batch is a batch of call fake-call in project p with n boolean rows, created at at.
func batch(project string, n int, at time.Time) core.VerdictBatch {
	b := core.VerdictBatch{CallID: core.NewID(), Project: project, Operation: "lead.fit", Vendor: "fake-w1",
		VendorModel: "judge-1", At: at}
	for i := range n {
		b.Rows = append(b.Rows, core.VerdictRow{ItemID: "c" + string(rune('1'+i)), QuestionID: "b2b", Kind: core.EvalBoolean, ValueNum: f64(1)})
	}
	return b
}

var discard = slog.New(slog.DiscardHandler)

func closeWriter(t *testing.T, w *verdict.Writer) {
	t.Cleanup(func() { _ = w.Close(context.Background()) })
}

func TestVerdictWriterFills(t *testing.T) {
	st := &memStore{}
	clock := &testClock{now: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}
	w := verdict.New(st, fakeRegistry{"p7": 7, "p0": 0}, clock, discard, verdict.Options{})
	closeWriter(t, w)
	at := time.Date(2026, 11, 20, 23, 30, 0, 0, time.FixedZone("UTC-5", -5*3600))

	b7 := batch("p7", 2, at)
	b7.Source = core.ProbabilityStated
	b7.Rows[1].Source = core.ProbabilityVendor // a row's own source wins
	b0 := batch("p0", 1, time.Time{})          // no At: the clock's now
	bErr := batch("p-unknown", 1, at)          // the snapshot fails: 30 days
	for _, b := range []core.VerdictBatch{b7, b0, bErr} {
		w.Add(b)
	}
	waitFor(t, "4 rows written", func() bool { return w.Stats().Written == 4 })

	rows := st.stored()
	if len(rows) != 4 {
		t.Fatalf("rows %+v", rows)
	}
	for i, b := range []core.VerdictBatch{b7, b7, b0, bErr} {
		r := rows[i]
		if r.CallID != b.CallID || r.Project != b.Project || r.Operation != "lead.fit" || r.Vendor != "fake-w1" || r.VendorModel != "judge-1" {
			t.Errorf("row %d: call fields %+v", i, r)
		}
	}
	day := 24 * time.Hour
	for i, want := range []struct {
		created time.Time
		keep    time.Duration
		source  string
	}{
		{at.UTC(), 7 * day, core.ProbabilityStated},
		{at.UTC(), 7 * day, core.ProbabilityVendor},
		{clock.Now(), 30 * day, core.ProbabilityVendor}, // no source on the row or the batch: vendor
		{at.UTC(), 30 * day, core.ProbabilityVendor},
	} {
		r := rows[i]
		if !r.CreatedAt.Equal(want.created) || r.CreatedAt.Location() != time.UTC || r.ExpiresAt.Sub(r.CreatedAt) != want.keep ||
			r.Source != want.source {
			t.Errorf("row %d: created %v expires %v source %q, want %v + %v, %q", i, r.CreatedAt, r.ExpiresAt, r.Source,
				want.created, want.keep, want.source)
		}
	}
	if s := w.Stats(); s.Accepted != 4 || s.Written != 4 || s.Dropped != 0 || s.Failed != 0 {
		t.Errorf("stats %+v", s)
	}
}

func TestVerdictWriterNeverBlocks(t *testing.T) {
	gate := make(chan struct{})
	st := &memStore{gate: gate}
	w := verdict.New(st, nil, &testClock{now: time.Now()}, discard, verdict.Options{QueueSize: 10, BatchSize: 3})
	closeWriter(t, w)

	// The store holds every write; Add still returns at once. Rows being written count toward the queue.
	var want []string
	for range 5 {
		b := batch("p", 2, time.Now())
		w.Add(b)
		want = append(want, b.CallID, b.CallID)
	}
	w.Add(batch("p", 3, time.Now())) // no room: dropped whole
	if s := w.Stats(); s.Accepted != 10 || s.Dropped != 3 {
		t.Fatalf("stats while the store blocks: %+v", s)
	}

	close(gate)
	waitFor(t, "10 rows written", func() bool { return w.Stats().Written == 10 })
	rows := st.stored()
	for i, r := range rows {
		if r.CallID != want[i] {
			t.Fatalf("row %d is call %s, want %s: the writer keeps order", i, r.CallID, want[i])
		}
	}
	st.mu.Lock()
	for _, n := range st.sizes {
		if n > 3 {
			t.Errorf("an InsertVerdicts got %d rows, more than BatchSize", n)
		}
	}
	st.mu.Unlock()

	// The queue has room again.
	w.Add(batch("p", 3, time.Now()))
	waitFor(t, "13 rows written", func() bool { return w.Stats().Written == 13 })
}

func TestVerdictWriterWarnings(t *testing.T) {
	st := &memStore{}
	logs := &logLines{}
	clock := &testClock{now: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}
	// A queue of one row: a batch of two never fits. FlushEvery is long, so a round runs only when Add queues rows.
	w := verdict.New(st, nil, clock, slog.New(logs), verdict.Options{QueueSize: 1, FlushEvery: time.Hour})
	closeWriter(t, w)
	big := func() core.VerdictBatch { return batch("p", 2, clock.Now()) }
	small := func() core.VerdictBatch { return batch("p", 1, clock.Now()) }
	dropped := func() []logLine { return logs.with("the queue was full") }

	// Two dropped batches within a minute: one Warning with the summed count.
	w.Add(big())
	w.Add(big())
	w.Add(small()) // starts a round
	waitFor(t, "the first drop line", func() bool { return len(dropped()) == 1 })
	if l := dropped()[0]; l.msg != "verdicts: the queue was full; dropped 4 verdicts" || l.level != slog.LevelWarn {
		t.Fatalf("drop line %+v", l)
	}

	// Another drop within the minute: no line yet.
	w.Add(big())
	waitFor(t, "the queue to empty", func() bool { return w.Stats().Written == 1 })
	w.Add(small())
	waitFor(t, "row 2 written", func() bool { return w.Stats().Written == 2 })
	// The next round's write starts after this round's Warnings: once it is in the store, they are done.
	entered, gate := make(chan struct{}), make(chan struct{})
	st.set(gate, entered, nil)
	w.Add(small())
	<-entered
	if n := len(dropped()); n != 1 {
		t.Fatalf("%d drop lines within a minute, want 1: %+v", n, logs.all())
	}

	// A minute later, the next drop gives a second line with every drop since the first.
	clock.Advance(time.Minute)
	w.Add(big())
	st.set(nil, nil, nil)
	close(gate)
	waitFor(t, "the second drop line", func() bool { return len(dropped()) == 2 })
	if l := dropped()[1]; l.msg != "verdicts: the queue was full; dropped 4 verdicts" || l.level != slog.LevelWarn {
		t.Fatalf("second drop line %+v", l)
	}

	// A store error: the could-not-store Warning with the count, and later batches are still written.
	waitFor(t, "row 3 written", func() bool { return w.Stats().Written == 3 })
	st.set(nil, nil, errors.New("the database is down"))
	w.Add(small())
	waitFor(t, "the failure line", func() bool { return len(logs.with("could not store")) == 1 })
	if l := logs.with("could not store")[0]; l.msg != "verdicts: could not store 1 verdicts: the database is down" || l.level != slog.LevelWarn {
		t.Fatalf("failure line %+v", l)
	}
	st.set(nil, nil, nil)
	w.Add(small())
	waitFor(t, "row 4 written", func() bool { return w.Stats().Written == 4 })
	if s := w.Stats(); s.Failed != 1 || s.Dropped != 8 || s.Accepted != 5 {
		t.Fatalf("stats %+v", s)
	}
	for _, l := range logs.all() {
		if l.level >= slog.LevelError {
			t.Errorf("a line at %v: %q", l.level, l.msg)
		}
	}
}

func TestVerdictWriterClose(t *testing.T) {
	// Close writes what is queued; after it, Add drops.
	st := &memStore{}
	w := verdict.New(st, nil, &testClock{now: time.Now()}, discard, verdict.Options{FlushEvery: time.Hour})
	w.Add(batch("p", 2, time.Now()))
	if err := w.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rows := st.stored(); len(rows) != 2 {
		t.Fatalf("stored %d rows at Close, want 2", len(rows))
	}
	w.Add(batch("p", 3, time.Now()))
	if s := w.Stats(); s.Accepted != 2 || s.Written != 2 || s.Dropped != 3 {
		t.Fatalf("stats after Close %+v", s)
	}

	// A store that never answers, and a Close whose context ends: the rows not stored count as failed.
	logs := &logLines{}
	blocked := &memStore{gate: make(chan struct{})}
	w = verdict.New(blocked, nil, &testClock{now: time.Now()}, slog.New(logs), verdict.Options{BatchSize: 2})
	w.Add(batch("p", 3, time.Now()))
	w.Add(batch("p", 2, time.Now()))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	const msg = "verdicts: 5 verdicts not stored at stop"
	if err := w.Close(ctx); err == nil || err.Error() != msg {
		t.Fatalf("Close: %v, want %q", err, msg)
	}
	if s := w.Stats(); s.Failed != 5 || s.Written != 0 {
		t.Fatalf("stats %+v", s)
	}
	if lines := logs.with("not stored at stop"); len(lines) != 1 || lines[0].msg != msg || lines[0].level != slog.LevelWarn {
		t.Fatalf("lines %+v", logs.all())
	}
	if err := w.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// keyStore is a memStore whose InsertVerdicts keeps the store's key rule: ids are cleaned as Postgres text needs
// (NUL and bytes that are not UTF-8 become U+FFFD), a key repeated within one call is skipped, and a key stored
// by an earlier call fails the whole call: nothing of it is stored.
type keyStore struct {
	memStore
	keys map[string]bool
}

func (s *keyStore) InsertVerdicts(ctx context.Context, rows []core.VerdictRow) error {
	clean := func(id string) string { return strings.ReplaceAll(strings.ToValidUTF8(id, "�"), "\x00", "�") }
	s.mu.Lock()
	seen := map[string]bool{}
	for _, r := range rows {
		k := r.CallID + "|" + clean(r.ItemID) + "|" + clean(r.QuestionID)
		if s.keys[k] {
			s.mu.Unlock()
			return errors.New("duplicate key value violates unique constraint")
		}
		seen[k] = true
	}
	for k := range seen {
		s.keys[k] = true
	}
	s.mu.Unlock()
	return s.memStore.InsertVerdicts(ctx, rows)
}

// One project's ids that the store cleans to one key never cost another project's rows queued in the same round.
func TestVerdictWriterIsolatesCalls(t *testing.T) {
	st := &keyStore{keys: map[string]bool{}}
	entered, gate := make(chan struct{}, 1), make(chan struct{})
	st.set(gate, entered, nil)
	w := verdict.New(st, nil, &testClock{now: time.Now()}, discard, verdict.Options{})
	closeWriter(t, w)

	// The store holds the first round, so the next three batches are written in one round.
	w.Add(batch("p0", 1, time.Now()))
	<-entered
	st.set(nil, nil, nil)
	b1 := batch("p2", 5, time.Now())
	a := batch("p1", 1000, time.Now())
	for i := range a.Rows {
		a.Rows[i].ItemID = fmt.Sprintf("i%d", i)
	}
	// 5 + 995 rows fill the first 1,000: these two straddle that line, and clean to the same key.
	a.Rows[994].ItemID, a.Rows[995].ItemID = "x\x00", "x�"
	b2 := batch("p2", 5, time.Now())
	for _, b := range []core.VerdictBatch{b1, a, b2} {
		w.Add(b)
	}
	close(gate)
	waitFor(t, "every row handled", func() bool { s := w.Stats(); return s.Written+s.Failed == 1011 })

	p2 := 0
	for _, r := range st.stored() {
		if r.Project == "p2" {
			p2++
		}
	}
	if p2 != 10 {
		t.Fatalf("stored %d of project p2's 10 rows: another project's ids cost them (stats %+v)", p2, w.Stats())
	}
}
