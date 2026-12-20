// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Capture off is checked where a trace's text is written, not only at ingest: a write that comes after the trace
// turned capture off keeps no text, and a span write that turns a trace capture off while another request of it runs
// still reaches what that request writes.

// onTrace is a trace with capture on beside traceT.
const onTrace = "1111111111111111111111111111111b"

// A trace's text, media and scores' reasons that come after the trace turned capture off are not kept: a gateway
// call's text, a media upload's start and its bytes, an online eval's result output, reasons and comments, and a
// posted or imported score's reason. A session with a capture-off trace keeps none either. The same writes on a trace
// with capture on keep them.
func TestCaptureOffTraceKeepsNoLaterText(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	spans, rows := agentRun("demo") // traceT, its root in session sess-42
	putTrace(t, st, spans, rows)
	on := sumSpan("demo", 9, "00f067aa0ba90209", "", "kept", 0, 10)
	on.TraceID, on.SessionID = onTrace, "sess-on"
	putTrace(t, st, []core.SpanRecord{on}, nil)
	refresh(t, st, 2)
	started := putMedia(t, st, "demo", traceT, sumRoot, time.Now(), time.Now().Add(time.Hour)) // started while capture was on
	// A later request turned traceT capture off.
	exec(t, st, `UPDATE spans SET capture_off = true, has_text = false WHERE project = 'demo' AND trace_id = $1`, traceT)

	// A gateway call's text, queued while the call ran.
	gwOff, gwOn := core.NewID(), core.NewID()
	for _, c := range []core.Capture{{CallID: gwOff, TraceID: traceT}, {CallID: gwOn, TraceID: onTrace}} {
		c.Project, c.Operation, c.CreatedAt, c.ExpiresAt = "demo", "support.reply", time.Now(), time.Now().Add(time.Hour)
		if err := st.PutCapture(ctx, c, []byte("req"), []byte("resp")); err != nil {
			t.Fatalf("PutCapture: %v", err)
		}
	}
	for id, want := range map[string]int{gwOff: 0, gwOn: 1} {
		if n := delCount(t, st, `captures WHERE call_id = $1::uuid`, id); n != want {
			t.Errorf("capture of a call of trace %s: %d stored, want %d", map[string]string{gwOff: traceT, gwOn: onTrace}[id], n, want)
		}
	}

	// Media: a start, and the bytes of the start made while capture was on.
	media := func(trace, body string) error {
		sum := sha256.Sum256([]byte(body))
		_, _, err := st.PutMedia(ctx, core.TraceMedia{Project: "demo", TraceID: trace, ContentType: "image/png", Size: int64(len(body)),
			SHA256: hex.EncodeToString(sum[:]), Source: core.MediaSourceUpload, ExpiresAt: time.Now().Add(time.Hour)}, nil)
		return err
	}
	if err := media(traceT, "off"); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("PutMedia on the capture-off trace: %v, want ErrInvalid", err)
	}
	if err := media(onTrace, "on"); err != nil {
		t.Errorf("PutMedia on the capture-on trace: %v", err)
	}
	if err := st.MarkMediaUploaded(ctx, "demo", started, []byte("sealed"), time.Now()); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("MarkMediaUploaded on the capture-off trace: %v, want ErrInvalid", err)
	}
	if n := delCount(t, st, `trace_media WHERE project = 'demo' AND trace_id = $1 AND (id <> $2::uuid OR data IS NOT NULL)`, traceT, started); n != 0 {
		t.Errorf("%d media rows or bytes of the capture-off trace stored", n)
	}

	// An online trace run and a session run, each scoring a capture-off and a capture-on target.
	run := traceRun(t, st)
	results := []core.EvalResult{evalResult(run, "t-off", traceT, ""), evalResult(run, "t-on", onTrace, ""),
		evalResult(run, "s-off", "", "sess-42"), evalResult(run, "s-on", "", "sess-on")}
	if _, err := st.PutResults(ctx, keys, results); err != nil {
		t.Fatalf("PutResults: %v", err)
	}
	pair := func(r core.EvalResult) core.Score {
		return core.Score{Project: "demo", RunID: run.ID, ResultID: r.ID, TraceID: r.TraceID, SessionID: r.SessionID, Name: "pair",
			Source: core.ScoreSourceJudge, State: core.StateScored, Value: fptr(1), Reason: "the first answer quotes the user"}
	}
	if err := st.PutScores(ctx, keys, []core.Score{pair(results[0]), pair(results[1])}); err != nil {
		t.Fatalf("PutScores: %v", err)
	}
	upsertScores(t, st, keys, posted(traceT, ""), posted(onTrace, ""), posted("", "sess-42"), posted("", "sess-on"))
	for what, c := range map[string]struct {
		sql  string
		arg  string
		want int
	}{
		"outputs on the capture-off trace":   {`eval_results WHERE project = 'demo' AND trace_id = $1 AND output IS NOT NULL`, traceT, 0},
		"outputs on the capture-on trace":    {`eval_results WHERE project = 'demo' AND trace_id = $1 AND output IS NOT NULL`, onTrace, 1},
		"outputs on the capture-off session": {`eval_results WHERE project = 'demo' AND session_id = $1 AND output IS NOT NULL`, "sess-42", 0},
		"outputs on the capture-on session":  {`eval_results WHERE project = 'demo' AND session_id = $1 AND output IS NOT NULL`, "sess-on", 1},
		"scores on the capture-off trace":    {`eval_scores WHERE project = 'demo' AND trace_id = $1`, traceT, 3},
		"text on the capture-off trace": {`eval_scores WHERE project = 'demo' AND trace_id = $1 AND (reason IS NOT NULL OR comment IS NOT NULL)`,
			traceT, 0},
		"text on the capture-on trace": {`eval_scores WHERE project = 'demo' AND trace_id = $1 AND reason IS NOT NULL AND comment IS NOT NULL`,
			onTrace, 2},
		"scores on the capture-off session": {`eval_scores WHERE project = 'demo' AND session_id = $1`, "sess-42", 2},
		"text on the capture-off session": {`eval_scores WHERE project = 'demo' AND session_id = $1 AND (reason IS NOT NULL OR comment IS NOT NULL)`,
			"sess-42", 0},
		"text on the capture-on session": {`eval_scores WHERE project = 'demo' AND session_id = $1 AND reason IS NOT NULL`, "sess-on", 2},
	} {
		if n := delCount(t, st, c.sql, c.arg); n != c.want {
			t.Errorf("%s: %d, want %d", what, n, c.want)
		}
	}
}

