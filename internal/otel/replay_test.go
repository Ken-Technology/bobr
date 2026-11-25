// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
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
	f := replayFixture{since: since, until: since.Add(time.Hour),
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

func (f replayFixture) run(t *testing.T, dryRun bool) core.ReplayResult {
	t.Helper()
	res, err := f.exp.Replay(context.Background(), "p1", core.ReplayInput{Exporter: "local", Since: f.since, Until: f.until, DryRun: dryRun})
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

func TestReplayWhere(t *testing.T) {
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: "http://127.0.0.1:9/v1/traces"}}, nil)
	_, err := e.Replay(context.Background(), "demo", core.ReplayInput{Exporter: "local", Since: t0.Add(-time.Hour), Where: "vendor:fake-b"})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "where is not built yet") {
		t.Errorf("where: %v, want invalid, not built yet", err)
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
