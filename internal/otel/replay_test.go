// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestReplayEndFromRows(t *testing.T) {
	r1 := okRow(testCall, 1)
	r1.TraceID, r1.ParentSpanID, r1.Stream, r1.LatencyMS = testTrace, testParent, false, 300
	r2 := okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)
	r2.StartedAt, r2.LatencyMS, r2.TTFTMS = t0.Add(time.Second), 500, 40
	r2.TraceID, r2.ParentSpanID = testTrace, testParent

	end := replayEnd("demo", []core.CallRow{r2, r1})
	if len(end.Rows) != 2 || end.Rows[0].Attempt != 1 || end.Rows[1].Attempt != 2 {
		t.Fatalf("rows not in attempt order: %+v", end.Rows)
	}
	if end.CallID != testCall || end.Project != "demo" || end.Resolved != nil {
		t.Errorf("call %q project %q resolved %v", end.CallID, end.Project, end.Resolved)
	}
	if end.Trace != (core.TraceContext{TraceID: testTrace, ParentID: testParent, Sampled: true}) {
		t.Errorf("trace %+v", end.Trace)
	}
	if !end.StartedAt.Equal(r1.StartedAt) || !end.EndedAt.Equal(r2.StartedAt.Add(500*time.Millisecond)) {
		t.Errorf("started %v ended %v", end.StartedAt, end.EndedAt)
	}
	if !end.FirstChunkAt.Equal(r2.StartedAt.Add(40 * time.Millisecond)) {
		t.Errorf("first chunk %v, want 40 ms after %v", end.FirstChunkAt, r2.StartedAt)
	}

	bare := okRow(testCall, 1)
	bare.Stream = false
	end = replayEnd("demo", []core.CallRow{bare})
	if end.Trace.TraceID != strings.ReplaceAll(testCall, "-", "") || end.Trace.ParentID != "" || !end.FirstChunkAt.IsZero() {
		t.Errorf("a row with no trace id: %+v, first chunk %v", end.Trace, end.FirstChunkAt)
	}
}

func TestReplayIdsMatchLive(t *testing.T) {
	r1 := okRow(testCall, 1)
	r1.Status, r1.ErrorKind, r1.HTTPStatus, r1.TraceID, r1.ParentSpanID = "error", core.ErrServer, 500, testTrace, testParent
	r2 := okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)
	r2.StartedAt, r2.FellBack, r2.TraceID, r2.ParentSpanID = t0.Add(time.Second), true, testTrace, testParent
	live := core.CallEnd{
		CallID: testCall, Project: "demo",
		Trace:     core.TraceContext{TraceID: testTrace, ParentID: testParent, Sampled: true},
		Resolved:  &core.Resolved{},
		StartedAt: t0, EndedAt: t0.Add(2 * time.Second), FirstChunkAt: t0.Add(1200 * time.Millisecond),
		Rows: []core.CallRow{r1, r2},
	}
	want := BuildSpans(live, SpanInput{Vendors: testVendors})
	got := BuildSpans(replayEnd("demo", []core.CallRow{r2, r1}), SpanInput{Vendors: testVendors})
	if len(got) != 3 || len(want) != 3 {
		t.Fatalf("%d replayed spans, %d live spans; want 3 each", len(got), len(want))
	}
	for i := range want {
		if !bytes.Equal(got[i].TraceId, want[i].TraceId) || !bytes.Equal(got[i].SpanId, want[i].SpanId) ||
			!bytes.Equal(got[i].ParentSpanId, want[i].ParentSpanId) {
			t.Errorf("span %d: replayed %x/%x/%x, live %x/%x/%x", i, got[i].TraceId, got[i].SpanId, got[i].ParentSpanId,
				want[i].TraceId, want[i].SpanId, want[i].ParentSpanId)
		}
	}
	if _, ok := attrsOf(want[0])["bobr.overhead_ms"]; !ok {
		t.Error("the live call span has no bobr.overhead_ms; the test does not tell the two apart")
	}
	if v, ok := attrsOf(got[0])["bobr.overhead_ms"]; ok {
		t.Errorf("the replayed call span has bobr.overhead_ms %v", v)
	}
}

// replayFixture is project p1 with exporter local at rcv and the rows of TestReplayGroupsAndWindow.
type replayFixture struct {
	exp                  *Exporter
	st                   core.Store
	log                  *syncBuffer
	since, until         time.Time
	a, b, c, d, e        string // the calls of TestReplayGroupsAndWindow
	otelCall, importCall string // a row of source otel and one of source import
}

