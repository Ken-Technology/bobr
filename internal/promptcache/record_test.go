// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeStore is the recorder's store. Put calls are kept; block makes Put wait until it is closed or ctx ends.
type fakeStore struct {
	mu        sync.Mutex
	puts      [][]core.Fingerprint
	putErr    error
	block     chan struct{}
	putting   chan struct{} // gets a value on each Put, when not nil
	projects  []string
	deleted   map[string]time.Time
	deleteErr map[string]error
}

func (s *fakeStore) ListProjects(context.Context) ([]string, error) { return s.projects, nil }

func (s *fakeStore) PutFingerprints(ctx context.Context, fps []core.Fingerprint) error {
	s.mu.Lock()
	s.puts = append(s.puts, slices.Clone(fps))
	s.mu.Unlock()
	if s.putting != nil {
		select {
		case s.putting <- struct{}{}:
		default:
		}
	}
	if s.block != nil {
		select {
		case <-s.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.putErr
}

func (s *fakeStore) DeleteFingerprintsBefore(_ context.Context, project string, before time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.deleteErr[project]; err != nil {
		return 0, err
	}
	if s.deleted == nil {
		s.deleted = map[string]time.Time{}
	}
	s.deleted[project] = before
	return 3, nil
}

// stored is every fingerprint Put got, in order.
func (s *fakeStore) stored() []core.Fingerprint {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Fingerprint
	for _, p := range s.puts {
		out = append(out, p...)
	}
	return out
}

func (s *fakeStore) putCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.puts)
}

// fakeRegistry answers a snapshot per project, or err for one it does not hold.
type fakeRegistry map[string]*core.Snapshot

func (r fakeRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if s, ok := r[project]; ok {
		return s, nil
	}
	return nil, errors.New("no snapshot")
}

// logBuffer is a slog handler's output, safe to read while the writer logs.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// warnings are the recorder's warning lines, as their dropped and write_errors counts.
func (l *logBuffer) warnings(t *testing.T) (dropped, writeErrors []int64) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	sc := bufio.NewScanner(bytes.NewReader(l.b.Bytes()))
	for sc.Scan() {
		var line struct {
			Msg         string `json:"msg"`
			Level       string `json:"level"`
			Dropped     int64  `json:"dropped"`
			WriteErrors int64  `json:"write_errors"`
		}
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("log line %s: %v", sc.Bytes(), err)
		}
		if line.Msg == "prompt cache fingerprints" && line.Level == "WARN" {
			dropped, writeErrors = append(dropped, line.Dropped), append(writeErrors, line.WriteErrors)
		}
	}
	return dropped, writeErrors
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newLog() (*slog.Logger, *logBuffer) {
	buf := &logBuffer{}
	return slog.New(slog.NewJSONHandler(buf, nil)), buf
}

// sentTo is an attempt that reached vendor.
func sentTo(vendor string) core.Attempt {
	return core.Attempt{Target: core.Target{Vendor: vendor}, StartedAt: t0}
}

// recordInput is planInput with call id id.
func recordInput(id string) core.PlanInput {
	in := planInput()
	in.CallID = id
	return in
}

func closeNow(t *testing.T, r *FingerprintRecorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.Close(ctx)
}

func TestRecordWrites(t *testing.T) {
	st := &fakeStore{}
	r := NewRecorder(RecorderConfig{Store: st, Clock: fixedClock{t0}, FlushEvery: 10 * time.Millisecond})
	f := keyed(testKey, t0)
	ids := []string{core.NewID(), core.NewID(), core.NewID()}
	for _, id := range ids {
		in, req := recordInput(id), chatRequest("rules", "hello")
		r.Record(in, f.Fingerprint(context.Background(), in, req), req, 0, sentTo("fake-a"))
	}
	closeNow(t, r)
	var got []string
	for _, fp := range st.stored() {
		got = append(got, fp.CallID)
	}
	if !reflect.DeepEqual(got, ids) {
		t.Errorf("stored %v, want %v", got, ids)
	}
	// After Close nothing more is taken.
	in, req := recordInput(core.NewID()), chatRequest("rules", "hello")
	r.Record(in, f.Fingerprint(context.Background(), in, req), req, 0, sentTo("fake-a"))
	if n := len(st.stored()); n != len(ids) {
		t.Errorf("%d stored after a record past Close, want %d", n, len(ids))
	}
}

