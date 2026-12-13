// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package capture_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

const (
	call1 = "0190a4f2-0000-7000-8000-000000000001"
	call2 = "0190a4f2-0000-7000-8000-000000000002"
	call3 = "0190a4f2-0000-7000-8000-000000000003"
	call4 = "0190a4f2-0000-7000-8000-000000000004"
)

// put is one PutCapture the fake store got.
type put struct {
	c             core.Capture
	request, resp []byte
}

// fakeStore records captures. PutCapture fails with fail when it is set, and waits on hold
// (or for its context to end) when hold is set, after it signals entered. A capture of a trace busy
// holds answers core.ErrBusy; tries records the sealed request of every PutCapture, by call id.
type fakeStore struct {
	core.Store
	mu      sync.Mutex
	puts    []put
	fail    error
	hold    chan struct{}
	entered chan string
	alias   map[string]string // GetCapture of a key returns the capture recorded for its value
	sweptAt time.Time
	busy    map[string]bool
	tries   map[string][][]byte
}

func (s *fakeStore) PutCapture(ctx context.Context, c core.Capture, req, resp []byte) error {
	s.mu.Lock()
	if s.tries == nil {
		s.tries = map[string][][]byte{}
	}
	s.tries[c.CallID] = append(s.tries[c.CallID], req)
	busy := s.busy[c.TraceID]
	s.mu.Unlock()
	if busy {
		return core.Errorf(core.ErrBusy, "trace %s is busy", c.TraceID)
	}
	if s.entered != nil {
		s.entered <- c.CallID
	}
	if s.hold != nil {
		select {
		case <-s.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.puts = append(s.puts, put{c, req, resp})
	return nil
}

func (s *fakeStore) GetCapture(_ context.Context, project, callID string) ([]byte, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.alias[callID]; ok {
		callID = a
	}
	for _, p := range s.puts {
		if p.c.CallID == callID && p.c.Project == project {
			return p.request, p.resp, nil
		}
	}
	return nil, nil, core.Errorf(core.ErrNotFound, "no capture")
}

func (s *fakeStore) DeleteExpiredCaptures(_ context.Context, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweptAt = now
	return 4, nil
}

// setBusy makes the captures of trace answer core.ErrBusy, or stops it.
func (s *fakeStore) setBusy(trace string, busy bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[trace] = busy
}

// triesOf answers the sealed requests of call's PutCaptures, in order.
func (s *fakeStore) triesOf(call string) [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.tries[call]...)
}

func (s *fakeStore) stored() []put {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]put(nil), s.puts...)
}

type fakeRegistry struct {
	days int
	err  error
}

func (r fakeRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &core.Snapshot{Project: project, Settings: core.SettingsSpec{CaptureDays: r.days}}, nil
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var clockTime = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// lockedBuffer is a log buffer the writer's goroutines and the test share.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

type harness struct {
	w   *capture.Writer
	st  *fakeStore
	key []byte
	log *lockedBuffer
}

func newHarness(t *testing.T, st *fakeStore, reg capture.Registry, o capture.Options) *harness {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(key, capture.BoxPurpose)
	if err != nil {
		t.Fatal(err)
	}
	if st == nil {
		st = &fakeStore{}
	}
	if reg == nil {
		reg = fakeRegistry{}
	}
	logs := &lockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w := capture.New(st, box, reg, fixedClock{clockTime}, log, o)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = w.Close(ctx)
	})
	return &harness{w: w, st: st, key: key, log: logs}
}

func row(callID string) core.CallRow {
	return core.CallRow{ID: callID, CallID: callID, Project: "capture-unit", Operation: "support.reply", Status: "ok"}
}