func newReplayFixture(t *testing.T, rcv *oteltest.Receiver) replayFixture {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	f := replayFixture{st: st, since: since, until: since.Add(time.Hour),
		a: core.NewID(), b: core.NewID(), c: core.NewID(), d: core.NewID(), e: core.NewID(),
		otelCall: core.NewID(), importCall: core.NewID()}
	row := func(callID string, attempt int, at time.Time) core.CallRow {
		r := okRow(core.NewID(), attempt)
		if attempt == 1 {
			r.ID = callID
		}
		r.CallID, r.Project, r.StartedAt, r.Lane, r.Payer = callID, "p1", at, core.LaneSync, core.PayerOperator
		return r
	}
	at := func(d time.Duration) time.Time { return since.Add(d) }
	c2, c3 := row(f.c, 2, at(30*time.Minute)), row(f.c, 3, at(30*time.Minute+5*time.Second))
	c2.Lane, c3.Lane = core.LaneBatch, core.LaneBatch
	otelRow, importRow := row(f.otelCall, 1, at(40*time.Minute)), row(f.importCall, 1, at(41*time.Minute))
	otelRow.Source, importRow.Source = core.SourceOTel, core.SourceImport
	// An app key learns call A's id from X-Bobr-Call-Id and posts a row of its own under it: attempt 1, later
	// than A's, with its own trace. Sorted by attempt it would come first and lend A its trace and parent.
	injected := row(f.a, 1, at(10*time.Minute+5*time.Second))
	injected.ID, injected.Source, injected.TraceID, injected.ParentSpanID = core.NewID(), core.SourceIngest, injectedTrace, "00f067aa0ba902b7"
	rows := []core.CallRow{
		row(f.a, 1, at(10*time.Minute)), row(f.a, 2, at(10*time.Minute+2*time.Second)), injected,
		row(f.b, 1, at(20*time.Minute)),
		c2, c3,
		row(f.d, 1, at(-time.Minute)), row(f.d, 2, at(time.Minute)),
		row(f.e, 1, f.until.Add(-time.Minute)), row(f.e, 2, f.until.Add(30*time.Second)),
		otelRow, importRow,
	}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert: %d %v", n, err)
	}
	f.exp, f.log = newReplayExporter(st, rcv)
	return f
}

// newReplayExporter is an exporter on st whose project p1 has exporter local at rcv.
func newReplayExporter(st core.Store, rcv *oteltest.Receiver) (*Exporter, *syncBuffer) {
	snaps := fakeSnaps{"p1": {Project: "p1", Vendors: testVendors, Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{
		Exporters: map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}}}}}
	log := &syncBuffer{}
	return New(Deps{Store: st, Snapshots: snaps, Client: &http.Client{}, Clock: fixedClock{},
		Log: slog.New(slog.NewTextHandler(log, nil)), Version: "1.2.3", Instance: "inst-1"}), log
}

// run replays the fixture's window: a dry run through Replay, a run that sends to its end, as Replay's
// background run does.
func (f replayFixture) run(t *testing.T, dryRun bool) core.ReplayResult {
	t.Helper()
	in := core.ReplayInput{Exporter: "local", Since: f.since, Until: f.until, DryRun: dryRun}
	run := f.exp.Replay
	if !dryRun {
		run = func(ctx context.Context, project string, in core.ReplayInput) (core.ReplayResult, error) {
			return f.exp.replayPaced(ctx, project, in, newReplayPacer())
		}
	}
	res, err := run(context.Background(), "p1", in)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	return res
}

func trace(callID string) string { return strings.ReplaceAll(callID, "-", "") }

// injectedTrace is the trace id of the ingested row an app posts under call A's id.
const injectedTrace = "deadbeefdeadbeefdeadbeefdeadbeef"