// traceRun is a running trace_online run of project demo.
func traceRun(t *testing.T, st *store.PG) *core.EvalRun {
	t.Helper()
	run := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindTraceOnline, Suite: "s", Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}}, Executor: core.ExecutorServer,
		Status: core.RunRunning, CapUSD: 1, CreatedBy: "admin", CreatedByKind: "key"}
	if err := st.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return run
}

// evalResult is run's result on a trace or a session: its answer as the output, and a judge's score whose reason and
// comment quote the user.
func evalResult(run *core.EvalRun, caseID, trace, session string) core.EvalResult {
	return core.EvalResult{ID: core.ResultID(run.ID, caseID, "stable", 0), RunID: run.ID, Project: run.Project, CaseID: caseID,
		Candidate: "stable", Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored, TraceID: trace, SessionID: session,
		Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "your refund for march is on its way"}}},
		Scores: []core.Score{{Name: "helpful", Source: core.ScoreSourceJudge, State: core.StateScored, Value: fptr(0),
			Reason: "the user wrote their card number", Comment: "quotes the user"}}}
}

// posted is a feedback score on a trace or a session whose reason and comment quote the user.
func posted(trace, session string) core.Score {
	sc := targetScore(trace, "", session, "feedback")
	sc.Reason, sc.Comment = "the user wrote their card number", "quotes the user"
	return sc
}