func TestRecordSkips(t *testing.T) {
	st := &fakeStore{}
	r := NewRecorder(RecorderConfig{Store: st, Clock: fixedClock{t0}, FlushEvery: 10 * time.Millisecond})
	f := keyed(testKey, t0)
	off := false

	in, req := recordInput(core.NewID()), chatRequest("rules", "hello")
	in.Resolved.Settings.Cache = &core.CachePolicy{Predict: &off}
	r.Record(in, f.Fingerprint(context.Background(), in, req), req, 0, sentTo("fake-a")) // predict: false

	in, req = recordInput(core.NewID()), chatRequest("rules", "hello")
	r.Record(in, f.Fingerprint(context.Background(), in, req), req, 0, core.Attempt{}) // no attempt reached a vendor
	r.Record(in, nil, req, 0, sentTo("fake-a"))                                        // no fingerprint
	r.Record(in, f.Fingerprint(context.Background(), in, req), nil, 0, sentTo("fake-a"))
	r.Record(core.PlanInput{CallID: in.CallID}, f.Fingerprint(context.Background(), in, req), req, 0, sentTo("fake-a"))

	closeNow(t, r)
	if got := st.stored(); len(got) != 0 {
		t.Errorf("stored %d fingerprints, want none", len(got))
	}
}

func TestRecordAfterPlan(t *testing.T) {
	st := &fakeStore{}
	later := t0.Add(time.Minute)
	r := NewRecorder(RecorderConfig{Store: st, Clock: fixedClock{later}, Fingerprint: keyed(testKey, later), FlushEvery: 10 * time.Millisecond})
	f := keyed(testKey, t0)

	in, req := recordInput(core.NewID()), chatRequest(prose("sys", 2000), "hello")
	before := f.Fingerprint(context.Background(), in, req)
	sent := *req // what the apply step does: a copy of the slices it changes, a hint and a key
	sent.System = slices.Clone(req.System)
	sent.System[0].Cache = &core.CacheHint{TTLSeconds: 3600}
	sent.PromptCacheKey = "plan-key"
	r.Record(in, before, &sent, 5, sentTo("fake-a"))

	in2 := recordInput(core.NewID())
	plain := f.Fingerprint(context.Background(), in2, req)
	r.Record(in2, plain, req, 0, sentTo("fake-a"))
	closeNow(t, r)

	got := st.stored()
	if len(got) != 2 {
		t.Fatalf("stored %d, want 2", len(got))
	}
	planned := got[0]
	if len(planned.Breakpoints) != 1 || planned.Breakpoints[0].TTL != core.CacheTTLLong || planned.Affinity == 0 {
		t.Errorf("after a plan: breakpoints %+v affinity %x, want the hint and the key sent", planned.Breakpoints, planned.Affinity)
	}
	if !reflect.DeepEqual(planned.Marks, before.Marks) || planned.Signature != before.Signature || !planned.StartedAt.Equal(t0) {
		t.Errorf("after a plan: the marks, the signature or StartedAt %v changed", planned.StartedAt)
	}
	if !reflect.DeepEqual(got[1], *plain) {
		t.Errorf("with no plan: stored %+v, want the fingerprint given", got[1])
	}
}