func TestReplayGroupsAndWindow(t *testing.T) {
	rcv := oteltest.Start(t)
	f := newReplayFixture(t, rcv)
	res := f.run(t, false)
	if res.Calls != 5 || res.Spans != 12 || res.DryRun || res.Exporter != "local" || !res.Until.Equal(f.until) {
		t.Errorf("result %+v, want 5 calls and 12 spans", res)
	}
	// A: the call span and two attempt spans under it.
	if s := rcv.Trace(trace(f.a)); len(s) != 3 || s[0].Kind != "SERVER" || s[1].ParentSpanID != s[0].SpanID || s[2].ParentSpanID != s[0].SpanID {
		t.Errorf("call A: %+v", s)
	}
	if s := rcv.Trace(trace(f.b)); len(s) != 2 {
		t.Errorf("call B: %d spans, want 2", len(s))
	}
	// C: each batch row is a call of its own, in one trace.
	c := rcv.Trace(trace(f.c))
	var calls []oteltest.Span
	for _, s := range c {
		if s.Kind == "SERVER" {
			calls = append(calls, s)
		}
	}
	if len(c) != 4 || len(calls) != 2 || calls[0].SpanID == calls[1].SpanID {
		t.Errorf("call C: %d spans, %d call spans: %+v", len(c), len(calls), c)
	}
	// E: its second row started after until, and still belongs to it.
	if s := rcv.Trace(trace(f.e)); len(s) != 3 {
		t.Errorf("call E: %d spans, want 3", len(s))
	}
	for name, id := range map[string]string{"D": f.d, "the otel row": f.otelCall, "the import row": f.importCall,
		"the ingested row on A": injectedTrace} {
		if s := rcv.Trace(trace(id)); len(s) != 0 {
			t.Errorf("%s was exported: %+v", name, s)
		}
	}
	if n := len(rcv.Spans()); n != 12 {
		t.Errorf("the receiver got %d spans, want 12", n)
	}
	for _, s := range rcv.Spans() {
		if _, ok := s.Attrs["bobr.overhead_ms"]; ok {
			t.Errorf("span %s has bobr.overhead_ms", s.Name)
		}
	}
}

func TestReplayDryRunSendsNothing(t *testing.T) {
	rcv := oteltest.Start(t)
	f := newReplayFixture(t, rcv)
	res := f.run(t, true)
	if res.Calls != 5 || res.Spans != 12 || !res.DryRun {
		t.Errorf("dry run %+v, want 5 calls and 12 spans", res)
	}
	if n := len(rcv.Requests()); n != 0 {
		t.Errorf("a dry run sent %d requests", n)
	}
}

func TestReplayFailedBatchGoesOn(t *testing.T) {
	rcv := oteltest.Start(t)
	rcv.Answer(http.StatusServiceUnavailable)
	f := newReplayFixture(t, rcv)
	if res := f.run(t, false); res.Calls != 5 {
		t.Errorf("result %+v, want 5 calls", res)
	}
	log := f.log.String()
	if len(rcv.Requests()) != 1 || !strings.Contains(log, "otel replay batch failed") || !strings.Contains(log, "exporter=local") ||
		!strings.Contains(log, "status=503") || strings.Contains(log, rcv.URL) {
		t.Errorf("requests %d, log %q", len(rcv.Requests()), log)
	}
}

func TestReplayLimits(t *testing.T) {
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{
		"local": {Endpoint: "http://127.0.0.1:9/v1/traces"},
		"off":   {Endpoint: "http://127.0.0.1:9/v1/traces", Disabled: true},
		"nokey": {Endpoint: "http://127.0.0.1:9/v1/traces", HeadersRef: "missing"},
	}, nil)
	ctx := context.Background()
	for _, c := range []struct {
		name string
		in   core.ReplayInput
		kind error
		msg  string
	}{
		{"31 days and a second", core.ReplayInput{Exporter: "local", Since: t0.Add(-31*24*time.Hour - time.Second), Until: t0},
			core.ErrInvalid, "a replay covers at most 31 days; this window is 31.0 days"},
		{"since equal to until", core.ReplayInput{Exporter: "local", Since: t0, Until: t0}, core.ErrInvalid, "since must be before until"},
		{"no since", core.ReplayInput{Exporter: "local"}, core.ErrInvalid, "since is required"},
		{"since after now", core.ReplayInput{Exporter: "local", Since: t0.Add(time.Minute)}, core.ErrInvalid, "since must be before until"},
		{"a missing exporter", core.ReplayInput{Exporter: "nope", Since: t0.Add(-time.Hour)}, core.ErrNotFound, `exporter "nope" does not exist`},
		{"a disabled exporter", core.ReplayInput{Exporter: "off", Since: t0.Add(-time.Hour)}, core.ErrInvalid,
			`exporter "off" is disabled; enable it with bobr otel exporter set first`},
		{"a headers secret that does not exist", core.ReplayInput{Exporter: "nokey", Since: t0.Add(-time.Hour)}, core.ErrInvalid,
			`exporter "nokey": secret missing does not exist`},
	} {
		_, err := e.Replay(ctx, "demo", c.in)
		if !errors.Is(err, c.kind) || err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v, want %v with %q", c.name, err, c.kind, c.msg)
		}
	}
	// 31 days exactly passes the window check: on a project with no exporter it fails on the exporter instead.
	if _, err := e.Replay(ctx, "quiet", core.ReplayInput{Exporter: "local", Since: t0.Add(-31 * 24 * time.Hour), Until: t0}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("31 days on a project with no exporter: %v, want not found", err)
	}
}