// An online trace eval runs once a trace has settled, so the span that turns the trace capture off can come after the
// eval stored the trace's answer as its output and a judge's reason. They go when that span is stored, with those of
// a session eval of the trace's session and of a posted score; the scores stay. Another trace's stay too.
func TestCaptureOffClearsEvalTextStoredBefore(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	spans, rows := agentRun("demo") // traceT, its root in session sess-42
	putTrace(t, st, spans, rows)
	run := traceRun(t, st)
	if _, err := st.PutResults(ctx, keys, []core.EvalResult{evalResult(run, "t", traceT, ""), evalResult(run, "s", "", "sess-42"),
		evalResult(run, "o", onTrace, "")}); err != nil {
		t.Fatal(err)
	}
	upsertScores(t, st, keys, posted(traceT, ""), posted("", "sess-42"))

	late := sumSpan("demo", 8, "00f067aa0ba90208", sumRoot, "invoke_agent", 2000, 2100)
	late.CaptureOff, late.HasText = true, false
	if _, err := st.PutSpans(ctx, []core.SpanRecord{late}, nil); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		sql  string
		want int
	}{
		"outputs":                 {`eval_results WHERE project = 'demo' AND (trace_id = $1 OR session_id = 'sess-42') AND output IS NOT NULL`, 0},
		"reasons and comments":    {`eval_scores WHERE project = 'demo' AND (trace_id = $1 OR session_id = 'sess-42') AND (reason IS NOT NULL OR comment IS NOT NULL)`, 0},
		"scores":                  {`eval_scores WHERE project = 'demo' AND (trace_id = $1 OR session_id = 'sess-42')`, 4},
		"the other trace's texts": {`eval_results r JOIN eval_scores e ON e.result_id = r.id WHERE r.project = 'demo' AND r.trace_id <> $1 AND r.trace_id IS NOT NULL AND r.output IS NOT NULL AND e.reason IS NOT NULL`, 1},
	} {
		if n := delCount(t, st, c.sql, traceT); n != c.want {
			t.Errorf("%s: %d, want %d", what, n, c.want)
		}
	}
}