func TestRecordNeverBlocks(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	st := &fakeStore{block: block, putting: make(chan struct{}, 1)}
	log, buf := newLog()
	r := NewRecorder(RecorderConfig{Store: st, Clock: fixedClock{t0}, Log: log, QueueSize: 2, FlushEvery: 10 * time.Millisecond})
	f := keyed(testKey, t0)
	in, req := recordInput(core.NewID()), chatRequest(prose("sys", 1000), "hello")
	fp := f.Fingerprint(context.Background(), in, req)

	r.Record(in, fp, req, 0, sentTo("fake-a"))
	select { // the writer is now stuck in PutFingerprints
	case <-st.putting:
	case <-time.After(5 * time.Second):
		t.Fatal("the writer never wrote")
	}
	start := time.Now()
	for range 100 {
		r.Record(in, fp, req, 0, sentTo("fake-a"))
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("100 records took %v, want under 100 ms", took)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	r.Close(ctx) // ends the stuck write; what is queued is dropped
	dropped, _ := buf.warnings(t)
	if len(dropped) == 0 || slices.Max(dropped) < 97 {
		t.Errorf("warnings dropped %v, want one of at least 97; log:\n%s", dropped, buf)
	}
	if strings.Contains(buf.String(), in.CallID) || strings.Contains(buf.String(), "zebracorn") {
		t.Error("the warning names a call or holds text")
	}
}

func TestRecordWriteErrorDropped(t *testing.T) {
	st := &fakeStore{putErr: errors.New("the database is down")}
	log, buf := newLog()
	r := NewRecorder(RecorderConfig{Store: st, Clock: fixedClock{t0}, Log: log, FlushEvery: 10 * time.Millisecond})
	f := keyed(testKey, t0)
	var ids []string
	for range 3 {
		in, req := recordInput(core.NewID()), chatRequest("rules", "hello")
		ids = append(ids, in.CallID)
		r.Record(in, f.Fingerprint(context.Background(), in, req), req, 0, sentTo("fake-a"))
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(st.stored()) < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // a few more flushes: a retry would show here
	closeNow(t, r)

	var got []string
	for _, fp := range st.stored() {
		got = append(got, fp.CallID)
	}
	if !reflect.DeepEqual(got, ids) {
		t.Errorf("Put got %v over %d calls, want each of %v once: no retry", got, st.putCalls(), ids)
	}
	_, writeErrors := buf.warnings(t)
	var sum int64
	for _, e := range writeErrors {
		sum += e
	}
	if sum != 3 {
		t.Errorf("warnings write_errors %v, want 3 in all; log:\n%s", writeErrors, buf)
	}
}

func TestPrefixesJob(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	st := &fakeStore{projects: []string{"a", "b", "c", "d", "e"}, deleteErr: map[string]error{"d": errors.New("timeout")}}
	reg := fakeRegistry{
		"a": {Settings: core.SettingsSpec{CacheFingerprintDays: 1}},
		"b": {},
		"d": {},
		"e": {Settings: core.SettingsSpec{CacheFingerprintDays: 30}},
	} // c: the snapshot fails
	log, buf := newLog()
	r := NewRecorder(RecorderConfig{Store: st, Registry: reg, Clock: fixedClock{now}, Log: log})
	defer closeNow(t, r)

	job := r.Job()
	if job.Name != "cache.prefixes" || job.Every != 24*time.Hour || job.PerProcess || job.Run == nil {
		t.Fatalf("job %q every %v per process %v", job.Name, job.Every, job.PerProcess)
	}
	err := job.Run(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "project d") {
		t.Errorf("round error %v, want project d's", err)
	}
	day := 24 * time.Hour
	want := map[string]time.Time{"a": now.Add(-day), "b": now.Add(-14 * day), "c": now.Add(-14 * day), "e": now.Add(-30 * day)}
	if !reflect.DeepEqual(st.deleted, want) {
		t.Errorf("deleted before %v, want %v", st.deleted, want)
	}
	if !strings.Contains(buf.String(), `"project":"a","rows":3`) {
		t.Errorf("no info line for the rows deleted; log:\n%s", buf)
	}
}