// --where picks the calls with a row that matches the call list's filter, and replays each whole.
func TestReplayWhere(t *testing.T) {
	rcv := oteltest.Start(t)
	f := newReplayFixture(t, rcv)
	// F: a call of a second operation, whose second attempt alone went to vendor fake-b.
	fID := core.NewID()
	var fRows []core.CallRow
	for attempt := 1; attempt <= 2; attempt++ {
		r := okRow(core.NewID(), attempt)
		if attempt == 1 {
			r.ID = fID
		} else {
			r.Vendor, r.VendorModel = "fake-b", "model-b1"
		}
		r.CallID, r.Project, r.Lane, r.Payer, r.Operation = fID, "p1", core.LaneSync, core.PayerOperator, "billing.refund"
		r.StartedAt = f.since.Add(50*time.Minute + time.Duration(attempt)*time.Second)
		fRows = append(fRows, r)
	}
	if n, err := f.st.InsertCalls(context.Background(), fRows); err != nil || n != 2 {
		t.Fatalf("insert: %d %v", n, err)
	}
	ctx := context.Background()
	dry := func(where string) (core.ReplayResult, error) {
		return f.exp.Replay(ctx, "p1", core.ReplayInput{Exporter: "local", Since: f.since, Until: f.until, Where: where, DryRun: true})
	}
	for _, c := range []struct {
		where        string
		calls, spans int64
	}{
		{"", 6, 15},
		{"operation:support.reply", 5, 12},
		{"operation:billing.refund", 1, 3},
		{"vendor:fake-b", 1, 3}, // both attempts of F, though only the second matches
	} {
		if res, err := dry(c.where); err != nil || res.Calls != c.calls || res.Spans != c.spans {
			t.Errorf("where %q: %+v %v, want %d calls and %d spans", c.where, res, err, c.calls, c.spans)
		}
	}
	if _, err := dry("nope:x"); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "unknown key nope") {
		t.Errorf("an unknown key: %v, want invalid", err)
	}

	res, err := f.exp.replayPaced(ctx, "p1", core.ReplayInput{Exporter: "local", Since: f.since, Until: f.until, Where: "vendor:fake-b"},
		newReplayPacer())
	if err != nil || res.Calls != 1 || res.Spans != 3 {
		t.Fatalf("replay where vendor:fake-b: %+v %v", res, err)
	}
	if n, s := len(rcv.Spans()), rcv.Trace(trace(fID)); n != 3 || len(s) != 3 {
		t.Errorf("the receiver got %d spans, %d of them F's; want F's 3", n, len(s))
	}
}