func flush(t *testing.T, w *capture.Writer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func read(t *testing.T, w *capture.Writer, callID string) (string, string, bool) {
	t.Helper()
	req, resp, truncated, err := w.Read(context.Background(), "capture-unit", callID)
	if err != nil {
		t.Fatalf("Read %s: %v", callID, err)
	}
	return string(req), string(resp), truncated
}

func TestWriterStoresSealed(t *testing.T) {
	h := newHarness(t, nil, nil, capture.Options{})
	if !h.w.Capture(context.Background(), row(call1), []byte("ask-1"), []byte("answer-1")) {
		t.Fatal("Capture returned false")
	}
	flush(t, h.w)
	puts := h.st.stored()
	if len(puts) != 1 {
		t.Fatalf("stored %d captures", len(puts))
	}
	p := puts[0]
	if p.c.CallID != call1 || p.c.Project != "capture-unit" || !p.c.CreatedAt.Equal(clockTime) ||
		!p.c.ExpiresAt.Equal(clockTime.Add(30*24*time.Hour)) {
		t.Fatalf("stored %+v", p.c)
	}
	if p.c.Request != nil || p.c.Response != nil {
		t.Fatal("the store was handed the plaintext")
	}
	if bytes.Contains(p.request, []byte("ask-1")) || bytes.Contains(p.resp, []byte("answer-1")) {
		t.Fatal("a sealed text holds its plaintext")
	}
	if req, resp, truncated := read(t, h.w, call1); req != "ask-1" || resp != "answer-1" || truncated {
		t.Fatalf("Read: %q %q %v", req, resp, truncated)
	}
	if s := h.w.Stats(); s.Written != 1 || s.Accepted != 1 || s.Failed != 0 {
		t.Fatalf("stats %+v", s)
	}
}

func TestWriterBindsTextToItsCall(t *testing.T) {
	st := &fakeStore{alias: map[string]string{call2: call1}}
	h := newHarness(t, st, nil, capture.Options{})
	h.w.Capture(context.Background(), row(call1), []byte("ask-1"), []byte("answer-1"))
	flush(t, h.w)
	if _, _, _, err := h.w.Read(context.Background(), "capture-unit", call2); !errors.Is(err, capture.ErrCannotOpen) {
		t.Fatalf("Read of another call's texts: %v", err)
	}
	if _, _, _, err := h.w.Read(context.Background(), "capture-unit", call3); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("Read of no capture: %v", err)
	}
	other, err := secretbox.New(h.key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	p := h.st.stored()[0]
	if _, err := other.Open(p.request, []byte("capture-unit\x00"+call1+"\x00request")); err == nil {
		t.Fatal("the secrets box opened a capture")
	}
	// The request's sealed text does not open as the response.
	stored := h.st.stored()
	h.st.mu.Lock()
	h.st.puts = append(h.st.puts, put{core.Capture{CallID: call4, Project: "capture-unit"}, stored[0].resp, stored[0].request})
	h.st.mu.Unlock()
	if _, _, _, err := h.w.Read(context.Background(), "capture-unit", call4); !errors.Is(err, capture.ErrCannotOpen) {
		t.Fatalf("Read of swapped parts: %v", err)
	}
}

func TestWriterCopiesTexts(t *testing.T) {
	st := &fakeStore{hold: make(chan struct{})}
	h := newHarness(t, st, nil, capture.Options{})
	req := []byte("ask-1")
	h.w.Capture(context.Background(), row(call1), req, []byte("answer-1"))
	copy(req, "XXXXX")
	close(st.hold)
	flush(t, h.w)
	if got, _, _ := read(t, h.w, call1); got != "ask-1" {
		t.Fatalf("stored %q", got)
	}
}

func TestWriterCaptureDays(t *testing.T) {
	for _, tc := range []struct {
		reg  fakeRegistry
		days int
	}{
		{fakeRegistry{days: 3}, 3},
		{fakeRegistry{err: errors.New("no such project")}, 30},
		{fakeRegistry{days: 200000}, 200000}, // more days than a time.Duration holds
	} {
		h := newHarness(t, nil, tc.reg, capture.Options{})
		h.w.Capture(context.Background(), row(call1), []byte("ask-1"), []byte("answer-1"))
		flush(t, h.w)
		p := h.st.stored()[0]
		if want := clockTime.AddDate(0, 0, tc.days); !p.c.CreatedAt.Equal(clockTime) || !p.c.ExpiresAt.Equal(want) {
			t.Fatalf("registry %+v: created %v, expires %v, want %v", tc.reg, p.c.CreatedAt, p.c.ExpiresAt, want)
		}
	}
}

func TestWriterRefusesSensitive(t *testing.T) {
	h := newHarness(t, nil, nil, capture.Options{})
	r := row(call1)
	r.Sensitive = true
	if h.w.Capture(context.Background(), r, []byte("ask-1"), []byte("answer-1")) {
		t.Fatal("Capture of a sensitive row returned true")
	}
	flush(t, h.w)
	if n := len(h.st.stored()); n != 0 {
		t.Fatalf("stored %d captures of a sensitive row", n)
	}
	if s := h.w.Stats(); s.Refused != 0 || s.Accepted != 0 {
		t.Fatalf("stats %+v", s)
	}
}

func TestWriterCutsLongText(t *testing.T) {
	h := newHarness(t, nil, nil, capture.Options{MaxTextBytes: 9})
	if !h.w.Capture(context.Background(), row(call1), []byte("ask-1"), []byte("héllo-wörld!")) {
		t.Fatal("Capture of a long text returned false")
	}
	flush(t, h.w)
	if req, resp, truncated := read(t, h.w, call1); req != "ask-1" || resp != "héllo-w" || !truncated {
		t.Fatalf("Read: %q %q %v", req, resp, truncated)
	}
	if s := h.w.Stats(); s.Truncated != 1 || s.Refused != 0 || s.Written != 1 {
		t.Fatalf("stats %+v", s)
	}
}

func TestWriterCutsWhatItCopied(t *testing.T) {
	// A text much longer than the limit is copied in part, and still marked cut
	// when masking leaves the part shorter than the limit.
	long := strings.Repeat("sk-"+strings.Repeat("k", 40)+" ", 400) // 17,600 bytes, each key masked to 11
	h := newHarness(t, nil, nil, capture.Options{MaxTextBytes: 8000})
	h.w.Capture(context.Background(), row(call1), []byte(long), []byte("answer-1"))
	flush(t, h.w)
	req, _, truncated := read(t, h.w, call1)
	if !truncated || len(req) >= 8000 || strings.Contains(req, "sk-k") {
		t.Fatalf("Read: %d bytes, truncated %v", len(req), truncated)
	}
}

func TestWriterMasksKeys(t *testing.T) {
	h := newHarness(t, nil, nil, capture.Options{})
	bobrKey := "bobr_" + strings.Repeat("abcdefghij", 4)
	sk := "sk-" + strings.Repeat("abcde", 4)
	h.w.Capture(context.Background(), row(call1), []byte(`{"content":"Authorization: Bearer `+bobrKey+`"}`),
		[]byte(`{"content":"here is `+sk+`"}`))
	flush(t, h.w)
	req, resp, _ := read(t, h.w, call1)
	if strings.Contains(req+resp, bobrKey) || strings.Contains(req+resp, sk) ||
		!strings.Contains(req, "[redacted]") || !strings.Contains(resp, "[redacted]") {
		t.Fatalf("Read: %q %q", req, resp)
	}
}

func TestWriterRefusesWhenFull(t *testing.T) {
	st := &fakeStore{hold: make(chan struct{}), entered: make(chan string, 10)}
	h := newHarness(t, st, nil, capture.Options{QueueSize: 2})
	ctx := context.Background()
	if !h.w.Capture(ctx, row(call1), []byte("ask-1"), []byte("answer-1")) {
		t.Fatal("first Capture returned false")
	}
	<-st.entered // the first is held in the store
	if !h.w.Capture(ctx, row(call2), []byte("ask-2"), []byte("answer-2")) || !h.w.Capture(ctx, row(call3), []byte("ask-3"), []byte("answer-3")) {
		t.Fatal("Capture into a queue with room returned false")
	}
	if h.w.Capture(ctx, row(call4), []byte("ask-4"), []byte("answer-4")) {
		t.Fatal("Capture into a full queue returned true")
	}
	if s := h.w.Stats(); s.Refused != 1 || s.Accepted != 3 {
		t.Fatalf("stats %+v", s)
	}
	close(st.hold)
	flush(t, h.w)

	st2 := &fakeStore{hold: make(chan struct{})}
	h2 := newHarness(t, st2, nil, capture.Options{MaxQueueBytes: 10})
	if !h2.w.Capture(ctx, row(call1), []byte("aaaa"), []byte("bbbb")) {
		t.Fatal("first Capture under the byte limit returned false")
	}
	if h2.w.Capture(ctx, row(call2), []byte("cccc"), []byte("dddd")) {
		t.Fatal("Capture over the byte limit returned true")
	}
	close(st2.hold)
}

func TestWriterRefusesWithoutCopying(t *testing.T) {
	st := &fakeStore{hold: make(chan struct{}), entered: make(chan string, 10)}
	h := newHarness(t, st, nil, capture.Options{QueueSize: 1})
	ctx := context.Background()
	h.w.Capture(ctx, row(call1), []byte("ask-1"), []byte("answer-1"))
	<-st.entered                                                      // the first is held in the store
	h.w.Capture(ctx, row(call2), []byte("ask-2"), []byte("answer-2")) // the second fills the queue
	big := bytes.Repeat([]byte("x"), 1<<20)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		if h.w.Capture(ctx, row(call3), big, big) {
			t.Fatal("Capture into a full queue returned true")
		}
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Fatalf("10 refused captures of 2 MiB allocated %d bytes", n)
	}
	if s := h.w.Stats(); s.Refused != 10 || s.Accepted != 2 {
		t.Fatalf("stats %+v", s)
	}
	close(st.hold)
}

