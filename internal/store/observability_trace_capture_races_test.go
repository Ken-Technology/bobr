// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// storeOlderSpan stores a span of trace traceT of project demo on q as a process of an older version does: with no
// lock of its own, and without reading whether the trace is capture off. off false stores it with capture on and the
// user's text in its name and attributes.
func storeOlderSpan(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, spanID, id string, off bool) error {
	_, err := q.Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status,
		attributes, capture_off, has_text)
		VALUES ('demo', $1, $2, $3::uuid, CASE WHEN $4 THEN 'step' ELSE 'my invoice for march is wrong' END, 'span',
		'internal', now(), now(), 'ok', CASE WHEN $4 THEN '{}'::jsonb ELSE '{"app.note": "card 4242"}'::jsonb END, $4, NOT $4)`,
		traceT, spanID, id, off)
	return err
}

// leftOn counts the spans of trace traceT of project demo that keep capture on or the user's text (storeOlderSpan).
func leftOn(t *testing.T, st *store.PG) int {
	t.Helper()
	return delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND (NOT capture_off OR has_text
		OR to_jsonb(spans)::text LIKE '%invoice%' OR to_jsonb(spans)::text LIKE '%4242%')`, traceT)
}

// runCaptureOffJob runs the job observability.capture_off until no trace is pending.
func runCaptureOffJob(t *testing.T, st *store.PG) {
	t.Helper()
	ctx := context.Background()
	for range 10 {
		pending, err := st.PendingCaptureOff(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) == 0 {
			return
		}
		for p, traces := range pending {
			if _, _, err := st.ApplyCaptureOff(ctx, p, traces, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Fatal("traces still pending after 10 runs of the job")
}

// The cleanup a request runs once its spans are stored takes at most a second, whatever time the request has left:
// the job observability.capture_off finishes the rest. Without that bound, each request with a span of a big trace
// still pending spent the rest of its insert timeout cleaning before it answered, as long as an SDK's export timeout,
// so the SDK sent again the spans already stored.
func TestCaptureOffCleanupTakesARequestASecond(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	const n = 1500
	early := make([]core.SpanRecord, n)
	for i := range early {
		early[i] = minimalSpan("demo", i)
		early[i].Name, early[i].HasText = "my invoice for march is wrong", true
	}
	if _, err := st.PutSpans(ctx, early, nil); err != nil {
		t.Fatal(err)
	}
	// Another transaction holds the trace's last spans, so the cleanup cannot finish while it lasts.
	hold, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM spans WHERE project = 'demo' AND trace_id = $1 ORDER BY span_id DESC
		LIMIT 10 FOR UPDATE`, traceT); err != nil {
		t.Fatal(err)
	}
	for i, what := range []string{"the request that turns the trace capture off", "a later request of the pending trace"} {
		r := minimalSpan("demo", n+i)
		r.Name, r.CaptureOff = "invoke_agent", true
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		start := time.Now()
		stored, err := st.PutSpans(reqCtx, []core.SpanRecord{r}, nil)
		took := time.Since(start)
		cancel()
		if err != nil || stored != 1 {
			t.Fatalf("%s: %d stored, %v; want 1 and no error", what, stored, err)
		}
		if took > 3*time.Second {
			t.Errorf("%s answered after %v, want about a second", what, took.Round(time.Millisecond))
		}
	}
	if pending, err := st.PendingCaptureOff(ctx, 10); err != nil || len(pending["demo"]) != 1 {
		t.Fatalf("PendingCaptureOff: %v %v, want the trace", pending, err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT}, nil); err != nil {
		t.Fatal(err)
	}
	if left := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND (NOT capture_off OR has_text)`, traceT); left != 0 {
		t.Errorf("%d spans keep capture on or text after the job", left)
	}
}

// A process of an older version, still running during a rolling upgrade, stores a trace's span without capture off
// and its text, though the trace is recorded capture off and its cleanup done: it does not read the record. The
// span's write makes the trace's cleanup pending again, so the job cleans it, the span's text included, and the trace
// stays capture off. A capture-off span an older process stores, or a span this version stores, changes nothing.
func TestAnOlderProcessSpanReopensACaptureOffTrace(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	first := minimalSpan("demo", 0)
	first.Name, first.CaptureOff = "invoke_agent", true
	if _, err := st.PutSpans(ctx, []core.SpanRecord{first}, nil); err != nil {
		t.Fatal(err)
	}
	pendingIs := func(when string, want int) {
		t.Helper()
		if n := delCount(t, st, `capture_off_traces WHERE project = 'demo' AND trace_id = $1 AND pending`, traceT); n != want {
			t.Fatalf("%s: %d pending records of the trace, want %d", when, n, want)
		}
	}
	pendingIs("after the first span", 0)
	older := func(spanID, id string, off bool) {
		t.Helper()
		if err := storeOlderSpan(ctx, st.Pool(), spanID, id, off); err != nil {
			t.Fatal(err)
		}
	}
	older("00000000000000a1", "0190a000-0000-7000-8000-0000000000c1", true)
	pendingIs("after an older process stored a capture-off span", 0)
	later := minimalSpan("demo", 3)
	later.Name, later.HasText = "my invoice for march is wrong", true
	if _, err := st.PutSpans(ctx, []core.SpanRecord{later}, nil); err != nil {
		t.Fatal(err)
	}
	pendingIs("after this version stored a span that came with capture on", 0)

	id := "0190a000-0000-7000-8000-0000000000c2"
	older("00000000000000a2", id, false)
	exec(t, st, `INSERT INTO captures (call_id, project, operation, created_at, expires_at, request, response)
		VALUES ($1::uuid, 'demo', 'support.reply', now(), now() + interval '1 hour', '\x01', '\x02')`, id)
	pendingIs("after an older process stored a span with capture on", 1)
	pending, err := st.PendingCaptureOff(ctx, 10)
	if err != nil || len(pending["demo"]) != 1 {
		t.Fatalf("PendingCaptureOff: %v %v, want the trace", pending, err)
	}
	if _, _, err := st.ApplyCaptureOff(ctx, "demo", pending["demo"], nil); err != nil {
		t.Fatal(err)
	}
	if n := leftOn(t, st); n != 0 {
		t.Errorf("%d spans of the trace keep capture on or the user's text after the job", n)
	}
	if n := delCount(t, st, `captures WHERE call_id = $1::uuid`, id); n != 0 {
		t.Error("the older process's text of the span is still stored after the job")
	}
	pendingIs("after the job", 0)
	if off, err := st.CaptureOffTraces(ctx, "demo", []string{traceT}); err != nil || !off[traceT] {
		t.Errorf("the trace reads capture off %v (%v), want true", off[traceT], err)
	}
}

// A span an older process stores with capture on and text, in a trace recorded capture off whose cleanup is pending,
// can still be in flight when the cleanup's last step runs, which cannot see it. The span's statement holds the
// trace's lock until it commits (the spans trigger of migration 1105), so the cleanup waits for it and cleans it.
// Without that lock the last step found nothing left, the record stopped being pending, and the span kept its text
// with no job left to clean it.
func TestCleanupWaitsForAnOlderProcessSpanInFlight(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	first := minimalSpan("demo", 0)
	first.Name, first.CaptureOff = "invoke_agent", true
	if _, err := st.PutSpans(ctx, []core.SpanRecord{first}, nil); err != nil {
		t.Fatal(err)
	}
	exec(t, st, `UPDATE capture_off_traces SET pending = true WHERE project = 'demo' AND trace_id = $1`, traceT)

	older, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = older.Rollback(ctx) }()
	if err := storeOlderSpan(ctx, older, "00000000000000a2", "0190a000-0000-7000-8000-0000000000c2", false); err != nil {
		t.Fatal(err)
	}
	done, applied := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(done)
		_, _, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT}, nil)
		applied <- err
	}()
	waitForLockWait(t, st, "advisory", "pg_advisory_xact_lock", done)
	if err := older.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-applied; err != nil {
		t.Fatalf("ApplyCaptureOff: %v", err)
	}
	runCaptureOffJob(t, st)
	if n := leftOn(t, st); n != 0 {
		t.Errorf("%d spans of the trace keep capture on or the user's text after the job", n)
	}
}

