// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// A call of a trace holds the trace's text: an online call suite stores the call's answer as a result's output and a
// judge's reason that quotes the user, both keyed by the call alone, with no trace id. The span that turns the trace
// capture off clears them; a call result and score written after it keep no output and no reason; and one written by
// a process that does not check counts as left to clean, so the next cleanup of the trace clears it. A call of another
// trace keeps its text.
func TestCaptureOffClearsCallEvalText(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	spans, rows := agentRun("demo") // traceT; rows[1] and rows[2] are the attempts of a gateway call inside it
	putTrace(t, st, spans, rows)
	gw := rows[1].CallID
	other := rows[1] // a gateway call of a trace with capture on
	other.ID, other.CallID, other.TraceID = core.NewID(), core.NewID(), onTrace
	if _, err := st.InsertCalls(ctx, []core.CallRow{other}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutResults(ctx, keys, []core.EvalResult{callResult(callRun(t, st), gw), callResult(callRun(t, st), other.CallID)}); err != nil {
		t.Fatal(err)
	}

	late := sumSpan("demo", 8, "00f067aa0ba90208", sumRoot, "invoke_agent", 2000, 2100) // the agent span, capture off
	late.CaptureOff, late.HasText = true, false
	if _, err := st.PutSpans(ctx, []core.SpanRecord{late}, nil); err != nil {
		t.Fatal(err)
	}
	callText(t, st, "the call result and score stored before", gw, other.CallID, 1)

	// An online eval that read the call's text before the cleanup writes after it.
	if _, err := st.PutResults(ctx, keys, []core.EvalResult{callResult(callRun(t, st), gw), callResult(callRun(t, st), other.CallID)}); err != nil {
		t.Fatal(err)
	}
	posted := core.Score{Project: "demo", CallID: gw, Name: "feedback", Source: core.ScoreSourceFeedback, State: core.StateScored,
		Value: fptr(1), Reason: "the user wrote their card number", Comment: "quotes the user", ExternalID: "fb-1"}
	if _, err := st.UpsertCallScores(ctx, keys, []core.Score{posted}); err != nil {
		t.Fatal(err)
	}
	callText(t, st, "a call result and scores written after", gw, other.CallID, 2)

	// A process that does not check (an older version during a rolling upgrade) stores a call result's output again.
	exec(t, st, `UPDATE eval_results SET output = '\x01' WHERE project = 'demo' AND call_id = $1::uuid`, gw)
	if _, _, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT}, nil); err != nil {
		t.Fatal(err)
	}
	callText(t, st, "a call result an older process wrote", gw, other.CallID, 2)
}

// callText checks that the results and scores over call off keep no output, reason or comment, and that those over
// call on keep theirs, want of each.
func callText(t *testing.T, st *store.PG, when, off, on string, want int) {
	t.Helper()
	for what, c := range map[string]struct {
		sql  string
		call string
		want int
	}{
		"outputs of the capture-off trace's call": {`eval_results WHERE project = 'demo' AND call_id = $1::uuid AND output IS NOT NULL`, off, 0},
		"reasons and comments on the capture-off trace's call": {`eval_scores WHERE project = 'demo' AND call_id = $1::uuid
			AND (reason IS NOT NULL OR comment IS NOT NULL)`, off, 0},
		"results of the capture-off trace's call": {`eval_results WHERE project = 'demo' AND call_id = $1::uuid`, off, want},
		"outputs of the other trace's call":       {`eval_results WHERE project = 'demo' AND call_id = $1::uuid AND output IS NOT NULL`, on, want},
		"reasons on the other trace's call":       {`eval_scores WHERE project = 'demo' AND call_id = $1::uuid AND reason IS NOT NULL`, on, want},
	} {
		if n := delCount(t, st, c.sql, c.call); n != c.want {
			t.Errorf("%s: %s: %d, want %d", when, what, n, c.want)
		}
	}
}