// notStoredLines returns the "captures not stored" lines of a JSON log, decoded.
func notStoredLines(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if !strings.Contains(line, "not stored") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if m["msg"] != "captures not stored" {
			t.Fatalf("log line %s", line)
		}
		out = append(out, m)
	}
	return out
}

// TestWriterFailedWritesLogOnce: while the store fails, the failures within a minute give one warning with
// their count and the last error, never a text. Close writes the line that was due.
func TestWriterFailedWritesLogOnce(t *testing.T) {
	st := &fakeStore{fail: errors.New("database is down")}
	h := newHarness(t, st, nil, capture.Options{})
	for i := 0; i < 50; i++ { // well within a second
		if !h.w.Capture(context.Background(), row(core.NewID()), []byte("ask-1"), []byte("answer-1")) {
			t.Fatalf("capture %d refused", i)
		}
	}
	flush(t, h.w)
	if s := h.w.Stats(); s.Failed != 50 || s.Written != 0 {
		t.Fatalf("stats %+v", s)
	}
	if lines := notStoredLines(t, h.log.String()); len(lines) != 0 {
		t.Fatalf("a line within the minute: %v", lines)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.w.Close(ctx); err != nil {
		t.Fatal(err)
	}
	logs := h.log.String()
	lines := notStoredLines(t, logs)
	if len(lines) != 1 || lines[0]["count"] != float64(50) || lines[0]["error"] != "database is down" || lines[0]["level"] != "WARN" ||
		strings.Contains(logs, "ask-1") || strings.Contains(logs, "answer-1") {
		t.Fatalf("log:\n%s", logs)
	}
}

// TestWriterFailedWritesLogEachPeriod: each line counts the failures since the one before.
func TestWriterFailedWritesLogEachPeriod(t *testing.T) {
	st := &fakeStore{fail: errors.New("database is down")}
	h := newHarness(t, st, nil, capture.Options{})
	capture.SetFailLogEvery(h.w, 500*time.Millisecond)
	waitLines := func(n int) []map[string]any {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			lines := notStoredLines(t, h.log.String())
			if len(lines) >= n || time.Now().After(deadline) {
				return lines
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for i := 0; i < 3; i++ {
		h.w.Capture(context.Background(), row(core.NewID()), []byte("ask-1"), []byte("answer-1"))
	}
	flush(t, h.w)
	if lines := waitLines(1); len(lines) != 1 || lines[0]["count"] != float64(3) {
		t.Fatalf("first period: %v", lines)
	}
	for i := 0; i < 2; i++ {
		h.w.Capture(context.Background(), row(core.NewID()), []byte("ask-2"), []byte("answer-2"))
	}
	flush(t, h.w)
	if lines := waitLines(2); len(lines) != 2 || lines[1]["count"] != float64(2) {
		t.Fatalf("second period: %v", lines)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.w.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if lines := notStoredLines(t, h.log.String()); len(lines) != 2 {
		t.Fatalf("Close logged again: %v", lines)
	}
}

func TestWriterClose(t *testing.T) {
	st := &fakeStore{hold: make(chan struct{})}
	h := newHarness(t, st, nil, capture.Options{})
	ctx := context.Background()
	h.w.Capture(ctx, row(call1), []byte("ask-1"), []byte("answer-1"))
	h.w.Capture(ctx, row(call2), []byte("ask-2"), []byte("answer-2"))
	go func() { time.Sleep(20 * time.Millisecond); close(st.hold) }()
	if err := h.w.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if n := len(st.stored()); n != 2 {
		t.Fatalf("stored %d of 2 queued captures", n)
	}
	if h.w.Capture(ctx, row(call3), []byte("ask-3"), []byte("answer-3")) {
		t.Fatal("Capture after Close returned true")
	}
	if err := h.w.Close(ctx); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	held := &fakeStore{hold: make(chan struct{})}
	h2 := newHarness(t, held, nil, capture.Options{})
	h2.w.Capture(ctx, row(call1), []byte("ask-1"), []byte("answer-1"))
	h2.w.Capture(ctx, row(call2), []byte("ask-2"), []byte("answer-2"))
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := h2.w.Close(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close with a held store: %v", err)
	}
	if s := h2.w.Stats(); s.Failed != 2 || s.Written != 0 {
		t.Fatalf("stats %+v", s)
	}
	flush(t, h2.w) // everything accepted was given up on
	// The server logs one line for a Close that ran out of time, not one per capture.
	if logs := h2.log.String(); strings.Contains(logs, "not stored") {
		t.Fatalf("log:\n%s", logs)
	}
}

// A capture of a trace whose lock a span write holds (core.ErrBusy) does not hold back the captures queued behind it:
// the writer sets it aside, stores the others, and tries it again, sealed once, until the trace is free.
func TestWriterSetsABusyTraceAside(t *testing.T) {
	st := &fakeStore{}
	st.setBusy("busy", true)
	h := newHarness(t, st, nil, capture.Options{})
	capture.SetBusyTimes(h.w, 5*time.Millisecond, time.Minute)
	ctx := context.Background()
	held, free := row(call1), row(call2)
	held.TraceID, free.TraceID = "busy", "free"
	h.w.Capture(ctx, held, []byte("ask-1"), []byte("answer-1"))
	h.w.Capture(ctx, free, []byte("ask-2"), []byte("answer-2"))
	waitUntil(t, "the other trace's capture is stored", func() bool { return len(st.stored()) == 1 })
	waitUntil(t, "the busy capture is tried again", func() bool { return len(st.triesOf(call1)) >= 3 })
	if got := st.stored()[0].c.CallID; got != call2 {
		t.Fatalf("stored %s while the trace was busy, want %s", got, call2)
	}
	st.setBusy("busy", false)
	flush(t, h.w)
	if n := len(st.stored()); n != 2 {
		t.Fatalf("stored %d captures, want both", n)
	}
	tries := st.triesOf(call1)
	for _, sealed := range tries[1:] {
		if !bytes.Equal(sealed, tries[0]) {
			t.Fatal("a capture tried again was sealed again")
		}
	}
	if s := h.w.Stats(); s.Written != 2 || s.Failed != 0 || s.Accepted != 2 {
		t.Fatalf("stats %+v", s)
	}
}

// The store waits a moment for a busy trace before it answers core.ErrBusy, so the captures of one busy trace wait
// together: one queued while another of its trace is set aside goes behind it untried, and each round tries the
// trace's first capture only. A busy trace then costs the other traces one wait a round, however many of its
// captures wait. Once the trace is free, every capture of it is stored, and each counts as accepted once.
func TestWriterTriesABusyTraceOnceARound(t *testing.T) {
	st := &fakeStore{}
	st.setBusy("busy", true)
	h := newHarness(t, st, nil, capture.Options{})
	capture.SetBusyTimes(h.w, 5*time.Millisecond, time.Minute)
	ctx := context.Background()
	for _, id := range []string{call1, call2, call3} {
		r := row(id)
		r.TraceID = "busy"
		h.w.Capture(ctx, r, []byte("ask"), []byte("answer"))
	}
	free := row(call4)
	free.TraceID = "free"
	h.w.Capture(ctx, free, []byte("ask-4"), []byte("answer-4"))
	waitUntil(t, "the other trace's capture is stored", func() bool { return len(st.stored()) == 1 })
	waitUntil(t, "the busy trace's first capture is tried again", func() bool { return len(st.triesOf(call1)) >= 5 })
	for _, id := range []string{call2, call3} {
		if n := len(st.triesOf(id)); n != 0 {
			t.Errorf("a capture behind another of its busy trace was tried %d times, want none", n)
		}
	}
	st.setBusy("busy", false)
	flush(t, h.w)
	if n := len(st.stored()); n != 4 {
		t.Fatalf("stored %d captures, want 4", n)
	}
	if s := h.w.Stats(); s.Written != 4 || s.Failed != 0 || s.Accepted != 4 {
		t.Fatalf("stats %+v", s)
	}
}

// A capture whose trace stays busy is given up on once it has been tried for busyFor: it counts as failed, and
// Flush does not wait for it longer.
func TestWriterGivesUpOnABusyTrace(t *testing.T) {
	st := &fakeStore{}
	st.setBusy("busy", true)
	h := newHarness(t, st, nil, capture.Options{})
	capture.SetBusyTimes(h.w, 5*time.Millisecond, 50*time.Millisecond)
	held := row(call1)
	held.TraceID = "busy"
	h.w.Capture(context.Background(), held, []byte("ask-1"), []byte("answer-1"))
	flush(t, h.w)
	if s := h.w.Stats(); s.Written != 0 || s.Failed != 1 {
		t.Fatalf("stats %+v", s)
	}
	if n := len(st.triesOf(call1)); n < 2 {
		t.Fatalf("tried %d times, want it tried again before it was given up on", n)
	}
}

// waitUntil waits up to 5 seconds for ok.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
	}
}

func TestWriterSweeps(t *testing.T) {
	h := newHarness(t, nil, nil, capture.Options{})
	if n, err := h.w.Sweep(context.Background()); err != nil || n != 4 {
		t.Fatalf("Sweep: %d %v", n, err)
	}
	h.st.mu.Lock()
	at := h.st.sweptAt
	h.st.mu.Unlock()
	if !at.Equal(clockTime) {
		t.Fatalf("swept at %v, want the clock's %v", at, clockTime)
	}

	h2 := newHarness(t, nil, nil, capture.Options{FirstSweep: 10 * time.Millisecond})
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(h2.log.String(), `"msg":"captures removed","count":4`) {
		if time.Now().After(deadline) {
			t.Fatalf("no sweep within a second; log:\n%s", h2.log.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s := h2.w.Stats(); s.Removed < 4 {
		t.Fatalf("stats %+v", s)
	}

	// After the first sweep, the writer sweeps again every SweepEvery.
	h3 := newHarness(t, nil, nil, capture.Options{FirstSweep: 10 * time.Millisecond, SweepEvery: 10 * time.Millisecond})
	deadline = time.Now().Add(time.Second)
	for h3.w.Stats().Removed < 3*4 {
		if time.Now().After(deadline) {
			t.Fatalf("fewer than 3 sweeps within a second: %+v", h3.w.Stats())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
