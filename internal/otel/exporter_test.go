// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// ShortWaits shortens the queue's waits for one test (batchWait 20 ms, postTimeout 200 ms, retries after 10, 20
// and 40 ms, Retry-After capped at 100 ms) and restores them when it ends. A queue reads them when it is made, so
// call it before New (or servertest.Start).
func ShortWaits(t testing.TB) {
	bw, pt, rd, ma := batchWait, postTimeout, retryDelays, maxRetryAfter
	batchWait, postTimeout = 20*time.Millisecond, 200*time.Millisecond
	retryDelays = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond}
	maxRetryAfter = 100 * time.Millisecond
	t.Cleanup(func() { batchWait, postTimeout, retryDelays, maxRetryAfter = bw, pt, rd, ma })
}

// fakeSnaps holds a snapshot per project.
type fakeSnaps map[string]*core.Snapshot

func (f fakeSnaps) Snapshot(project string) (*core.Snapshot, error) {
	if s, ok := f[project]; ok {
		return s, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
}

func (f fakeSnaps) Stale(string) bool { return false }

type fixedClock struct{}

func (fixedClock) Now() time.Time { return t0 }

// testClock is a clock a test moves.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// syncBuffer is a log sink the exporter writes from one goroutine and the test reads from another.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newTestExporter builds an exporter on project demo with these exporters, the vendors of testVendors and these
// secrets, sealed, with the waits shortened. Its workers stop when the test ends.
func newTestExporter(t *testing.T, exporters map[string]core.ExporterSpec, secrets map[string]string) (*Exporter, fakeSnaps, *syncBuffer) {
	t.Helper()
	ShortWaits(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	snap := &core.Snapshot{Project: "demo", Vendors: testVendors, Secrets: map[string][]byte{},
		Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{Exporters: exporters}}}
	for name, v := range secrets {
		if snap.Secrets[name], err = box.Seal([]byte(v), secretbox.SecretAAD("demo", name)); err != nil {
			t.Fatal(err)
		}
	}
	snaps := fakeSnaps{"demo": snap, "quiet": {Project: "quiet"}}
	log := &syncBuffer{}
	e := New(Deps{Snapshots: snaps, Box: box, Client: &http.Client{}, Clock: fixedClock{},
		Log: slog.New(slog.NewTextHandler(log, nil)), Version: "1.2.3", Instance: "inst-1"})
	// A try gets a minute: a test process the machine stalls for longer than ShortWaits' 200 ms would otherwise time
	// out a POST the receiver already took and send it again. TestPostTimeout shortens it for itself.
	e.q.w.post = time.Minute
	t.Cleanup(func() {
		e.q.cancel()
		e.q.wg.Wait()
	})
	return e, snaps, log
}

// eventWait is how long a test waits for something the queue does before it fails: a guard against a hang, never
// a bound on how fast the queue is, so a busy machine that stalls the test process does not fail the test.
const eventWait = time.Minute

func flush(t *testing.T, e *Exporter) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), eventWait)
	defer cancel()
	if err := e.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

// waitFor polls ok until it holds, and fails t when it still does not after eventWait.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(eventWait); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s, after %s", what, eventWait)
		}
	}
}

// fakeTimers stand in for a queue's timers, the batch's wait and a try's delay. Each timer a worker starts comes on
// started with its duration. A held timer fires only when the test fires it; any other is a real one.
type fakeTimers struct{ started chan *fakeTimer }

type fakeTimer struct {
	d    time.Duration
	fire chan time.Time // nil for a real timer
}

// useTimers gives e's queue fake timers, held or real. Call it before the first call starts a worker.
func useTimers(e *Exporter, held bool) *fakeTimers {
	f := &fakeTimers{started: make(chan *fakeTimer, 100)}
	e.q.newTimer = func(d time.Duration) (<-chan time.Time, func() bool) {
		if !held {
			f.started <- &fakeTimer{d: d}
			return realTimer(d)
		}
		ft := &fakeTimer{d: d, fire: make(chan time.Time, 1)}
		f.started <- ft
		return ft.fire, func() bool { return true }
	}
	return f
}

// next returns the next timer a worker started, waiting for it.
func (f *fakeTimers) next(t *testing.T) *fakeTimer {
	t.Helper()
	select {
	case ft := <-f.started:
		return ft
	case <-time.After(eventWait):
		t.Fatalf("no timer started in %s", eventWait)
		return nil
	}
}

// Fire fires a held timer: its time has passed.
func (ft *fakeTimer) Fire() { ft.fire <- t0 }

// laneOf returns the lane of exporter name of project demo, or nil.
func laneOf(e *Exporter, name string) *lane {
	e.q.mu.Lock()
	defer e.q.mu.Unlock()
	return e.q.lanes[laneKey{"demo", name}]
}