// Two requests of one trace write their spans one after the other, each under the trace's lock, and the later one
// sees the earlier's capture off. A span whose request decided capture on before another request stored the trace's
// capture-off span is stored with capture off, through the filter, and its text is deleted; a capture-off span stored
// after a request stored spans of the trace with capture on takes them through capture off, their text and the trace's
// media with them. A capture of a trace another request holds is not stored and answers ErrBusy, for the writer to try
// again.
func TestPutSpansDecidesCaptureOffUnderTheTraceLock(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	const userText = "my invoice for march is wrong please refund"
	filter := func(r *core.SpanRecord) {
		r.Name, r.Attributes = r.Type, map[string]string{}
		r.DroppedAttributes++
	}
	// span is a span of trace with the user's text in its name and an attribute, and its text stored.
	span := func(trace string, n int, off bool) core.SpanRecord {
		r := minimalSpan("demo", n)
		r.TraceID, r.Name, r.Attributes, r.HasText, r.CaptureOff = trace, userText, map[string]string{"app.note": userText}, true, off
		if off {
			r.Name, r.Attributes, r.HasText = "invoke_agent", nil, false
		}
		return r
	}
	put := func(f func(*core.SpanRecord), spans ...core.SpanRecord) {
		t.Helper()
		if _, err := st.PutSpans(ctx, spans, f); err != nil {
			t.Fatalf("PutSpans: %v", err)
		}
	}
	text := func(trace string, ids ...string) {
		t.Helper()
		for _, id := range ids {
			c := core.Capture{CallID: id, Project: "demo", TraceID: trace, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
			if err := st.PutCapture(ctx, c, []byte("req"), []byte("resp")); err != nil {
				t.Fatal(err)
			}
		}
	}
	// clean reports what of trace keeps the user's text: spans not capture off or holding it, captures and media.
	clean := func(trace string, ids ...string) {
		t.Helper()
		for what, n := range map[string]int{
			"spans with capture on or the user's text": delCount(t, st, `spans s WHERE s.project = 'demo' AND s.trace_id = $1
				AND (NOT s.capture_off OR s.has_text OR to_jsonb(s)::text LIKE '%invoice%')`, trace),
			"captures": delCount(t, st, `captures WHERE call_id = ANY($1::uuid[])`, ids),
			"media":    delCount(t, st, `trace_media WHERE project = 'demo' AND trace_id = $1`, trace),
		} {
			if n != 0 {
				t.Errorf("trace %s: %d %s, want none", trace, n, what)
			}
		}
	}

	t.Run("a span decided before the trace turned off", func(t *testing.T) {
		const trace = "2222222222222222222222222222222a"
		late := span(trace, 1, false)
		text(trace, late.ID) // its request queued its text while capture looked on, and the writer stored it
		put(filter, span(trace, 2, true))
		put(filter, late) // the request decided capture on before the capture-off span was stored
		clean(trace, late.ID)
		got, err := st.TraceSpans(ctx, "demo", trace)
		if err != nil || len(got) != 2 {
			t.Fatalf("TraceSpans: %d %v", len(got), err)
		}
		for _, r := range got {
			if r.SpanID == late.SpanID && (r.Name != r.Type || len(r.Attributes) != 0 || r.DroppedAttributes != 1) {
				t.Errorf("the late span was not stored through the filter: %+v", r)
			}
		}
	})

	t.Run("a capture-off span after spans stored with capture on", func(t *testing.T) {
		const trace = "2222222222222222222222222222222b"
		early := span(trace, 3, false)
		put(filter, early)
		text(trace, early.ID)
		putMedia(t, st, "demo", trace, early.SpanID, time.Now(), time.Now().Add(time.Hour))
		put(filter, span(trace, 4, true)) // no ApplyCaptureOff before it: another request stored early meanwhile
		clean(trace, early.ID)
	})

	t.Run("a gateway call's text stored before its row", func(t *testing.T) {
		const trace = "2222222222222222222222222222222e"
		_, rows := agentRun("demo")
		gw := rows[1] // the gateway call's first attempt
		gw.TraceID, gw.HasCapture = trace, true
		text(trace, gw.CallID)            // the capture writer stored the call's text before the ledger wrote its row
		put(filter, span(trace, 7, true)) // the trace turned capture off: no row of the call to find its text by yet
		if _, err := st.InsertCalls(ctx, []core.CallRow{gw}); err != nil {
			t.Fatal(err)
		}
		clean(trace, gw.CallID)
	})

	t.Run("the lock", func(t *testing.T) {
		const trace, other = "2222222222222222222222222222222c", "2222222222222222222222222222222d"
		// Another request of the trace holds its lock while it writes.
		tx, err := st.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := store.LockTracesForTest(ctx, tx, "demo", []string{trace}, false); err != nil {
			t.Fatal(err)
		}
		waiting := span(trace, 5, false)
		gw := core.NewID()
		gwText := core.Capture{CallID: gw, Project: "demo", TraceID: trace, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
		spansDone := make(chan error, 1)
		go func() { _, err := st.PutSpans(ctx, []core.SpanRecord{waiting}, filter); spansDone <- err }()
		put(filter, span(other, 6, false)) // another trace does not wait
		// A capture does not wait for the lock: the writer tries it again later.
		if err := st.PutCapture(ctx, gwText, []byte("req"), []byte("resp")); !errors.Is(err, core.ErrBusy) {
			t.Fatalf("PutCapture of a trace another request holds: %v, want ErrBusy", err)
		}
		select {
		case err := <-spansDone:
			t.Fatalf("PutSpans of a trace another request holds did not wait: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		// The other request stores the trace's capture-off span and commits.
		if _, err := tx.Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status,
			capture_off) VALUES ('demo', $1, '00000000000000ff', $2, 'invoke_agent', 'agent', 'internal', now(), now(), 'ok', true)`,
			trace, core.NewID()); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-spansDone; err != nil {
			t.Fatalf("after the other request: %v", err)
		}
		if err := st.PutCapture(ctx, gwText, []byte("req"), []byte("resp")); err != nil { // tried again
			t.Fatalf("PutCapture after the other request: %v", err)
		}
		clean(trace, waiting.ID, gw)
		if n := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND NOT capture_off`, other); n != 1 {
			t.Errorf("the other trace: %d spans with capture on, want 1", n)
		}
	})
}
