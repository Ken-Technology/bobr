// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The summaries stored before root_status existed are read and rebuilt by the job observability.traces
// (ScanTraceSummaries, then RefreshTraces). These tests are about what that rebuild must not do to an installation
// that upgrades.

// beforeRootStatus puts the database where an upgrade leaves one that held traces: every summary without its
// root_status and first_failed_step, and the scan at its start.
func beforeRootStatus(t *testing.T, st *store.PG) {
	t.Helper()
	ctx := context.Background()
	for _, sql := range []string{
		`UPDATE traces SET root_status = '', first_failed_step = ''`,
		`DELETE FROM traces_summary_scan`,
		`INSERT INTO traces_summary_scan VALUES ('', '')`,
	} {
		if _, err := st.Pool().Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

func summaryCount(t *testing.T, st *store.PG, where string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM traces WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatalf("count of traces where %s: %v", where, err)
	}
	return n
}

// One summary that cannot be rebuilt is the job's error in the round that reads it, and does not stop the scan. The
// scan does not mark it again: it keeps its empty root_status, and the marks of the traces coming in never wait
// behind it. A mark that came back each time, as before, would be one more in the shared queue for every summary of
// the installation that cannot be rebuilt.
func TestSummaryScanGoesPastATraceThatFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st := testdb.Store(t)
	// More settled traces than one read of the scan takes, each one root span and its summary.
	const n = traces.ScanBatch + 5
	if _, err := st.Pool().Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
		SELECT 'demo', lpad(to_hex(i), 32, '0'), lpad(to_hex(i), 16, '0'), gen_random_uuid(), 'checkout', 'span', 'internal', now(), now(), 'ok'
		FROM generate_series(1, $1::int) AS i`, n); err != nil {
		t.Fatal(err)
	}
	refresh(t, st, n)
	beforeRootStatus(t, st)
	// The first one the scan reads cannot be rebuilt: a metadata value that is no string, so its span does not read.
	broken := fmt.Sprintf("%032x", 1)
	if _, err := st.Pool().Exec(ctx, `UPDATE spans SET trace_metadata = '{"plan": 1}' WHERE trace_id = $1`, broken); err != nil {
		t.Fatal(err)
	}

	var failed error
	for round := 1; scanLeft(t, st) > 0 || dirtyMarks(t, st) != 0; round++ {
		if round > 6 {
			t.Fatalf("after %d rounds the scan is not done (%d left to start from) or marks wait (%d): a round answered %v",
				round-1, scanLeft(t, st), dirtyMarks(t, st), failed)
		}
		if err := traces.RefreshRound(ctx, st); err != nil {
			if failed != nil {
				t.Fatalf("round %d answered %v: the trace that cannot be rebuilt was marked again", round, err)
			}
			failed = err
		}
	}
	var some *core.TraceRefreshError
	if failed == nil || !strings.Contains(failed.Error(), broken) || !errors.As(failed, &some) || some.Failed != 1 {
		t.Fatalf("the rounds answered %v, want the error of trace %s, one trace failed", failed, broken)
	}
	// Every other summary has its root_status, the ones after the first batch too; the broken one keeps none.
	if unset := summaryCount(t, st, `root_status = ''`); unset != 1 {
		t.Fatalf("%d summaries have no root_status, want only the one that cannot be rebuilt", unset)
	}
	if got := summaryCount(t, st, `root_status = 'ok'`); got != n-1 {
		t.Fatalf("%d summaries have root_status ok, want %d", got, n-1)
	}
	// Nothing reads it again, so the job is quiet from here on.
	if err := traces.RefreshRound(ctx, st); err != nil {
		t.Fatalf("a round after the scan ended answered %v, want nothing left to do", err)
	}
	// A new span of that trace marks it as any trace: while it still cannot be rebuilt, the mark is not put back.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO traces_dirty (project, trace_id) VALUES ('demo', $1)`, broken); err != nil {
		t.Fatal(err)
	}
	if n, err := st.RefreshTraces(ctx, 1000); n != 1 || err == nil || dirtyMarks(t, st) != 0 {
		t.Fatalf("the trace marked again: %d %v, %d marks left; want 1, its error and none", n, err, dirtyMarks(t, st))
	}
	// Once it reads, its next mark rebuilds it, with its root_status.
	if _, err := st.Pool().Exec(ctx, `UPDATE spans SET trace_metadata = '{}' WHERE trace_id = $1`, broken); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO traces_dirty (project, trace_id) VALUES ('demo', $1)`, broken); err != nil {
		t.Fatal(err)
	}
	refresh(t, st, 1)
	if unset := summaryCount(t, st, `root_status = ''`); unset != 0 {
		t.Fatalf("%d summaries have no root_status after the trace was marked and rebuilt, want none", unset)
	}
}

// scanLeft is 1 while the scan of the summaries stored before root_status has a key to go on from, 0 once it ended.
func scanLeft(t *testing.T, st *store.PG) (left int) {
	t.Helper()
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM traces_summary_scan`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	return left
}

