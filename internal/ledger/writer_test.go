// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ledger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// lockedBuffer is a log destination tests read while the writer logs.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// lines returns the logged lines whose msg is msg, decoded.
func (l *lockedBuffer) lines(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// fakeStore is a core.Store whose InsertCalls records every batch it gets. It can fail the next
// failNext calls, or every call, can hang the next hangNext calls until their context ends, and can
// hold each call until release; a held call returns ctx.Err() when its context ends. Every other
// method is the nil embedded interface and is never called.
type fakeStore struct {
	core.Store

	mu       sync.Mutex
	batches  [][]core.CallRow // every InsertCalls, failed ones included, in order
	stored   []core.CallRow   // the rows of the calls that succeeded, in order
	failNext int
	failAll  bool
	hangNext int
	hold     chan struct{} // nil, or each call waits until it is closed
}

func (s *fakeStore) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	s.mu.Lock()
	hold, hang := s.hold, s.hangNext > 0
	if hang {
		s.hangNext--
	}
	s.mu.Unlock()
	if hang {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, append([]core.CallRow(nil), rows...))
	if s.failAll || s.failNext > 0 {
		if s.failNext > 0 {
			s.failNext--
		}
		return 0, errors.New("the database is down")
	}
	s.stored = append(s.stored, rows...)
	return int64(len(rows)), nil
}

func (s *fakeStore) setFailAll(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failAll = fail
}

// held makes every InsertCalls wait until release.
func (s *fakeStore) held() *fakeStore {
	s.hold = make(chan struct{})
	return s
}

func (s *fakeStore) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hold != nil {
		select {
		case <-s.hold:
		default:
			close(s.hold)
		}
	}
}

func (s *fakeStore) batchSizes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []int
	for _, b := range s.batches {
		out = append(out, len(b))
	}
	return out
}

func (s *fakeStore) storedIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, r := range s.stored {
		out = append(out, r.ID)
	}
	return out
}

// newWriter starts a writer on st that logs JSON to the returned buffer. When the test ends,
// it releases st and closes the writer.
func newWriter(t *testing.T, st *fakeStore, o ledger.Options) (*ledger.Writer, *lockedBuffer) {
	t.Helper()
	logs := &lockedBuffer{}
	w := ledger.New(st, slog.New(slog.NewJSONHandler(logs, nil)), o)
	t.Cleanup(func() {
		st.release()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = w.Close(ctx)
	})
	return w, logs
}

// newRow is a ledger row the database takes, with a new id.
func newRow(op string) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "ledger-test", StartedAt: time.Now().UTC(),
		Operation: op, Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
		Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostSource: core.CostNone, CacheStatus: "off",
		Trusted: true, Source: "gateway"}
}

// record records n new rows and returns their ids in order.
func record(w *ledger.Writer, n int, op string) []string {
	ids := make([]string, n)
	for i := range ids {
		r := newRow(op)
		ids[i] = r.ID
		w.Record(r)
	}
	return ids
}