// A span an older process stores with capture on and text can still be in flight when a request of this version turns
// its trace capture off, before the trace has a record. The span's statement holds the trace's lock until it commits
// (the spans trigger of migration 1105), whether or not the trace is recorded, so the request waits for it and then
// cleans it. Locking only the recorded traces missed it: the request's cleanup could not see the span, and its record
// stopped being pending with the span's text kept.
func TestTurningATraceOffWaitsForAnOlderProcessSpanInFlight(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	// A span stored earlier, as an SDK sends the spans inside an agent span before it: the trace is already marked for
	// its summary, so the older process's span and the request's do not meet on that mark.
	if _, err := st.PutSpans(ctx, []core.SpanRecord{minimalSpan("demo", 1)}, nil); err != nil {
		t.Fatal(err)
	}
	older, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = older.Rollback(ctx) }()
	if err := storeOlderSpan(ctx, older, "00000000000000a2", "0190a000-0000-7000-8000-0000000000c2", false); err != nil {
		t.Fatal(err)
	}
	off := minimalSpan("demo", 0)
	off.Name, off.CaptureOff = "invoke_agent", true
	done, stored := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(done)
		_, err := st.PutSpans(ctx, []core.SpanRecord{off}, nil)
		stored <- err
	}()
	waitForLockWait(t, st, "advisory", "pg_advisory_xact_lock", done)
	if err := older.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-stored; err != nil {
		t.Fatalf("PutSpans: %v", err)
	}
	runCaptureOffJob(t, st)
	if n := leftOn(t, st); n != 0 {
		t.Errorf("%d spans of the trace keep capture on or the user's text after the job", n)
	}
	if got, err := st.CaptureOffTraces(ctx, "demo", []string{traceT}); err != nil || !got[traceT] {
		t.Errorf("the trace reads capture off %v (%v), want true", got[traceT], err)
	}
}