// A project whose settings do not decode has more summaries stored before root_status than one RefreshTraces call
// takes marks, and none of them can be rebuilt. The scan goes past them all and rebuilds the summaries after them,
// and a trace that comes in meanwhile is summarized in the round that finds its mark. Before, each failed summary
// was marked again: once 1000 such marks waited, every round took them, failed and ended before the scan, for good,
// and a trace coming in waited behind them.
func TestSummaryScanGoesPastAProjectThatFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	st := testdb.Store(t)
	newProject(t, st, "broken")
	newProject(t, st, "demo")
	const n, after = traces.RefreshLimit + 5, 5
	settled := func(project string, count int) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
			SELECT $1, lpad(to_hex(i), 32, '0'), lpad(to_hex(i), 16, '0'), gen_random_uuid(), 'checkout', 'span', 'internal', now(), now(), 'ok'
			FROM generate_series(1, $2::int) AS i`, project, count); err != nil {
			t.Fatal(err)
		}
	}
	// The broken project's summaries come first in key order, the healthy project's after them.
	settled("broken", n)
	settled("demo", after)
	refresh(t, st, traces.RefreshLimit)
	refresh(t, st, n+after-traces.RefreshLimit)
	beforeRootStatus(t, st)
	if err := putObs(st, "broken", core.KindSettings, "project", `{"observability":{"traces":{"sample":1}}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = '{"observability": 5}' WHERE project = 'broken' AND kind = 'settings'`); err != nil {
		t.Fatal(err)
	}
	if _, err := traces.ProjectSettings(ctx, st, "broken"); err == nil {
		t.Fatal("the settings of the broken project read: the test shows nothing")
	}

	// A trace comes in each round, and that round summarizes it: its mark never waits behind the ones that fail.
	incoming := func(round int) string {
		t.Helper()
		id := fmt.Sprintf("%032x", 0xf000+round)
		if _, err := st.Pool().Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
			VALUES ('demo', $1, lpad(to_hex($2::int), 16, '0'), gen_random_uuid(), 'checkout', 'span', 'internal', now(), now(), 'ok')`,
			id, 0xf000+round); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// The round that reads the last batch ends there, so the next one rebuilds what that batch marked.
	failures, rounds := 0, 0
	for round := 1; scanLeft(t, st) > 0 || dirtyMarks(t, st) > 0; round++ {
		if round > 8 {
			t.Fatalf("after %d rounds the scan has not ended or marks wait: %d marks, and %d of the %d summaries after the broken project's have no root_status",
				round-1, dirtyMarks(t, st), summaryCount(t, st, `project = 'demo' AND root_status = ''`), after)
		}
		rounds = round
		id := incoming(round)
		roundErr := traces.RefreshRound(ctx, st)
		var some *core.TraceRefreshError
		if errors.As(roundErr, &some) {
			failures += some.Failed
		}
		if _, err := st.GetTrace(ctx, "demo", id); err != nil {
			t.Errorf("round %d: the trace that came in was not summarized in it: %v (the round answered %v)", round, err, roundErr)
		}
	}
	if failures == 0 {
		t.Fatal("no round answered a trace that failed")
	}
	// The scan reached the summaries after the broken project's, and nothing waits.
	if got := summaryCount(t, st, `project = 'demo' AND root_status = 'ok'`); got != after+rounds {
		t.Fatalf("%d summaries of the healthy project have their root_status, want the %d after the broken project's and the %d that came in",
			got, after, rounds)
	}
	if got := summaryCount(t, st, `project = 'broken' AND root_status = ''`); got != n {
		t.Fatalf("%d summaries of the broken project have no root_status, want all %d: nothing of it can be rebuilt", got, n)
	}
	if got := summaryCount(t, st, `project = 'broken'`); got != n {
		t.Fatalf("%d summaries of the broken project are left, want %d: the scan deletes nothing", got, n)
	}
	if marks := dirtyMarks(t, st); marks != 0 {
		t.Fatalf("%d marks wait after the scan, want none: a summary the scan could not rebuild is not marked again", marks)
	}
}