// counts is a lane's counts: today's, then the running totals.
type counts struct{ sent, dropped, failed, totalSent, totalDropped, totalFailed int64 }

func countsOf(l *lane) counts {
	l.mu.Lock()
	defer l.mu.Unlock()
	return counts{l.sent, l.dropped, l.failed, l.totalSent, l.totalDropped, l.totalFailed}
}

func lastError(l *lane) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastError
}

// queued is the calls every lane holds, queued or taken and not yet sent or given up.
func queued(e *Exporter) int {
	n := 0
	for _, l := range e.q.sortedLanes() {
		l.mu.Lock()
		n += l.busy
		l.mu.Unlock()
	}
	return n
}

// answer is one scripted answer of a scriptRcv.
type answer struct {
	status     int
	retryAfter string        // the Retry-After header; "" for none
	delay      time.Duration // how long it takes to answer, cut short when the client gives up or the test ends
}

// noAnswer is an answer's delay that outlasts the test: the receiver answers nothing while the test runs.
const noAnswer = time.Hour

// scriptRcv is a traces endpoint that answers its script in order, then 200, and records when each request came.
type scriptRcv struct {
	URL    string
	mu     sync.Mutex
	script []answer
	times  []time.Time
}

func startScript(t *testing.T, script ...answer) *scriptRcv {
	r := &scriptRcv{script: script}
	ended := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.times = append(r.times, time.Now())
		a := answer{status: http.StatusOK}
		if len(r.script) > 0 {
			a, r.script = r.script[0], r.script[1:]
		}
		r.mu.Unlock()
		if a.delay > 0 {
			select {
			case <-time.After(a.delay):
			case <-req.Context().Done():
				return
			case <-ended:
				return
			}
		}
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.WriteHeader(a.status)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(ended) }) // first: Close waits for the answers still held
	r.URL = srv.URL + "/v1/traces"
	return r
}

func (r *scriptRcv) requests() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Time(nil), r.times...)
}

// countingTransport counts the requests that went out, answered or not.
type countingTransport struct{ n atomic.Int64 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

// deadURL is a traces URL on a port where nothing listens.
func deadURL(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := "http://" + l.Addr().String() + "/v1/traces"
	_ = l.Close()
	return u
}

func TestExportProtobufGzip(t *testing.T) {
	plain, named := oteltest.Start(t), oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{
		"local": {Endpoint: plain.URL, HeadersRef: "otel-headers"},
		"named": {Endpoint: named.URL, ServiceName: "svc-a"},
	}, map[string]string{"otel-headers": "k=v,x-team=a%20b,auth=Basic a+b/c=="})
	e.CallEnded(okEnd())
	flush(t, e)

	reqs := plain.Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.ContentType != "application/x-protobuf" || !r.Gzip || r.Spans != 2 || r.Header.Get("Content-Encoding") != "gzip" ||
		r.Header.Get("User-Agent") != "bobr/1.2.3" {
		t.Errorf("request %q gzip %v spans %d headers %v", r.ContentType, r.Gzip, r.Spans, r.Header)
	}
	// A + stays a + (base64 tokens hold it), as OTEL_EXPORTER_OTLP_HEADERS reads it.
	if r.Header.Get("K") != "v" || r.Header.Get("X-Team") != "a b" || r.Header.Get("Auth") != "Basic a+b/c==" {
		t.Errorf("headers from the secret: k %q, x-team %q, auth %q", r.Header.Get("K"), r.Header.Get("X-Team"), r.Header.Get("Auth"))
	}
	spans := plain.Spans()
	if len(spans) != 2 || spans[0].Scope != "bobr" || spans[0].TraceID != testTrace || spans[1].ParentSpanID != spans[0].SpanID {
		t.Fatalf("spans %+v", spans)
	}
	wantAttrs(t, "resource", spans[0].Resource, map[string]any{"service.name": "bobr", "service.version": "1.2.3",
		"service.instance.id": "inst-1", "bobr.project": "demo"})
	if got := named.Wait(t, 2, time.Second); got[0].Resource["service.name"] != "svc-a" || named.Requests()[0].Header.Get("X-Team") != "" {
		t.Errorf("named exporter: resource %v", got[0].Resource)
	}
}