// callRun is a running online run of project demo over calls.
func callRun(t *testing.T, st *store.PG) *core.EvalRun {
	t.Helper()
	run := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindOnline, Suite: "s", Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}}, Executor: core.ExecutorServer,
		Status: core.RunRunning, CapUSD: 1, CreatedBy: "admin", CreatedByKind: "key"}
	if err := st.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return run
}

// callResult is run's result over a call, as an online call suite writes it: the call id is its case id and its call
// id, its output the call's recorded answer, and a judge's score on the call whose reason and comment quote the user.
func callResult(run *core.EvalRun, callID string) core.EvalResult {
	return core.EvalResult{ID: core.ResultID(run.ID, callID, "stable", 0), RunID: run.ID, Project: run.Project, CaseID: callID,
		CallID: callID, Candidate: "stable", Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored,
		Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "your refund for march is on its way"}}},
		Scores: []core.Score{{Name: "helpful", CallID: callID, Source: core.ScoreSourceJudge, State: core.StateScored, Value: fptr(0),
			Reason: "the user wrote their card number", Comment: "quotes the user"}}}
}

// countSpanUpdates installs a trigger that records, per transaction, the spans and capture-off records each UPDATE
// statement changes, in span_updates (table, transaction id, rows).
func countSpanUpdates(t *testing.T, st *store.PG) {
	t.Helper()
	exec(t, st, `CREATE TABLE span_updates (tbl text, xid bigint, n bigint)`)
	exec(t, st, `CREATE FUNCTION note_span_updates() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO span_updates SELECT TG_TABLE_NAME, txid_current(), count(*) FROM changed;
			RETURN NULL;
		END $$`)
	for _, table := range []string{"spans", "capture_off_traces"} {
		exec(t, st, `CREATE TRIGGER note_updates AFTER UPDATE ON `+table+`
			REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_span_updates()`)
	}
}