func flush(t *testing.T, w *ledger.Writer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func closeWriter(t *testing.T, w *ledger.Writer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// spillPath is a spill file in a fresh temp folder.
func spillPath(t *testing.T) string { return filepath.Join(t.TempDir(), "spill.ndjson") }

// fileLines returns the lines of path, nil when it does not exist.
func fileLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// writeRows writes rows to path as a spill file.
func writeRows(t *testing.T, path string, rows ...core.CallRow) {
	t.Helper()
	var b bytes.Buffer
	for _, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// dbIDs returns the ids of every row in the calls table of st, sorted.
func dbIDs(t *testing.T, st *store.PG) []string {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT id::text FROM calls`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(ids)
	return ids
}

// sortedIDs returns the ids of rows, sorted.
func sortedIDs(rows ...core.CallRow) []string {
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	sort.Strings(ids)
	return ids
}

// waitFor fails the test unless cond holds within 2 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 2 seconds: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func noSpillFile(t *testing.T, path string) {
	t.Helper()
	for _, p := range []string{path, path + ".replay"} {
		if exists(p) {
			t.Errorf("%s is still there: %q", p, fileLines(t, p))
		}
	}
}

// Rows go to the store in batches of BatchSize, in the order they were recorded.
func TestBatches(t *testing.T) {
	st := &fakeStore{}
	w, _ := newWriter(t, st, ledger.Options{BatchSize: 100, FlushInterval: time.Hour, SpillPath: spillPath(t)})
	ids := record(w, 250, "support.reply")
	flush(t, w)
	if got := st.batchSizes(); !reflect.DeepEqual(got, []int{100, 100, 50}) {
		t.Fatalf("batches of %v, want 100, 100, 50", got)
	}
	if got := st.storedIDs(); !reflect.DeepEqual(got, ids) {
		t.Fatal("the store got the rows in another order")
	}
	if s := w.Stats(); s.Recorded != 250 || s.Written != 250 || s.Spilled != 0 || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}
}

// A row that does not fill its batch is written once FlushInterval passes, without Flush.
func TestFlushInterval(t *testing.T) {
	st := &fakeStore{}
	w, _ := newWriter(t, st, ledger.Options{FlushInterval: 20 * time.Millisecond, SpillPath: spillPath(t)})
	ids := record(w, 1, "support.reply")
	deadline := time.Now().Add(time.Second)
	for !reflect.DeepEqual(st.storedIDs(), ids) {
		if time.Now().After(deadline) {
			t.Fatal("the row was not written within 1 second")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// With the store held and the queue full, Record still returns at once: the overflow is spilled,
// and once the store answers every row reaches it.
func TestFullQueueSpills(t *testing.T) {
	st := (&fakeStore{}).held()
	path := spillPath(t)
	w, logs := newWriter(t, st, ledger.Options{QueueSize: 10, BatchSize: 5, SpillPath: path})
	start := time.Now()
	ids := record(w, 100, "support.reply")
	if took := time.Since(start); took > time.Second {
		t.Fatalf("100 Record calls took %v with the store held", took)
	}
	if s := w.Stats(); s.Spilled < 85 {
		t.Fatalf("stats %+v, want at least 85 spilled", s)
	}
	lines := logs.lines(t, "ledger rows spilled")
	if len(lines) != 1 || lines[0]["reason"] != "queue_full" || lines[0]["level"] != "WARN" {
		t.Fatalf("spill warnings %v, want one with reason queue_full", lines)
	}

	st.release()
	flush(t, w)
	closeWriter(t, w)
	got := map[string]bool{}
	for _, id := range st.storedIDs() {
		got[id] = true
	}
	for _, id := range ids {
		if !got[id] {
			t.Fatalf("row %s never reached the store", id)
		}
	}
	if len(got) != 100 {
		t.Fatalf("the store got %d distinct rows, want 100", len(got))
	}
	if s := w.Stats(); s.Recorded != 100 || s.Written != 100 || s.Replayed != s.Spilled || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}
	noSpillFile(t, path)
}

// A failed InsertCalls is retried after each wait in Backoff.
func TestRetries(t *testing.T) {
	st := &fakeStore{failNext: 2}
	w, _ := newWriter(t, st, ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond},
		SpillPath: spillPath(t)})
	record(w, 3, "support.reply")
	flush(t, w)
	if got := st.batchSizes(); !reflect.DeepEqual(got, []int{3, 3, 3}) {
		t.Fatalf("batches %v, want the batch of 3 three times", got)
	}
	if s := w.Stats(); s.Written != 3 || s.Spilled != 0 {
		t.Fatalf("stats %+v", s)
	}
}

// A batch that still fails after the last retry is spilled, with no row content in the log, and the
// next good insert writes the spill file to the store.
func TestFailedBatchSpillsThenReplays(t *testing.T) {
	st := &fakeStore{failAll: true}
	path := spillPath(t)
	w, logs := newWriter(t, st, ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{time.Millisecond, time.Millisecond},
		SpillPath: path})
	ids := record(w, 2, "support.secret-op")
	flush(t, w)
	if s := w.Stats(); s.Spilled != 2 || s.Written != 0 {
		t.Fatalf("stats %+v", s)
	}
	if got := fileLines(t, path); len(got) != 2 {
		t.Fatalf("spill file holds %d lines, want 2", len(got))
	}
	lines := logs.lines(t, "ledger rows spilled")
	if len(lines) != 1 || lines[0]["reason"] != "insert_failed" {
		t.Fatalf("spill warnings %v, want one with reason insert_failed", lines)
	}
	if strings.Contains(logs.String(), "support.secret-op") || strings.Contains(logs.String(), ids[0]) {
		t.Fatalf("the log holds row content: %s", logs.String())
	}

	st.setFailAll(false)
	ids = append(ids, record(w, 1, "support.reply")...)
	flush(t, w)
	if s := w.Stats(); s.Written != 3 || s.Replayed != 2 {
		t.Fatalf("stats %+v", s)
	}
	got := map[string]bool{}
	for _, id := range st.storedIDs() {
		got[id] = true
	}
	for _, id := range ids {
		if !got[id] {
			t.Fatalf("row %s never reached the store", id)
		}
	}
	noSpillFile(t, path)
}

// New replays a spill file an earlier process left: a row already stored is not stored twice, and a
// half line is skipped with a warning.
func TestReplayAtStart(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	a, b := newRow("support.reply"), newRow("support.reply")
	if _, err := st.InsertCalls(ctx, []core.CallRow{a}); err != nil {
		t.Fatal(err)
	}
	path := spillPath(t)
	var file bytes.Buffer
	for _, r := range []core.CallRow{a, b} {
		line, _ := json.Marshal(r)
		file.Write(append(line, '\n'))
	}
	file.WriteString(`{"id":`)
	if err := os.WriteFile(path, file.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	logs := &lockedBuffer{}
	w := ledger.New(st, slog.New(slog.NewJSONHandler(logs, nil)), ledger.Options{SpillPath: path})
	closeWriter(t, w)
	rows, err := st.Pool().Query(ctx, `SELECT id::text, count(*) FROM calls GROUP BY id`)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(counts, map[string]int{a.ID: 1, b.ID: 1}) {
		t.Fatalf("rows by id %v, want A and B once each", counts)
	}
	if s := w.Stats(); s.Replayed != 2 || s.Written != 2 {
		t.Fatalf("stats %+v", s)
	}
	if len(logs.lines(t, "ledger spill line skipped")) != 1 {
		t.Fatalf("no skipped-line warning: %s", logs.String())
	}
	noSpillFile(t, path)
}

// A replay whose insert fails keeps the file, and a later writer on the same path replays it.
func TestFailedReplayKeepsFile(t *testing.T) {
	path := spillPath(t)
	r := newRow("support.reply")
	line, _ := json.Marshal(r)
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	down := &fakeStore{failAll: true}
	w := ledger.New(down, slog.New(slog.DiscardHandler), ledger.Options{SpillPath: path, Backoff: []time.Duration{time.Millisecond}})
	closeWriter(t, w)
	onDisk := strings.Join(append(fileLines(t, path), fileLines(t, path+".replay")...), "\n")
	if !strings.Contains(onDisk, r.ID) {
		t.Fatal("the row is no longer on disk after a failed replay")
	}
	if s := w.Stats(); s.Lost != 0 || s.Replayed != 0 {
		t.Fatalf("stats %+v", s)
	}

	up := &fakeStore{}
	w2 := ledger.New(up, slog.New(slog.DiscardHandler), ledger.Options{SpillPath: path})
	closeWriter(t, w2)
	if got := up.storedIDs(); !reflect.DeepEqual(got, []string{r.ID}) {
		t.Fatalf("the second writer stored %v, want the spilled row", got)
	}
	if s := w2.Stats(); s.Replayed != 1 {
		t.Fatalf("stats %+v", s)
	}
	noSpillFile(t, path)
}

// A spill file that cannot be written (its folder is a file) loses the row, and that logs at Error.
func TestUnwritableSpillLosesRows(t *testing.T) {
	st := (&fakeStore{}).held()
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w, logs := newWriter(t, st, ledger.Options{QueueSize: 1, BatchSize: 1, SpillPath: filepath.Join(parent, "spill.ndjson")})
	record(w, 5, "support.reply")
	if s := w.Stats(); s.Lost < 3 {
		t.Fatalf("stats %+v, want at least 3 lost", s)
	}
	lines := logs.lines(t, "ledger rows lost")
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["reason"] != "queue_full" {
		t.Fatalf("lost lines %v, want one at ERROR", lines)
	}
}

// Close writes every queued row; a Record after it spills and does not panic; a second Close is fine.
func TestCloseDrains(t *testing.T) {
	st := &fakeStore{}
	path := spillPath(t)
	w, _ := newWriter(t, st, ledger.Options{FlushInterval: time.Hour, BatchSize: 1000, SpillPath: path})
	ids := record(w, 10, "support.reply")
	closeWriter(t, w)
	if got := st.storedIDs(); !reflect.DeepEqual(got, ids) {
		t.Fatalf("the store got %d rows, want 10", len(got))
	}
	w.Record(newRow("support.reply"))
	if s := w.Stats(); s.Spilled != 1 || s.Recorded != 11 || s.Lost != 0 {
		t.Fatalf("stats %+v after a Record after Close", s)
	}
	if got := fileLines(t, path); len(got) != 1 {
		t.Fatalf("spill file holds %d lines, want 1", len(got))
	}
	closeWriter(t, w)
}

// When Close's context ends first, Close returns its error and the rows left are spilled, never lost;
// the next writer on the same path writes them.
func TestCloseTimesOut(t *testing.T) {
	st := (&fakeStore{}).held()
	path := spillPath(t)
	w, _ := newWriter(t, st, ledger.Options{SpillPath: path})
	ids := record(w, 3, "support.reply")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := w.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close = %v, want context.DeadlineExceeded", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Close took %v after its context ended", took)
	}
	if s := w.Stats(); s.Spilled != 3 || s.Lost != 0 || s.Written != 0 {
		t.Fatalf("stats %+v", s)
	}
	if got := fileLines(t, path); len(got) != 3 {
		t.Fatalf("spill file holds %d lines, want 3", len(got))
	}

	up := &fakeStore{}
	w2 := ledger.New(up, slog.New(slog.DiscardHandler), ledger.Options{SpillPath: path})
	closeWriter(t, w2)
	if got := up.storedIDs(); !reflect.DeepEqual(got, ids) {
		t.Fatalf("the next writer stored %v, want %v", got, ids)
	}
	noSpillFile(t, path)
}

// Flush after Close has nothing to wait for.
func TestFlushAfterClose(t *testing.T) {
	w, _ := newWriter(t, &fakeStore{}, ledger.Options{SpillPath: spillPath(t)})
	record(w, 2, "support.reply")
	closeWriter(t, w)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if err := w.Flush(ctx); err != nil || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("Flush after Close = %v after %v", err, time.Since(start))
	}
}

// With no SpillPath the writer spills to a temporary folder it makes, and Close removes it once empty.
func TestTemporarySpillFolder(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	folders := func() []string {
		m, _ := filepath.Glob(filepath.Join(tmp, "bobr-ledger-*"))
		return m
	}
	st := &fakeStore{failAll: true}
	w := ledger.New(st, slog.New(slog.DiscardHandler), ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{}})
	if got := folders(); len(got) != 0 {
		t.Fatalf("folders %v before the first spill", got)
	}
	record(w, 1, "support.reply")
	flush(t, w)
	if s, got := w.Stats(), folders(); s.Spilled != 1 || len(got) != 1 || !exists(filepath.Join(got[0], "spill.ndjson")) {
		t.Fatalf("stats %+v, folders %v", s, got)
	}
	st.setFailAll(false)
	record(w, 1, "support.reply")
	flush(t, w)
	closeWriter(t, w)
	if s := w.Stats(); s.Written != 2 || s.Replayed != 1 || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}
	if got := folders(); len(got) != 0 {
		t.Fatalf("Close left %v", got)
	}
	// After Close nothing would replay or remove a new temporary folder, so none is made: the row is lost.
	w.Record(newRow("support.reply"))
	if s, got := w.Stats(), folders(); s.Lost != 1 || len(got) != 0 {
		t.Fatalf("after a Record after Close: stats %+v, folders %v", s, got)
	}
}

// Every field of a row reaches the database and reads back equal, written directly and through the spill file.
func TestEveryFieldRoundTrips(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	cost := 0.000123456
	callID := core.NewID()
	row := core.CallRow{
		ID: core.NewID(), CallID: callID, Attempt: 2, Project: "ledger-roundtrip", StartedAt: time.Now().UTC(),
		Operation: "support.reply", Group: "support", Variant: "short", Type: core.TypeChat,
		Model: "small-1", ModelVersion: 7, Vendor: "fake-b", VendorModel: "small-1-latest",
		Status: "error", ErrorKind: core.ErrRateLimit, ErrorMessage: "slow down", HTTPStatus: 429, FinishReason: "length",
		Tier: 1, FellBack: true, Stream: true,
		Usage: core.Usage{InputTokens: 11, CacheReadTokens: 22, CacheWriteTokens: 33, CacheWriteLongTokens: 66,
			ReasoningTokens: 44, OutputTokens: 55, Units: 6.5, UnitKind: "page", VendorCostUSD: &cost,
			Raw:              json.RawMessage(`{"prompt_tokens": 11, "completion_tokens": 55}`),
			AudioInputTokens: 3, ImageInputTokens: 4, AudioOutputTokens: 5, ImageOutputTokens: 6, UnitsCounted: true,
			Facts: map[string]string{"size": "1024x1792"}},
		CostUSD: 0.000123456, CostSource: core.CostVendorReported, LatencyMS: 345, TTFTMS: 12, CacheStatus: "miss",
		ThinkingAsked: core.ThinkingHigh, ThinkingSent: core.ThinkingMedium, PromptName: "reply-prompt", PromptVersion: 3,
		Tenant: "tenant-1", Entity: "entity-1", UnitKey: "unit-1", ConfigHash: "cfg-1", Trusted: true, Source: "ingest",
		ExternalID: "ledger-ext-1", Sensitive: true, HasCapture: true,
		CacheReason: "no-store", CacheHitOf: core.NewID(), SavedUSD: 0.000012345, CachePlanID: 3,
		BudgetAction: core.BudgetOver, BudgetName: "monthly", Lane: core.LaneBatch, JobID: "job-1", Run: "run-1",
		VariantForced: true, Experiment: "exp-1", Family: "small", CatalogModel: "acme/small-1",
		TraceID: "0af7651916cd43dd8448eb211c80319c", ParentSpanID: "b7ad6b7169203331", SessionID: "sess-1", Caller: "ci",
		Payer: core.PayerTenant, TenantKeyID: "tk-1", Privacy: "zdr", PrivacyMet: true, Picked: "small-2",
		Dimensions: 64, SchemaMode: "json_object", ThinkingCaller: core.ThinkingNone,
		LeftOut: "left out for an input of about 3000 tokens: fake-a small-1 (max_input_tokens 2400)",
	}
	// Every field is set, so a field the ledger drops cannot hide behind its zero value.
	v := reflect.ValueOf(row)
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Fatalf("field %s is not set", v.Type().Field(i).Name)
		}
	}
	for i, u := 0, reflect.ValueOf(row.Usage); i < u.NumField(); i++ {
		if u.Field(i).IsZero() {
			t.Fatalf("field Usage.%s is not set", u.Type().Field(i).Name)
		}
	}

	same := func(t *testing.T, want core.CallRow) {
		t.Helper()
		// has_capture reads true only while a capture of the call is stored.
		c := core.Capture{CallID: want.CallID, Project: want.Project, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
		if err := st.PutCapture(ctx, c, []byte("request"), []byte("response")); err != nil {
			t.Fatal(err)
		}
		got, err := st.GetCall(ctx, want.Project, want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.StartedAt.Truncate(time.Microsecond).Equal(want.StartedAt.Truncate(time.Microsecond)) {
			t.Fatalf("started_at %v, want %v", got.StartedAt, want.StartedAt)
		}
		got.StartedAt = want.StartedAt
		if got.Usage.VendorCostUSD == nil || *got.Usage.VendorCostUSD != *want.Usage.VendorCostUSD {
			t.Fatalf("vendor_cost_usd %v, want %v", got.Usage.VendorCostUSD, *want.Usage.VendorCostUSD)
		}
		got.Usage.VendorCostUSD = want.Usage.VendorCostUSD
		var gotRaw, wantRaw any
		if err := json.Unmarshal(got.Usage.Raw, &gotRaw); err != nil {
			t.Fatalf("usage raw %q: %v", got.Usage.Raw, err)
		}
		_ = json.Unmarshal(want.Usage.Raw, &wantRaw)
		if !reflect.DeepEqual(gotRaw, wantRaw) {
			t.Fatalf("usage raw %s, want %s", got.Usage.Raw, want.Usage.Raw)
		}
		got.Usage.Raw = want.Usage.Raw
		if !reflect.DeepEqual(*got, want) {
			t.Fatalf("read back\n%+v\nwant\n%+v", *got, want)
		}
	}

	path := spillPath(t)
	w := ledger.New(st, slog.New(slog.DiscardHandler), ledger.Options{SpillPath: path})
	w.Record(row)
	flush(t, w)
	closeWriter(t, w)
	same(t, row)

	spilled := row
	spilled.ID, spilled.CallID, spilled.ExternalID = core.NewID(), core.NewID(), "ledger-ext-2"
	down := ledger.New(&fakeStore{failAll: true}, slog.New(slog.DiscardHandler),
		ledger.Options{SpillPath: path, Backoff: []time.Duration{time.Millisecond}})
	down.Record(spilled)
	closeWriter(t, down)
	if s := down.Stats(); s.Spilled != 1 {
		t.Fatalf("stats %+v, want the row spilled", s)
	}
	up := ledger.New(st, slog.New(slog.DiscardHandler), ledger.Options{SpillPath: path})
	closeWriter(t, up)
	if s := up.Stats(); s.Replayed != 1 {
		t.Fatalf("stats %+v, want the row replayed", s)
	}
	same(t, spilled)
	noSpillFile(t, path)
}

// One row the database refuses (a cost its numeric(18,9) column cannot hold) never holds up the rows
// beside it: they are stored at once, with no retry waits, and the refused row is moved to
// <path>.rejected, logged at Error without its content, instead of failing every replay after it.
func TestRefusedRowDoesNotHoldUpItsBatch(t *testing.T) {
	st := testdb.Store(t)
	path := spillPath(t)
	logs := &lockedBuffer{}
	w := ledger.New(st, slog.New(slog.NewJSONHandler(logs, nil)), ledger.Options{BatchSize: 10, FlushInterval: time.Hour, SpillPath: path})
	var good []core.CallRow
	var bad core.CallRow
	for i := 0; i < 10; i++ {
		r := newRow("support.reply")
		if i == 4 {
			r.CostUSD = 2e9
			bad = r
		} else {
			good = append(good, r)
		}
		w.Record(r)
	}
	start := time.Now()
	flush(t, w)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Flush took %v: the refused batch waited out the retries", took)
	}
	closeWriter(t, w)
	if got, want := dbIDs(t, st), sortedIDs(good...); !reflect.DeepEqual(got, want) {
		t.Fatalf("the store holds %v, want the 9 good rows %v", got, want)
	}
	if s := w.Stats(); s.Written != 9 || s.Spilled != 1 || s.Replayed != 0 || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}
	noSpillFile(t, path)
	if got := fileLines(t, path+".rejected"); len(got) != 1 || !strings.Contains(got[0], bad.ID) {
		t.Fatalf("%s.rejected holds %q, want the refused row", path, got)
	}
	lines := logs.lines(t, "ledger rows rejected")
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["rows"] != 1.0 || lines[0]["error"] != "the database refused a row, SQLSTATE 22003" {
		t.Fatalf("rejected lines %v, want one at ERROR", lines)
	}
	if strings.Contains(logs.String(), bad.ID) {
		t.Fatalf("the log holds row content: %s", logs.String())
	}
}

// A spill file holding a row the database refuses is still replayed: the rows beside it are stored, the
// refused row is moved to <path>.rejected, and the spill file behind a kept .replay file is replayed too.
func TestReplayMovesRefusedRowsAside(t *testing.T) {
	st := testdb.Store(t)
	path := spillPath(t)
	good1, bad, good2 := newRow("support.reply"), newRow("support.reply"), newRow("support.reply")
	bad.CostUSD = 2e9
	writeRows(t, path+".replay", good1, bad) // an earlier try kept it
	writeRows(t, path, good2)
	w := ledger.New(st, slog.New(slog.DiscardHandler), ledger.Options{SpillPath: path})
	closeWriter(t, w)
	if got, want := dbIDs(t, st), sortedIDs(good1, good2); !reflect.DeepEqual(got, want) {
		t.Fatalf("the store holds %v, want %v", got, want)
	}
	if s := w.Stats(); s.Replayed != 2 || s.Written != 2 || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}
	noSpillFile(t, path)
	if got := fileLines(t, path+".rejected"); len(got) != 1 || !strings.Contains(got[0], bad.ID) {
		t.Fatalf("%s.rejected holds %q, want the refused row", path, got)
	}
}

// A spill file in a folder that is not there yet makes the folder, only this user's.
func TestSpillMakesItsFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache", "bobr")
	path := filepath.Join(dir, "ledger-8080.ndjson")
	w, _ := newWriter(t, &fakeStore{failAll: true}, ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{}, SpillPath: path})
	record(w, 1, "support.reply")
	flush(t, w)
	if s := w.Stats(); s.Spilled != 1 || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder %v, %v; want one with mode 0700", fi, err)
	}
	if got := fileLines(t, path); len(got) != 1 {
		t.Fatalf("spill file holds %d lines, want 1", len(got))
	}
}

// A row that does not encode as JSON (an infinite cost) is lost alone; the rows of its batch are spilled.
func TestUnencodableRowIsLostAlone(t *testing.T) {
	path := spillPath(t)
	w, logs := newWriter(t, &fakeStore{failAll: true}, ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{}, SpillPath: path})
	ids := record(w, 9, "support.reply")
	inf := newRow("support.reply")
	inf.CostUSD = math.Inf(1)
	w.Record(inf)
	flush(t, w)
	if s := w.Stats(); s.Spilled != 9 || s.Lost != 1 {
		t.Fatalf("stats %+v, want 9 spilled and 1 lost", s)
	}
	onDisk := strings.Join(fileLines(t, path), "\n")
	for _, id := range ids {
		if !strings.Contains(onDisk, id) {
			t.Fatalf("row %s is not in the spill file", id)
		}
	}
	if lines := logs.lines(t, "ledger rows lost"); len(lines) != 1 || lines[0]["rows"] != 1.0 || lines[0]["level"] != "ERROR" {
		t.Fatalf("lost lines %v, want one for 1 row at ERROR", lines)
	}
}

// A crash can leave a spill file that ends in a half line, next to a .replay file an earlier try kept. A
// row spilled after it starts a line of its own, and the next writer replays the .replay file, then the
// spill file: only the half line is skipped.
func TestHalfLineThenSpill(t *testing.T) {
	path := spillPath(t)
	kept := newRow("support.reply")
	writeRows(t, path+".replay", kept)
	if err := os.WriteFile(path, []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	w := ledger.New(&fakeStore{failAll: true}, slog.New(slog.DiscardHandler),
		ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{}, SpillPath: path})
	ids := record(w, 1, "support.reply")
	flush(t, w)
	closeWriter(t, w)
	if s := w.Stats(); s.Spilled != 1 || s.Lost != 0 {
		t.Fatalf("stats %+v", s)
	}

	up := &fakeStore{}
	logs := &lockedBuffer{}
	w2 := ledger.New(up, slog.New(slog.NewJSONHandler(logs, nil)), ledger.Options{SpillPath: path})
	closeWriter(t, w2)
	if got := up.storedIDs(); !reflect.DeepEqual(got, []string{kept.ID, ids[0]}) {
		t.Fatalf("the next writer stored %v, want the kept row, then the spilled one", got)
	}
	if s := w2.Stats(); s.Replayed != 2 {
		t.Fatalf("stats %+v", s)
	}
	if n := len(logs.lines(t, "ledger spill line skipped")); n != 1 {
		t.Fatalf("%d skipped lines, want 1: %s", n, logs.String())
	}
	noSpillFile(t, path)
}

// An insert that hangs past InsertTimeout is cut off and retried.
func TestInsertTimeout(t *testing.T) {
	st := &fakeStore{hangNext: 1}
	w, _ := newWriter(t, st, ledger.Options{FlushInterval: time.Hour, InsertTimeout: 50 * time.Millisecond,
		Backoff: []time.Duration{time.Millisecond}, SpillPath: spillPath(t)})
	ids := record(w, 1, "support.reply")
	flush(t, w)
	if got := st.storedIDs(); !reflect.DeepEqual(got, ids) {
		t.Fatalf("the store got %v, want %v", got, ids)
	}
	if s := w.Stats(); s.Written != 1 || s.Spilled != 0 {
		t.Fatalf("stats %+v", s)
	}
}

// An idle writer still writes back what it spilled once the store takes rows again, with no new row to
// set it off, and a replay that keeps failing logs one line per WarnEvery.
func TestIdleWriterReplays(t *testing.T) {
	st := &fakeStore{failAll: true}
	path := spillPath(t)
	w, logs := newWriter(t, st, ledger.Options{FlushInterval: 10 * time.Millisecond, Backoff: []time.Duration{}, SpillPath: path})
	ids := record(w, 1, "support.reply")
	waitFor(t, "the batch and three replays failed", func() bool { return len(st.batchSizes()) >= 4 })
	if n := len(logs.lines(t, "ledger spill not replayed")); n != 1 {
		t.Fatalf("%d replay warnings, want 1 per WarnEvery", n)
	}
	st.setFailAll(false)
	waitFor(t, "the spilled row was replayed", func() bool { return w.Stats().Replayed == 1 })
	if got := st.storedIDs(); !reflect.DeepEqual(got, ids) {
		t.Fatalf("the store got %v, want %v", got, ids)
	}
	noSpillFile(t, path)
}

// Stats counts each project's rows apart, and the projects' counts add up to the totals: rows recorded, spilled
// and lost while the store is down, then written and replayed once it takes rows again.
func TestStatsPerProject(t *testing.T) {
	st := &fakeStore{failAll: true}
	w, _ := newWriter(t, st, ledger.Options{FlushInterval: time.Hour, Backoff: []time.Duration{}, SpillPath: spillPath(t)})
	row := func(project string) core.CallRow {
		r := newRow("support.reply")
		r.Project = project
		return r
	}
	lost := row("b")
	lost.CostUSD = math.Inf(1) // does not encode, so it cannot be spilled
	for _, r := range []core.CallRow{row("a"), row("a"), row("b"), lost} {
		w.Record(r)
	}
	flush(t, w)
	st.setFailAll(false)
	w.Record(row("b"))
	flush(t, w)

	s := w.Stats()
	want := map[string]ledger.Counts{
		"a": {Recorded: 2, Written: 2, Spilled: 2, Replayed: 2},
		"b": {Recorded: 3, Written: 2, Spilled: 1, Replayed: 1, Lost: 1},
	}
	if !reflect.DeepEqual(s.Projects, want) {
		t.Errorf("Projects = %+v, want %+v", s.Projects, want)
	}
	if total := (ledger.Counts{Recorded: 5, Written: 4, Spilled: 3, Replayed: 3, Lost: 1}); s.Counts != total {
		t.Errorf("Counts = %+v, want %+v", s.Counts, total)
	}
	s.Projects["a"] = ledger.Counts{}
	if got := w.Stats().Projects["a"]; got != want["a"] {
		t.Errorf("a change to the answered Projects reached the writer: a = %+v", got)
	}
}