func TestExportSkips(t *testing.T) {
	on, off := oteltest.Start(t), oteltest.Start(t)
	e, snaps, _ := newTestExporter(t, map[string]core.ExporterSpec{
		"on":  {Endpoint: on.URL},
		"off": {Endpoint: off.URL, Disabled: true},
	}, nil)

	// Rows bobr took in rather than made are never exported.
	for _, src := range []string{core.SourceIngest, core.SourceImport, core.SourceOTel} {
		end := okEnd()
		end.Rows[0].Source = src
		e.CallEnded(end)
	}
	if n := queued(e); n != 0 {
		t.Fatalf("ingested rows queued %d calls", n)
	}
	// A project with no exporter queues nothing.
	quiet := okEnd()
	quiet.Project = "quiet"
	e.CallEnded(quiet)
	if n := queued(e); n != 0 {
		t.Fatalf("a project with no exporter queued %d calls", n)
	}
	// Playground and eval calls are exported; the disabled exporter gets nothing and has no lane.
	for _, src := range []string{core.SourcePlayground, core.SourceEval} {
		end := okEnd()
		end.Rows[0].Source = src
		e.CallEnded(end)
	}
	flush(t, e)
	if n := len(on.Spans()); n != 4 {
		t.Errorf("the enabled exporter got %d spans, want 4", n)
	}
	if n := len(off.Requests()); n != 0 || laneOf(e, "off") != nil {
		t.Errorf("the disabled exporter got %d requests, lane %v", n, laneOf(e, "off"))
	}
	// A project whose only exporter is disabled queues nothing.
	snaps["demo"].Settings.Observability.Exporters = map[string]core.ExporterSpec{"off": {Endpoint: off.URL, Disabled: true}}
	e.CallEnded(okEnd())
	if n := queued(e); n != 0 {
		t.Fatalf("a project with only a disabled exporter queued %d calls", n)
	}
}

// TestQueuePerExporterFull: each exporter has its own queue of queueSize calls; a full one drops the call and
// counts its spans, and CallEnded never waits.
func TestQueuePerExporterFull(t *testing.T) {
	a, b := oteltest.Start(t), oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"a": {Endpoint: a.URL}, "b": {Endpoint: b.URL}}, nil)
	e.q.cancel() // the workers stop before they take anything: the queues only fill
	end := okEnd()
	// Measured over all 10,001 calls: one sample alone can catch a GC pause on a busy machine. A full queue that
	// waited would hang here, and the dropped counts show the last call returned without queueing.
	start := time.Now()
	for range queueSize + 1 {
		e.CallEnded(end)
	}
	each := time.Since(start) / (queueSize + 1)
	if each >= 10*time.Millisecond {
		t.Errorf("CallEnded took %s each, want under 10ms", each)
	}
	for _, name := range []string{"a", "b"} {
		l := laneOf(e, name)
		if l == nil {
			t.Fatalf("no lane for exporter %s", name)
		}
		// The dropped call is two spans: the call span and its one attempt.
		if c := countsOf(l); len(l.ch) != queueSize || c.dropped != 2 || c.totalDropped != 2 || c.sent != 0 || c.failed != 0 {
			t.Errorf("exporter %s: %d queued, counts %+v; want %d queued and 2 spans dropped", name, len(l.ch), c, queueSize)
		}
	}
	for _, m := range e.Metrics() {
		if m.Name == metricExportQueue && m.Value != queueSize {
			t.Errorf("%s %v = %v, want %d", m.Name, m.Labels, m.Value, queueSize)
		}
	}
}

// TestBatch512OrOneSecond: a batch goes out at batchSpans spans, or batchWait after its first call, not before.
// The batch timers fire only when the test fires them, so nothing here rests on how fast the machine is.
func TestBatch512OrOneSecond(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	timers := useTimers(e, true)
	// 300 calls of 3 spans. The first 170 make 510 spans and the 171st would pass batchSpans, so that batch goes out
	// with no timer fired. The other 130 calls, 390 spans, wait for their batch's timer.
	for i := range 300 {
		end := okEnd()
		id := fmt.Sprintf("0195f0a8-7c3e-7000-8000-%012d", i)
		end.CallID = id
		end.Rows = []core.CallRow{okRow(id, 1), okRow(id+"-2", 2)}
		e.CallEnded(end)
	}
	var second *fakeTimer
	for i := range 2 {
		if second = timers.next(t); second.d != batchWait {
			t.Fatalf("batch %d waits %s, want batchWait %s", i+1, second.d, batchWait)
		}
	}
	// The worker starts the second batch's timer after the first batch's POST was answered.
	if reqs := rcv.Requests(); len(reqs) != 1 || reqs[0].Spans != 510 {
		t.Fatalf("requests %+v at the second batch; want one of 510 spans, sent at batchSpans", reqs)
	}
	l := laneOf(e, "local")
	waitFor(t, "the worker did not take every call", func() bool { return len(l.ch) == 0 })
	second.Fire() // its batchWait passed
	flush(t, e)
	if reqs := rcv.Requests(); len(reqs) != 2 || reqs[1].Spans != 390 {
		t.Fatalf("requests %+v; want a second of 390 spans", reqs)
	}

	// A lone call waits batchWait. A call that comes while it waits joins its batch, so it was not sent at once;
	// it goes out when the timer fires, with that call.
	e.CallEnded(okEnd())
	lone := timers.next(t)
	if lone.d != batchWait {
		t.Fatalf("a lone call waits %s, want batchWait %s", lone.d, batchWait)
	}
	e.CallEnded(okEnd())
	waitFor(t, "the worker did not take the second call", func() bool { return len(l.ch) == 0 })
	if n := len(rcv.Requests()); n != 2 {
		t.Fatalf("%d requests before the lone call's batchWait passed, want 2: it was not batched", n)
	}
	lone.Fire()
	flush(t, e)
	if reqs := rcv.Requests(); len(reqs) != 3 || reqs[2].Spans != 4 {
		t.Fatalf("requests %+v; want a third of 4 spans, both calls", reqs)
	}
}