// A big trace that turns capture off is cleaned in transactions of at most 1,000 spans. The request that turns it off
// stores its spans and answers, even when its time runs out before the cleanup is done; until the job finishes the
// cleanup, every later write of the trace's text already finds it capture off. On a store that rewrote the whole trace
// in the request's one transaction, the request failed, and so did every retry of it.
func TestCaptureOffCleansABigTraceInBatches(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	const n, userText = 2500, "my invoice for march is wrong please refund"
	early := make([]core.SpanRecord, n)
	for i := range early {
		early[i] = minimalSpan("demo", i)
		early[i].Name, early[i].Attributes, early[i].HasText = userText, map[string]string{"app.note": userText}, true
	}
	if _, err := st.PutSpans(ctx, early, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []core.SpanRecord{early[0], early[n-1]} {
		putCapture(t, st, "demo", r.ID)
	}
	countSpanUpdates(t, st)

	// Another transaction holds the trace's last spans, so the cleanup cannot finish while the request lasts.
	hold, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM spans WHERE project = 'demo' AND trace_id = $1 ORDER BY span_id DESC
		LIMIT 100 FOR UPDATE`, traceT); err != nil {
		t.Fatal(err)
	}
	off := minimalSpan("demo", n)
	off.Name, off.CaptureOff = "invoke_agent", true
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	stored, err := st.PutSpans(reqCtx, []core.SpanRecord{off}, nil)
	cancel()
	if err != nil || stored != 1 {
		t.Fatalf("PutSpans of the span that turns the trace capture off: %d stored, %v; want 1 and no error", stored, err)
	}
	if pending, err := st.PendingCaptureOff(ctx, 10); err != nil || len(pending["demo"]) != 1 || pending["demo"][0] != traceT {
		t.Fatalf("PendingCaptureOff: %v %v, want the trace", pending, err)
	}
	if left := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND NOT capture_off`, traceT); left == 0 || left == n {
		t.Errorf("%d of %d spans left with capture on while the request lasted, want some cleaned and some left", left, n)
	}
	// The trace is capture off for every later write meanwhile.
	gw := core.NewID()
	if err := st.PutCapture(ctx, core.Capture{CallID: gw, Project: "demo", TraceID: traceT, CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Hour)}, []byte("req"), []byte("resp")); err != nil {
		t.Fatal(err)
	}
	if delCount(t, st, `captures WHERE call_id = $1::uuid`, gw) != 0 {
		t.Error("a gateway call's text was stored on the trace while its cleanup was pending")
	}

	// The job finishes the cleanup once the other transaction ends.
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	pending, err := st.PendingCaptureOff(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ApplyCaptureOff(ctx, "demo", pending["demo"], nil); err != nil {
		t.Fatalf("the job's ApplyCaptureOff: %v", err)
	}
	for what, c := range map[string]struct {
		sql  string
		args []any
	}{
		"spans with capture on or the user's text": {`spans s WHERE s.project = 'demo' AND s.trace_id = $1
			AND (NOT s.capture_off OR s.has_text OR to_jsonb(s)::text LIKE '%invoice%')`, []any{traceT}},
		"captures":        {`captures WHERE call_id = ANY($1::uuid[])`, []any{[]string{early[0].ID, early[n-1].ID}}},
		"pending records": {`capture_off_traces WHERE pending`, nil},
	} {
		if got := delCount(t, st, c.sql, c.args...); got != 0 {
			t.Errorf("%s: %d, want none", what, got)
		}
	}
	var total int
	if err := st.Pool().QueryRow(ctx, `SELECT coalesce(sum(n), 0) FROM span_updates WHERE tbl = 'spans'`).Scan(&total); err != nil || total != n {
		t.Errorf("spans rewritten: %d (%v), want each of the %d once", total, err, n)
	}
	var biggest int
	if err := st.Pool().QueryRow(ctx, `SELECT coalesce(max(s), 0) FROM (SELECT sum(n) AS s FROM span_updates
		WHERE tbl = 'spans' GROUP BY xid) x`).Scan(&biggest); err != nil || biggest > 1000 {
		t.Errorf("the largest cleanup transaction rewrote %d spans (%v), want at most 1,000", biggest, err)
	}
}

// A trace that is capture off from its first span costs its later requests no rewrite: the first request records the
// trace, finds nothing stored before it, and is done, and each of the next 100 requests, whether its spans came with
// capture on or off, updates no stored span and no record.
func TestCaptureOffFromTheFirstSpanRewritesNothingLater(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	countSpanUpdates(t, st)
	first := minimalSpan("demo", 0)
	first.Name, first.CaptureOff = "invoke_agent", true
	if _, err := st.PutSpans(ctx, []core.SpanRecord{first}, nil); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := st.Pool().QueryRow(ctx, `SELECT coalesce(sum(n), 0) FROM span_updates`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 100; i++ {
		r := minimalSpan("demo", i)
		if i%2 == 0 { // its request decided capture before the trace turned capture off
			r.Name, r.HasText = fmt.Sprintf("my invoice %d is wrong", i), true
		} else { // its request read the trace capture off: ingest kept only names
			r.Name, r.CaptureOff = "execute_tool", true
		}
		if _, err := st.PutSpans(ctx, []core.SpanRecord{r}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var after int
	if err := st.Pool().QueryRow(ctx, `SELECT coalesce(sum(n), 0) FROM span_updates`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("the 100 later requests updated %d rows, want none", after-before)
	}
	if n := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND (NOT capture_off OR has_text OR name LIKE '%invoice%')`,
		traceT); n != 0 {
		t.Errorf("%d later spans kept capture on or the user's text", n)
	}
	if n := delCount(t, st, `capture_off_traces WHERE project = 'demo' AND trace_id = $1 AND NOT pending`, traceT); n != 1 {
		t.Errorf("the trace's record: %d done, want 1", n)
	}
}