// The rebuild of a summary stored before root_status deletes nothing: a trace of calls with no stored span that was
// listed when its project kept every trace stays listed after an upgrade, though the project has since lowered its
// sample rate or turned tracing off. Those rules still decide for a trace that a new call marks.
func TestSummaryScanDeletesNothing(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	const n = 20
	traceID := func(i int) string { return fmt.Sprintf("%032x", 0xc0+i) }
	call := func(i, attempt int, status string) core.CallRow {
		id := fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0xc000+i*16+attempt)
		return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: sumAt(i*10 + attempt),
			Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: status,
			CostSource: core.CostPriceTable, LatencyMS: 200, TraceID: traceID(i), ParentSpanID: sumRoot,
			CacheStatus: core.CacheOff, Lane: core.LaneSync, Payer: core.PayerOperator, Source: "gateway"}
	}
	// What the app sent while the project kept every trace: calls made inside its own spans, and no span.
	var rows []core.CallRow
	dropped := 0
	for i := range n {
		status := "ok"
		if i == 3 {
			status = "error"
		}
		rows = append(rows, call(i, 0, status))
		if !traces.SampleKeeps(traceID(i), 0.1) {
			dropped++
		}
	}
	if dropped == 0 {
		t.Fatal("sample 0.1 keeps every trace of the test: it shows nothing")
	}
	putTrace(t, st, nil, rows)
	refresh(t, st, n)
	if got := summaryCount(t, st, `project = 'demo' AND spans = 0 AND calls = 1`); got != n {
		t.Fatalf("%d summaries stored at sample 1, want %d", got, n)
	}

	scan := func() {
		t.Helper()
		// A few summaries a read, each batch rebuilt before the next, as the job does.
		for done := false; !done; {
			var err error
			if done, err = st.ScanTraceSummaries(ctx, 7); err != nil {
				t.Fatal(err)
			}
			if _, err := st.RefreshTraces(ctx, 1000); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, settings := range []string{`{"observability":{"traces":{"sample":0.1}}}`, `{"observability":{"traces":{"disabled":true}}}`} {
		if err := putObs(st, "demo", core.KindSettings, "project", settings); err != nil {
			t.Fatal(err)
		}
		beforeRootStatus(t, st)
		scan()
		if got := summaryCount(t, st, `project = 'demo'`); got != n {
			t.Fatalf("with %s: %d summaries after the scan, want all %d", settings, got, n)
		}
		if got := summaryCount(t, st, `root_status = 'ok'`); got != n-1 {
			t.Fatalf("with %s: %d summaries have root_status ok, want %d", settings, got, n-1)
		}
		if s := getTrace(t, st, "demo", traceID(3)); s.RootStatus != core.SpanStatusError || s.Calls != 1 {
			t.Fatalf("with %s: the trace whose call failed is %+v, want root_status error", settings, s)
		}
		if dirtyMarks(t, st) != 0 {
			t.Fatalf("with %s: marks left after the scan", settings)
		}
	}

	gone := func(i int, when string) {
		t.Helper()
		if _, err := st.GetTrace(ctx, "demo", traceID(i)); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("%s: %v, want its summary gone", when, err)
		}
	}
	// Tracing is still off. A trace that a new call marks is summarized by the rules of today: it leaves the list.
	putTrace(t, st, nil, []core.CallRow{call(0, 1, "ok")})
	refresh(t, st, 1)
	gone(0, "a new call of a trace summarized since the upgrade, tracing off")
	// So does one whose summary the scan has not read yet: its mark is the call's, not the scan's.
	beforeRootStatus(t, st)
	putTrace(t, st, nil, []core.CallRow{call(1, 1, "ok")})
	refresh(t, st, 1)
	gone(1, "a new call of a trace the scan has not read yet, tracing off")
	// The scan then keeps the rest, and the two that left stay out.
	scan()
	if got := summaryCount(t, st, `project = 'demo' AND root_status <> ''`); got != n-2 {
		t.Fatalf("%d summaries after the calls and the scan, want %d", got, n-2)
	}
}