// capRcv is a traces endpoint that answers 413 to a body over limit bytes after gunzip (0: no limit). It records
// each request's size and spans, and counts the spans it took by bobr.call_id.
type capRcv struct {
	URL   string
	limit int
	mu    sync.Mutex
	reqs  []capReq
	took  map[string]int
}

type capReq struct{ size, spans int }

func startCapRcv(t *testing.T, limit int) *capRcv {
	r := &capRcv{limit: limit, took: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		zr, err := gzip.NewReader(req.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(zr)
		var msg coltracepb.ExportTraceServiceRequest
		if err == nil {
			err = proto.Unmarshal(body, &msg)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var spans []*tracepb.Span
		for _, rs := range msg.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				spans = append(spans, ss.GetSpans()...)
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.reqs = append(r.reqs, capReq{size: len(body), spans: len(spans)})
		if r.limit > 0 && len(body) > r.limit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		for _, s := range spans {
			id, _ := attrsOf(s)["bobr.call_id"].(string)
			r.took[id]++
		}
	}))
	t.Cleanup(srv.Close)
	r.URL = srv.URL + "/v1/traces"
	return r
}

func (r *capRcv) requests() []capReq {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.reqs)
}

func (r *capRcv) spansOf(callID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.took[callID]
}

// bigCall is testCall with n attempts, each with the capture of bigCapture: in full mode each attempt span carries
// three text attributes cut to maxContentBytes, about 768 KiB.
func bigCall(n int) core.CallEnd {
	end := okEnd()
	end.Rows = nil
	for i := 1; i <= n; i++ {
		end.Rows = append(end.Rows, okRow(fmt.Sprintf("%s-%d", testCall, i), i))
	}
	return end
}

func bigCapture(t *testing.T) *fakeCaptures {
	long := strings.Repeat("a", maxContentBytes+1)
	return newCaptures(t, core.Request{System: []core.ContentPart{text(long)},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{text(long)}}}},
		core.Response{Content: []core.ContentPart{text(long)}, FinishReason: "stop"})
}

// TestExportByteCap: a POST holds at most batchBytes of spans; a batch over it goes out in more POSTs.
func TestExportByteCap(t *testing.T) {
	rcv := startCapRcv(t, 0)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL, Content: core.ContentFull}}, nil)
	e.d.Captures = bigCapture(t)
	e.CallEnded(bigCall(7)) // 8 spans, about 5.3 MiB
	flush(t, e)
	reqs := rcv.requests()
	if len(reqs) < 2 || rcv.spansOf(testCall) != 8 {
		t.Fatalf("%d requests %+v, %d spans taken; want 8 spans in 2 or more POSTs", len(reqs), reqs, rcv.spansOf(testCall))
	}
	for _, r := range reqs {
		if r.size > batchBytes {
			t.Errorf("a POST of %d bytes, over %d", r.size, batchBytes)
		}
	}
	if c := countsOf(laneOf(e, "local")); c.sent != 8 || c.failed != 0 {
		t.Errorf("counts %+v, want 8 spans sent", c)
	}
}