// A replay that sends returns at once and goes on in the background. While it runs, another to the same
// exporter of the project is refused; Drain cancels it and waits for it, and after Drain none starts.
func TestReplayOnePerExporter(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	r := okRow(core.NewID(), 1)
	r.CallID, r.Project, r.Lane, r.Payer, r.StartedAt = r.ID, "p1", core.LaneSync, core.PayerOperator, since.Add(time.Minute)
	if n, err := st.InsertCalls(ctx, []core.CallRow{r}); err != nil || n != 1 {
		t.Fatalf("insert: %d %v", n, err)
	}
	// The backend holds every POST until the test lets it go or the sender gives up.
	got, release := make(chan struct{}, 4), make(chan struct{})
	hold := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hold.Close)
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	snaps := fakeSnaps{"p1": {Project: "p1", Vendors: testVendors, Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{
		Exporters: map[string]core.ExporterSpec{"local": {Endpoint: hold.URL}, "other": {Endpoint: hold.URL}}}}}}
	log := &syncBuffer{}
	e := New(Deps{Store: st, Snapshots: snaps, Client: &http.Client{}, Clock: fixedClock{},
		Log: slog.New(slog.NewTextHandler(log, nil)), Version: "1.2.3", Instance: "inst-1"})

	in := core.ReplayInput{Exporter: "local", Since: since, Until: since.Add(time.Hour)}
	res, err := e.Replay(ctx, "p1", in)
	if err != nil || res.Calls != 0 || res.DryRun || res.Exporter != "local" || !res.Until.Equal(in.Until) {
		t.Fatalf("start: %+v %v, want the window and no counts", res, err)
	}
	select {
	case <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("the replay sent nothing")
	}
	if _, err := e.Replay(ctx, "p1", in); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), `a replay to exporter "local" is already running`) {
		t.Errorf("a second replay to local: %v, want conflict", err)
	}
	dry := in
	dry.DryRun = true
	if res, err := e.Replay(ctx, "p1", dry); err != nil || res.Calls != 1 {
		t.Errorf("a dry run while local sends: %+v %v, want 1 call", res, err)
	}
	other := in
	other.Exporter = "other"
	if _, err := e.Replay(ctx, "p1", other); err != nil {
		t.Errorf("a replay to other while local sends: %v", err)
	}

	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	e.Drain(dctx)
	if dctx.Err() != nil {
		t.Fatalf("Drain waited %s: the replays did not end", time.Since(start))
	}
	e.q.mu.Lock()
	running := len(e.q.replays)
	e.q.mu.Unlock()
	// Each run logs once as it ends: finished when its POST failed, stopped when it was still paging.
	if ended := strings.Count(log.String(), "otel replay finished") + strings.Count(log.String(), "otel replay stopped"); running != 0 || ended != 2 {
		t.Errorf("after Drain: %d replays running, log %q", running, log.String())
	}
	if _, err := e.Replay(ctx, "p1", in); !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), "bobr is stopping") {
		t.Errorf("a replay after Drain: %v, want conflict, stopping", err)
	}
}

func TestPacerOneThousandASecond(t *testing.T) {
	ctx := context.Background()
	var slept []time.Duration
	sleep := func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	p := &pacer{perSecond: replayPerSecond, now: func() time.Time { return t0 }, sleep: sleep}
	for i := 0; i < 2500; i++ {
		if err := p.take(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(slept) != 2 || slept[0] != time.Second || slept[1] != time.Second {
		t.Errorf("a clock that stands still: slept %v, want 1s twice", slept)
	}

	slept = nil
	clock := t0
	p = &pacer{perSecond: replayPerSecond, now: func() time.Time { clock = clock.Add(2 * time.Second); return clock }, sleep: sleep}
	for i := 0; i < 2500; i++ {
		if err := p.take(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(slept) != 0 {
		t.Errorf("a clock that moves 2s a take: slept %v, want never", slept)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	p = &pacer{perSecond: replayPerSecond, now: time.Now, sleep: replaySleep}
	if err := p.take(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context: %v, want context.Canceled", err)
	}
	if err := replaySleep(cancelled, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("replaySleep on a cancelled context: %v", err)
	}
}

// A run cuts its spans into POSTs of at most replayBatch, and takes the pacer once per call it sends.
func TestReplayBatchesAndPace(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	// 200 calls of two attempts: 3 spans each, 600 in all, so a batch of 510 meets a call of 3.
	var rows []core.CallRow
	for i := range 200 {
		id := core.NewID()
		for attempt := 1; attempt <= 2; attempt++ {
			r := okRow(core.NewID(), attempt)
			r.CallID, r.Project, r.Lane, r.Payer = id, "p1", core.LaneSync, core.PayerOperator
			r.StartedAt = since.Add(time.Duration(i)*time.Second + time.Duration(attempt)*time.Millisecond)
			rows = append(rows, r)
		}
	}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert: %d %v", n, err)
	}
	rcv := oteltest.Start(t)
	e, _ := newReplayExporter(st, rcv)
	var slept []time.Duration
	pace := &pacer{perSecond: 100, now: func() time.Time { return t0 },
		sleep: func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }}
	res, err := e.replayPaced(ctx, "p1", core.ReplayInput{Exporter: "local", Since: since, Until: since.Add(time.Hour)}, pace)
	if err != nil || res.Calls != 200 || res.Spans != 600 {
		t.Fatalf("replay %+v %v, want 200 calls and 600 spans", res, err)
	}
	var sizes []int
	for _, r := range rcv.Requests() {
		sizes = append(sizes, r.Spans)
	}
	if len(sizes) != 2 || sizes[0] != replayBatch || sizes[1] != 600-replayBatch {
		t.Errorf("POSTs of %v spans, want [%d %d]", sizes, replayBatch, 600-replayBatch)
	}
	if len(slept) != 2 {
		t.Errorf("200 calls at 100 a second waited %d times, want 2", len(slept))
	}
}