// TestExport413Split: a backend that answers 413 gets the POST again in halves, down to one span; only a span
// still too large alone fails. One large call never costs the small calls of its batch their spans.
func TestExport413Split(t *testing.T) {
	for _, tc := range []struct {
		name        string
		limit       int
		sent, faild int64
	}{
		// Each attempt span of the large call fits alone: every span arrives.
		{"each span fits", 1 << 20, 43, 0},
		// Neither attempt span of the large call fits alone: those two fail, the rest arrive.
		{"a span too large alone", 512 << 10, 41, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rcv := startCapRcv(t, tc.limit)
			e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL, Content: core.ContentFull}}, nil)
			e.d.Captures = bigCapture(t)
			timers := useTimers(e, true)
			e.CallEnded(bigCall(2)) // 3 spans, about 1.5 MiB
			var small []string
			for i := range 20 {
				end := okEnd()
				id := fmt.Sprintf("0195f0a8-7c3e-7000-8000-%012d", 100+i)
				end.CallID, end.Rows = id, []core.CallRow{okRow(id, 1)}
				end.Rows[0].CallID = id
				e.CallEnded(end)
				small = append(small, id)
			}
			// The 21 calls go out in one batch: its timer fires once the worker took them all.
			batch := timers.next(t)
			waitFor(t, "the worker did not take every call", func() bool { return len(laneOf(e, "local").ch) == 0 })
			batch.Fire()
			flush(t, e)
			reqs := rcv.requests()
			if len(reqs) == 0 || reqs[0].spans != 43 || reqs[0].size <= tc.limit {
				t.Fatalf("first request %+v; want the whole batch of 43 spans over %d bytes, or the test proves nothing", reqs, tc.limit)
			}
			for _, id := range small {
				if n := rcv.spansOf(id); n != 2 {
					t.Errorf("small call %s: %d spans arrived, want 2", id, n)
				}
			}
			l := laneOf(e, "local")
			if c := countsOf(l); c.sent != tc.sent || c.failed != tc.faild {
				t.Errorf("counts %+v, want %d sent and %d failed", c, tc.sent, tc.faild)
			}
			if tc.faild > 0 && !strings.Contains(lastError(l), "413") {
				t.Errorf("last error %q, want the 413", lastError(l))
			}
		})
	}
}

// TestSlowExporterDoesNotHoldOthers: a backend that does not answer holds up only its own lane. Its first POST is
// out, and stays unanswered while the test runs, before the other calls come: the fast lane sends all of them.
func TestSlowExporterDoesNotHoldOthers(t *testing.T) {
	slow := startScript(t, answer{status: 200, delay: noAnswer})
	fast := oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"slow": {Endpoint: slow.URL}, "fast": {Endpoint: fast.URL}}, nil)
	e.q.w.post = noAnswer
	e.CallEnded(okEnd())
	waitFor(t, "the slow exporter got no request", func() bool { return len(slow.requests()) == 1 })
	for range 49 {
		e.CallEnded(okEnd())
	}
	// The receiver keeps the spans before it answers, and the lane counts them when the answer comes.
	waitFor(t, "the fast exporter did not count 100 spans sent", func() bool { return countsOf(laneOf(e, "fast")).sent == 100 })
	if n := len(fast.Spans()); n != 100 {
		t.Errorf("the fast receiver got %d spans, want 100", n)
	}
	if n, c := len(slow.requests()), countsOf(laneOf(e, "slow")); n != 1 || c.sent != 0 || c.failed != 0 {
		t.Errorf("the slow exporter: %d requests, counts %+v; want its first POST still out", n, c)
	}
}

// TestRetries: 429, 502, 503, 504 and no answer are tried again after each of retryDelays; others are not.
func TestRetries(t *testing.T) {
	run := func(t *testing.T, endpoint string) (*Exporter, *lane) {
		t.Helper()
		e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: endpoint}}, nil)
		e.CallEnded(okEnd())
		flush(t, e)
		return e, laneOf(e, "local")
	}
	t.Run("503 twice then 200", func(t *testing.T) {
		rcv := startScript(t, answer{status: 503}, answer{status: 503})
		_, l := run(t, rcv.URL)
		if n, c := len(rcv.requests()), countsOf(l); n != 3 || c.sent != 2 || c.failed != 0 {
			t.Errorf("%d requests, counts %+v; want 3 and 2 spans sent", n, c)
		}
	})
	t.Run("429 four times", func(t *testing.T) {
		rcv := startScript(t, answer{status: 429}, answer{status: 429}, answer{status: 429}, answer{status: 429})
		_, l := run(t, rcv.URL)
		if n, c := len(rcv.requests()), countsOf(l); n != 1+len(retryDelays) || c.sent != 0 || c.failed != 2 || c.totalFailed != 2 ||
			!strings.Contains(lastError(l), "429") {
			t.Errorf("%d requests, counts %+v, last error %q; want 4, 2 spans failed and 429", n, c, lastError(l))
		}
		// Each retry waits its own delay: 10, 20, then 40 ms.
		times := rcv.requests()
		for i := 1; i < len(times) && i <= len(retryDelays); i++ {
			if gap := times[i].Sub(times[i-1]); gap < retryDelays[i-1] {
				t.Errorf("try %d came %s after the one before, want at least %s", i+1, gap, retryDelays[i-1])
			}
		}
	})
	for _, status := range []int{502, 504} {
		t.Run(fmt.Sprintf("%d then 200", status), func(t *testing.T) {
			rcv := startScript(t, answer{status: status})
			_, l := run(t, rcv.URL)
			if n, c := len(rcv.requests()), countsOf(l); n != 2 || c.sent != 2 || c.failed != 0 {
				t.Errorf("%d requests, counts %+v; want 2 and 2 spans sent", n, c)
			}
		})
	}
	t.Run("400 once", func(t *testing.T) {
		rcv := startScript(t, answer{status: 400})
		_, l := run(t, rcv.URL)
		if n, c := len(rcv.requests()), countsOf(l); n != 1 || c.failed != 2 || !strings.Contains(lastError(l), "400") {
			t.Errorf("%d requests, counts %+v, last error %q; want 1 and 2 spans failed", n, c, lastError(l))
		}
	})
	t.Run("closed port", func(t *testing.T) {
		e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: deadURL(t)}}, nil)
		tr := &countingTransport{}
		e.d.Client = &http.Client{Transport: tr}
		e.CallEnded(okEnd())
		flush(t, e)
		l := laneOf(e, "local")
		if n, c := tr.n.Load(), countsOf(l); n != int64(1+len(retryDelays)) || c.failed != 2 || lastError(l) == "" {
			t.Errorf("%d tries, counts %+v, last error %q; want 4 and 2 spans failed", n, c, lastError(l))
		}
	})
}

// TestRetryAfter: a Retry-After longer than the delay is waited, up to maxRetryAfter; a shorter one is not.
func TestRetryAfter(t *testing.T) {
	// retryWait returns the delay the queue waited before its second try. The timers are real ones it records.
	retryWait := func(t *testing.T, a answer) time.Duration {
		t.Helper()
		rcv := startScript(t, a)
		e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
		timers := useTimers(e, false)
		e.CallEnded(okEnd())
		flush(t, e)
		times := rcv.requests()
		if len(times) != 2 || countsOf(laneOf(e, "local")).sent != 2 {
			t.Fatalf("%d requests, counts %+v; want 2 and the spans sent", len(times), countsOf(laneOf(e, "local")))
		}
		if d := timers.next(t).d; d != batchWait {
			t.Fatalf("the batch waited %s, want batchWait %s", d, batchWait)
		}
		d := timers.next(t).d
		if gap := times[1].Sub(times[0]); gap < d {
			t.Errorf("the second try came %s after the first, before the %s delay ended", gap, d)
		}
		return d
	}
	// One second, capped at maxRetryAfter (100 ms here), and longer than the 10 ms delay.
	if d := retryWait(t, answer{status: 429, retryAfter: "1"}); d != maxRetryAfter {
		t.Errorf("429 with Retry-After 1: waited %s to try again, want %s (the cap)", d, maxRetryAfter)
	}
	// Zero is shorter than the delay: the delay counts.
	if d := retryWait(t, answer{status: 503, retryAfter: "0"}); d != retryDelays[0] {
		t.Errorf("503 with Retry-After 0: waited %s to try again, want the delay %s", d, retryDelays[0])
	}
}

// TestPostTimeout: a POST gets postTimeout; one that gets no answer in time is a try with no answer. The backend
// answers nothing while the test runs, so only the timeout ends a try, and Flush returns only once all four ended.
func TestPostTimeout(t *testing.T) {
	never := answer{status: 200, delay: noAnswer}
	rcv := startScript(t, never, never, never, never)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	e.q.w.post = postTimeout
	start := time.Now()
	e.CallEnded(okEnd())
	flush(t, e)
	took := time.Since(start)
	l := laneOf(e, "local")
	if n, c := len(rcv.requests()), countsOf(l); n != 1+len(retryDelays) || c.failed != 2 || c.sent != 0 {
		t.Errorf("%d requests, counts %+v; want 4 and 2 spans failed", n, c)
	}
	if took < 4*postTimeout {
		t.Errorf("four tries took %s; each should wait %s", took, postTimeout)
	}
	if msg := lastError(l); !strings.Contains(msg, "deadline") {
		t.Errorf("last error %q, want the deadline", msg)
	}
}

// TestFlushAndDrain: Flush waits until every queued call is sent; Drain sends what is queued at once and stops.
func TestFlushAndDrain(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	for range 5 {
		e.CallEnded(okEnd())
	}
	flush(t, e)
	if n := len(rcv.Spans()); n != 10 || queued(e) != 0 {
		t.Fatalf("after Flush: %d spans, %d calls held; want 10 and 0", n, queued(e))
	}

	// Drain does not wait for batchWait: the batch's timer never fires, and the calls still go out before Drain's
	// context ends.
	rcv2 := oteltest.Start(t)
	e2, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv2.URL}}, nil)
	timers := useTimers(e2, true)
	for range 3 {
		e2.CallEnded(okEnd())
	}
	timers.next(t) // the worker holds the batch
	if n := len(rcv2.Requests()); n != 0 {
		t.Fatalf("%d requests before batchWait", n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), eventWait)
	defer cancel()
	e2.Drain(ctx)
	if n := len(rcv2.Spans()); n != 6 || ctx.Err() != nil {
		t.Fatalf("Drain sent %d spans, its context %v; want 6, and Drain done before it ended", n, ctx.Err())
	}
	if e2.q.ctx.Err() == nil {
		t.Error("the workers' context is still live after Drain")
	}
	e2.CallEnded(okEnd())
	if n := queued(e2); n != 0 {
		t.Errorf("CallEnded after Drain queued %d calls", n)
	}
	e2.Drain(ctx) // a second Drain does nothing more

	// At stop a batch gets one try: a backend answering 503 does not hold Drain for the spec's delays, whether
	// the batch was already waiting to try again or is taken at the stop. Its spans count as failed. The timers
	// fire only when the test fires them, so only Drain can end the retry's delay or the batch's wait.
	for _, held := range []bool{true, false} {
		rcv3 := oteltest.Start(t)
		rcv3.Answer(http.StatusServiceUnavailable)
		e3, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv3.URL}}, nil)
		timers := useTimers(e3, true)
		e3.CallEnded(okEnd())
		batch := timers.next(t)
		if held {
			batch.Fire()
			if d := timers.next(t).d; d != retryDelays[0] { // the 503 came, and the batch waits to try again
				t.Fatalf("held: the batch waits %s after the 503, want %s", d, retryDelays[0])
			}
		}
		ctx3, cancel3 := context.WithTimeout(context.Background(), eventWait)
		e3.Drain(ctx3)
		err := ctx3.Err()
		cancel3()
		if n, c := len(rcv3.Requests()), countsOf(laneOf(e3, "local")); err != nil || n != 1 || c.failed != 2 || queued(e3) != 0 {
			t.Errorf("held %v: Drain ended with context error %v after %d tries, counts %+v; want before it, 1 try and 2 spans failed",
				held, err, n, c)
		}
	}
}

// TestDrainDeadlineCounts: when Drain's ctx ends first, a call still queued counts as dropped and the batch
// being sent as failed, so every span is counted once.
func TestDrainDeadlineCounts(t *testing.T) {
	rcv := startScript(t, answer{status: 200, delay: noAnswer})
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	e.q.w.post = noAnswer
	e.CallEnded(okEnd())
	waitFor(t, "the first POST never came", func() bool { return len(rcv.requests()) > 0 })
	for range 3 { // queued behind the POST the receiver holds
		e.CallEnded(okEnd())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	e.Drain(ctx)
	e.q.wg.Wait()
	if c := countsOf(laneOf(e, "local")); c.dropped != 6 || c.totalDropped != 6 || c.failed != 2 || c.sent != 0 || queued(e) != 0 {
		t.Errorf("counts %+v, %d calls held; want 6 spans dropped, 2 failed and none held", c, queued(e))
	}
}

// TestHealthAndMetrics: Health is today's counts and the last times; Metrics the running totals and the queue.
func TestHealthAndMetrics(t *testing.T) {
	rcv := oteltest.Start(t)
	e, snaps, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	clock := &testClock{now: t0}
	e.d.Clock = clock
	for range 3 {
		e.CallEnded(okEnd())
	}
	flush(t, e)
	clock.add(time.Minute)
	rcv.Answer(http.StatusBadRequest)
	e.CallEnded(okEnd())
	flush(t, e)

	h := e.Health()
	if len(h) != 1 {
		t.Fatalf("Health: %+v, want one row", h)
	}
	r := h[0]
	if r.Project != "demo" || r.Exporter != "local" || r.Instance != "inst-1" || r.Sent != 6 || r.Failed != 2 || r.Dropped != 0 ||
		!r.LastSuccessAt.Equal(t0) || !r.LastErrorAt.Equal(t0.Add(time.Minute)) || r.LastError != "the exporter answered 400" ||
		!r.UpdatedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("Health row %+v", r)
	}
	host := strings.TrimPrefix(strings.TrimSuffix(rcv.URL, "/v1/traces"), "http://")
	if s := fmt.Sprintf("%+v", r); strings.Contains(s, host) || strings.Contains(s, "/v1/traces") {
		t.Errorf("Health row holds the endpoint: %s", s)
	}
	wantMetrics := func(when string, sent, failed float64) {
		t.Helper()
		got := map[string]float64{}
		for _, m := range e.Metrics() {
			if m.Labels["project"] != "demo" || m.Labels["exporter"] != "local" || m.Help == "" {
				t.Errorf("%s: metric %+v", when, m)
			}
			key := m.Name + " " + m.Type + " " + m.Labels["outcome"]
			got[key] = m.Value
		}
		want := map[string]float64{
			metricExportSpans + " counter sent": sent, metricExportSpans + " counter dropped": 0,
			metricExportSpans + " counter failed": failed, metricExportQueue + " gauge ": 0,
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: Metrics %v, want %v", when, got, want)
		}
	}
	wantMetrics("today", 6, 2)

	// The next UTC day: today's counts start again at 0, the last times stay, and the totals never go down.
	clock.add(24 * time.Hour)
	r = e.Health()[0]
	if r.Sent != 0 || r.Failed != 0 || r.Dropped != 0 || !r.LastSuccessAt.Equal(t0) || r.LastError == "" {
		t.Errorf("Health the next day: %+v", r)
	}
	wantMetrics("the next day", 6, 2)

	// An exporter disabled or deleted since gets no row, so its last one ages out rather than staying fresh.
	exporters := snaps["demo"].Settings.Observability.Exporters
	snaps["demo"].Settings.Observability.Exporters = map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL, Disabled: true}}
	if h := e.Health(); len(h) != 0 {
		t.Errorf("Health with the exporter disabled: %+v, want no row", h)
	}
	snaps["demo"].Settings.Observability.Exporters = map[string]core.ExporterSpec{}
	if h := e.Health(); len(h) != 0 {
		t.Errorf("Health with the exporter deleted: %+v, want no row", h)
	}
	snaps["demo"].Settings.Observability.Exporters = exporters
	if h := e.Health(); len(h) != 1 {
		t.Errorf("Health with the exporter back: %+v, want its row", h)
	}
}

func TestExportFailureLogged(t *testing.T) {
	rcv := oteltest.Start(t)
	rcv.Answer(http.StatusServiceUnavailable)
	e, _, log := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	e.CallEnded(okEnd())
	flush(t, e)
	if n := len(rcv.Requests()); n != 1+len(retryDelays) || len(rcv.Spans()) != 0 || queued(e) != 0 {
		t.Fatalf("%d requests, %d spans kept, %d queued", n, len(rcv.Spans()), queued(e))
	}
	line := log.String()
	host := strings.TrimPrefix(strings.TrimSuffix(rcv.URL, "/v1/traces"), "http://")
	if strings.Count(line, "level=WARN") != 1 || !strings.Contains(line, "exporter=local") || !strings.Contains(line, "status=503") ||
		strings.Contains(line, host) {
		t.Errorf("log %q: want one warning naming exporter local and 503, and not %s", line, host)
	}
	// The next flush has nothing left: the batch was dropped.
	rcv.Answer(0)
	flush(t, e)
	if n := len(rcv.Requests()); n != 1+len(retryDelays) {
		t.Errorf("%d requests after a second flush, want %d", n, 1+len(retryDelays))
	}
}

func TestExportHeadersSecretBad(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, log := newTestExporter(t, map[string]core.ExporterSpec{
		"missing": {Endpoint: rcv.URL, HeadersRef: "nope"},
		"broken":  {Endpoint: rcv.URL, HeadersRef: "otel-headers"},
	}, map[string]string{"otel-headers": "Authorization Bearer otel-secret-456"})
	for _, c := range []struct{ name, msg string }{
		{"missing", "secret nope does not exist"},
		{"broken", "secret otel-headers is not k=v,k=v"},
	} {
		res, err := e.Test(context.Background(), "demo", c.name)
		if err != nil || res.OK || res.Status != 0 || res.Message != c.msg {
			t.Errorf("Test %s: %+v, %v; want status 0 and %q", c.name, res, err, c.msg)
		}
	}
	e.CallEnded(okEnd())
	flush(t, e)
	if n := len(rcv.Requests()); n != 0 {
		t.Errorf("%d requests with bad headers secrets", n)
	}
	if l := log.String(); !strings.Contains(l, "exporter=broken") || strings.Contains(l, "otel-secret-456") {
		t.Errorf("log %q", l)
	}
	if c, msg := countsOf(laneOf(e, "broken")), lastError(laneOf(e, "broken")); c.failed != 2 || msg != "secret otel-headers is not k=v,k=v" {
		t.Errorf("broken: counts %+v, last error %q; want 2 spans failed with the secret's error", c, msg)
	}
}
