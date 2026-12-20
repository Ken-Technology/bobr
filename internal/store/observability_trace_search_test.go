// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// searchStore is a test store with projects demo and other.
func searchStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	exec(t, st, `INSERT INTO projects (name) VALUES ('demo'), ('other') ON CONFLICT DO NOTHING`)
	return st
}

func countOf(t *testing.T, st *store.PG, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// putCaptures stores a capture of project under each id, kept a day.
func putCaptures(t *testing.T, st *store.PG, project string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		c := core.Capture{CallID: id, Project: project, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(24 * time.Hour)}
		if err := st.PutCapture(context.Background(), c, []byte{1}, []byte{2}); err != nil {
			t.Fatal(err)
		}
	}
}

// listText answers the trace ids and summaries of demo's list filtered by q (the list's keys).
func listText(t *testing.T, st *store.PG, q string) ([]string, []core.TraceSummary) {
	t.Helper()
	f, err := traces.ParseListWhere(q)
	if err != nil {
		t.Fatal(err)
	}
	page, _, err := st.ListTraces(context.Background(), "demo", core.TraceFilter{Where: f})
	if err != nil {
		t.Fatalf("ListTraces %q: %v", q, err)
	}
	ids := []string{}
	for _, s := range page {
		ids = append(ids, s.TraceID)
	}
	return ids, page
}

// An index row is found by the matches and the list, hidden at once when its capture expires, and deleted with
// its capture; a row whose capture is gone is not written and does not fail the others.
func TestTraceTextRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	spans, rows := agentRun("demo")
	putTrace(t, st, spans, rows)
	refresh(t, st, 1)
	tool, gw := spans[1], rows[1].CallID
	putCaptures(t, st, "demo", tool.ID, gw)
	n, err := st.PutTraceText(ctx, []core.TraceTextRow{
		{CaptureID: tool.ID, Project: "demo", TraceID: traceT, SpanID: tool.SpanID, Input: "order id 1234", Output: "status shipped"},
		{CaptureID: gw, Project: "demo", TraceID: traceT, CallID: gw, Operation: "support.reply", Input: "say hi", Output: "hello"},
		{CaptureID: "0190a000-0000-7000-8000-0000000000ff", Project: "demo", TraceID: traceT, Input: "gone"},
	})
	if err != nil || n != 2 {
		t.Fatalf("PutTraceText: %d %v, want 2", n, err)
	}

	got, err := st.TraceTextMatches(ctx, "demo", []string{traceT}, []core.TextTerm{{Side: core.TextKeyText, Words: []string{"shipped"}},
		{Side: core.TextKeyInput, Words: []string{"hi"}}})
	want := []core.TraceTextMatch{{SpanID: tool.SpanID, Name: "execute_tool lookup_order", Side: core.TextSideOutput},
		{CallID: gw, Name: "support.reply", Side: core.TextSideInput}}
	if err != nil || !reflect.DeepEqual(got[traceT], want) {
		t.Fatalf("matches %+v %v, want %+v", got, err, want)
	}
	ids, page := listText(t, st, "text:shipped")
	if !slices.Equal(ids, []string{traceT}) || !reflect.DeepEqual(page[0].Matches, want[:1]) {
		t.Fatalf("text:shipped: %v %+v", ids, page)
	}
	if ids, _ := listText(t, st, `output:"status shipped" -input:hello`); !slices.Equal(ids, []string{traceT}) {
		t.Fatalf("a phrase and a negation: %v", ids)
	}
	for _, q := range []string{"input:shipped", `text:"shipped status"`, "-text:shipped", "text:gone"} {
		if ids, _ := listText(t, st, q); len(ids) != 0 {
			t.Errorf("%s: %v, want none", q, ids)
		}
	}

	exec(t, st, `UPDATE captures SET expires_at = now() - interval '1 hour' WHERE call_id = $1`, tool.ID)
	if ids, _ := listText(t, st, "text:shipped"); len(ids) != 0 {
		t.Fatalf("expired capture: %v, want none", ids)
	}
	if _, err := st.DeleteExpiredCaptures(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_index WHERE capture_id = $1`, tool.ID); n != 0 {
		t.Fatalf("%d index rows after the capture purge, want 0", n)
	}
}

// ClaimTextDirty answers 500 marks and then the rest, oldest first, each with its owner joined. A call outside a
// trace is Found with no trace, so the job drops it rather than waiting for an owner; a model-call span is
// sensitive when its row is.
func TestClaimTextDirty(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	spans, rows := agentRun("demo")
	outside := rows[1]
	outside.ID, outside.CallID, outside.ParentSpanID = "0190a000-0000-7000-8000-0000000000c1", "0190a000-0000-7000-8000-0000000000c1", ""
	secret := rows[1]
	secret.ID, secret.CallID, secret.Sensitive = "0190a000-0000-7000-8000-0000000000d1", "0190a000-0000-7000-8000-0000000000d1", true
	zdrModel := sumSpan("demo", 0xa2, "00f067aa0ba902a2", sumRoot, "chat", 950, 990)
	zdrModel.Type, zdrModel.Operation, zdrModel.CallID = core.SpanTypeGeneration, "chat", zdrModel.ID
	zdrRow := rows[0]
	zdrRow.ID, zdrRow.CallID, zdrRow.Privacy = zdrModel.ID, zdrModel.ID, "zdr"
	putTrace(t, st, append(spans, zdrModel), append(rows, outside, secret, zdrRow))
	tool, model, gw := spans[1], spans[3], rows[1].CallID
	for i, id := range []string{tool.ID, model.ID, gw, outside.CallID, secret.CallID, "0190a000-0000-7000-8000-0000000000e1", zdrModel.ID} {
		exec(t, st, `INSERT INTO trace_text_dirty (capture_id, project, marked_at) VALUES ($1, 'demo', now() - interval '1 day' + $2::float8 * interval '1 second')`, id, i)
	}
	owners, err := st.ClaimTextDirty(ctx, 10)
	if err != nil || len(owners) != 7 {
		t.Fatalf("claim: %d %v", len(owners), err)
	}
	for i := range owners {
		owners[i].MarkedAt = time.Time{}
	}
	want := []core.TextOwner{
		{CaptureID: tool.ID, Project: "demo", Found: true, TraceID: traceT, SpanID: tool.SpanID, Operation: "execute_tool"},
		{CaptureID: model.ID, Project: "demo", Found: true, TraceID: traceT, SpanID: model.SpanID, CallID: model.CallID, Operation: "chat"},
		{CaptureID: gw, Project: "demo", Found: true, TraceID: traceT, CallID: gw, Operation: "support.reply"},
		{CaptureID: outside.CallID, Project: "demo", Found: true, CallID: outside.CallID, Operation: "support.reply"},
		{CaptureID: secret.CallID, Project: "demo", Found: true, TraceID: traceT, CallID: secret.CallID, Operation: "support.reply", Sensitive: true},
		{CaptureID: "0190a000-0000-7000-8000-0000000000e1", Project: "demo"},
		{CaptureID: zdrModel.ID, Project: "demo", Found: true, TraceID: traceT, SpanID: zdrModel.SpanID, CallID: zdrModel.CallID, Operation: "chat", Sensitive: true},
	}
	if !reflect.DeepEqual(owners, want) {
		t.Fatalf("owners\n%+v\nwant\n%+v", owners, want)
	}

	exec(t, st, `INSERT INTO trace_text_dirty (capture_id, project, marked_at)
		SELECT gen_random_uuid(), 'demo', now() - interval '1 hour' + g * interval '1 millisecond' FROM generate_series(1, 600) g`)
	first, err := st.ClaimTextDirty(ctx, core.TextIndexBatch)
	if err != nil || len(first) != 500 {
		t.Fatalf("first claim: %d %v, want 500", len(first), err)
	}
	second, err := st.ClaimTextDirty(ctx, core.TextIndexBatch)
	if err != nil || len(second) != 100 || !first[499].MarkedAt.Before(second[0].MarkedAt) ||
		!slices.IsSortedFunc(first, func(a, b core.TextOwner) int { return a.MarkedAt.Compare(b.MarkedAt) }) {
		t.Fatalf("second claim: %d %v, want the 100 newest", len(second), err)
	}
	if err := st.RequeueTextDirty(ctx, second[:3]); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_dirty WHERE marked_at = $1`, second[0].MarkedAt); n != 1 {
		t.Fatalf("a requeued mark kept its time: %d", n)
	}
}

// DeleteTraceText deletes at most limit rows of one project, only the listed operations and tenants when given;
// SyncTextSearch lists the projects that are on and takes the marks of the ones that are not.
func TestDeleteTraceTextAndSync(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	exec(t, st, `INSERT INTO captures (call_id, project, expires_at, request, response)
		SELECT gen_random_uuid(), CASE WHEN g <= 5 THEN 'other' ELSE 'demo' END, now() + interval '1 day', '\x00', '\x00'
		FROM generate_series(1, 10105) g`)
	exec(t, st, `INSERT INTO trace_text_index (capture_id, project, trace_id, operation, tenant, expires_at, input, output)
		SELECT call_id, project, 'tr', CASE WHEN n <= 30 THEN 'support.secret' ELSE 'support.reply' END,
		  CASE WHEN n BETWEEN 31 AND 50 THEN 't-zdr' ELSE '' END, expires_at, to_tsvector('simple', 'a'), to_tsvector('simple', 'b')
		FROM (SELECT *, row_number() OVER (PARTITION BY project ORDER BY call_id) AS n FROM captures) c`)
	if n, err := st.DeleteTraceText(ctx, "demo", []string{"support.secret"}, []string{"t-zdr"}, core.TextDeleteBatch); err != nil || n != 50 {
		t.Fatalf("sensitive rows: %d %v, want 50", n, err)
	}
	for _, want := range []int64{10000, 50, 0} {
		if n, err := st.DeleteTraceText(ctx, "demo", nil, nil, core.TextDeleteBatch); err != nil || n != want {
			t.Fatalf("every row: %d %v, want %d", n, err, want)
		}
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_index WHERE project = 'other'`); n != 5 {
		t.Fatalf("other's rows: %d, want 5", n)
	}

	if err := st.SyncTextSearch(ctx, map[string]bool{"demo": true, "other": false}); err != nil {
		t.Fatal(err)
	}
	putCaptures(t, st, "demo", "0190a000-0000-7000-8000-0000000000a1") // the trigger marks a listed project's capture
	putCaptures(t, st, "other", "0190a000-0000-7000-8000-0000000000a2")
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_dirty WHERE project = 'demo'`); n != 1 {
		t.Fatalf("demo's marks: %d, want 1", n)
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_dirty WHERE project = 'other'`); n != 0 {
		t.Fatalf("other's marks: %d, want 0 (not listed)", n)
	}
	if err := st.SyncTextSearch(ctx, map[string]bool{"other": true}); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_search_projects WHERE project = 'other' AND backfill_before IS NOT NULL`); n != 1 {
		t.Fatal("other is not listed with a backfill to do")
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_search_projects WHERE project = 'demo'`) +
		countOf(t, st, `SELECT count(*) FROM trace_text_dirty WHERE project = 'demo'`); n != 0 {
		t.Fatalf("demo is still listed or marked: %d", n)
	}
}

// MarkTextBackfill marks 1,000 owners a call, newest first, never a sensitive one, and answers done when fewer
// were left.
func TestMarkTextBackfill(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	var spans []core.SpanRecord
	for i := range 1502 {
		s := sumSpan("demo", 0x1000+i, fmt.Sprintf("%016x", 0x1000+i), "", "step", i, i+1)
		s.Sensitive = i >= 1500
		spans = append(spans, s)
	}
	if _, err := st.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	exec(t, st, `INSERT INTO captures (call_id, project, expires_at, request, response)
		SELECT id, project, now() + interval '1 day', '\x00', '\x00' FROM spans`)
	if done, err := st.MarkTextBackfill(ctx, "demo", core.TextBackfillBatch); err != nil || !done {
		t.Fatalf("not listed: %v %v, want done", done, err)
	}
	if err := st.SyncTextSearch(ctx, map[string]bool{"demo": true}); err != nil {
		t.Fatal(err)
	}
	done, err := st.MarkTextBackfill(ctx, "demo", core.TextBackfillBatch)
	oldest := countOf(t, st, `SELECT count(*) FROM trace_text_dirty d JOIN spans s ON s.id = d.capture_id WHERE s.started_at < $1`, sumAt(500))
	if err != nil || done || countOf(t, st, `SELECT count(*) FROM trace_text_dirty`) != 1000 || oldest != 0 {
		t.Fatalf("first call: done %v %v, %d older than the newest 1,000", done, err, oldest)
	}
	done, err = st.MarkTextBackfill(ctx, "demo", core.TextBackfillBatch)
	if err != nil || !done || countOf(t, st, `SELECT count(*) FROM trace_text_dirty`) != 1500 {
		t.Fatalf("second call: done %v %v", done, err)
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_dirty d JOIN spans s ON s.id = d.capture_id WHERE s.sensitive`); n != 0 {
		t.Fatalf("%d sensitive owners marked", n)
	}
	if done, err := st.MarkTextBackfill(ctx, "demo", core.TextBackfillBatch); err != nil || !done {
		t.Fatalf("after done: %v %v", done, err)
	}
}

// Owners that share the oldest start of a full batch are marked by the next call, not skipped; a batch that one
// start fills moves past that start.
func TestMarkTextBackfillTies(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	var spans []core.SpanRecord
	for i := range 1003 { // 999 starts, then 3 owners at one older start and one older still
		start := 2000 - min(i, 999)
		if i == 1002 {
			start = 0
		}
		spans = append(spans, sumSpan("demo", 0x3000+i, fmt.Sprintf("%016x", 0x3000+i), "", "step", start, start+1))
	}
	if _, err := st.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	exec(t, st, `INSERT INTO captures (call_id, project, expires_at, request, response)
		SELECT id, project, now() + interval '1 day', '\x00', '\x00' FROM spans`)
	if err := st.SyncTextSearch(ctx, map[string]bool{"demo": true}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{false, true} {
		if done, err := st.MarkTextBackfill(ctx, "demo", core.TextBackfillBatch); err != nil || done != want {
			t.Fatalf("done %v %v, want %v", done, err, want)
		}
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_dirty`); n != 1003 {
		t.Fatalf("%d owners marked, want all 1003 (the ties at the batch's oldest start included)", n)
	}

	// 1,002 owners at one start: the first call marks 1,000 of them, the next goes on below that start.
	exec(t, st, `DELETE FROM trace_text_dirty`)
	exec(t, st, `UPDATE spans SET started_at = $1, ended_at = $1 WHERE started_at > $2`, sumAt(1500), sumAt(0))
	exec(t, st, `UPDATE trace_search_projects SET backfill_before = now()`)
	for _, want := range []bool{false, true} {
		if done, err := st.MarkTextBackfill(ctx, "demo", core.TextBackfillBatch); err != nil || done != want {
			t.Fatalf("one start: done %v %v, want %v", done, err, want)
		}
	}
	if n := countOf(t, st, `SELECT count(*) FROM trace_text_dirty d JOIN spans s ON s.id = d.capture_id WHERE s.started_at = $1`, sumAt(0)); n != 1 {
		t.Fatal("the owner below a start that filled a batch was not marked")
	}
}

// TraceTextMatches answers at most 20 matches a trace, the earliest steps first.
func TestTraceTextMatchesCap(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	var spans []core.SpanRecord
	var rows []core.TraceTextRow
	for i := range core.TextMaxMatches + 1 {
		s := sumSpan("demo", 0x4000+i, fmt.Sprintf("%016x", 0x4000+i), "", fmt.Sprintf("step %02d", i), 100*i, 100*i+50)
		spans = append(spans, s)
		rows = append(rows, core.TraceTextRow{CaptureID: s.ID, Project: "demo", TraceID: traceT, SpanID: s.SpanID, Output: "shipped"})
	}
	if _, err := st.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range spans {
		putCaptures(t, st, "demo", s.ID)
	}
	if n, err := st.PutTraceText(ctx, rows); err != nil || n != len(rows) {
		t.Fatalf("PutTraceText: %d %v", n, err)
	}
	got, err := st.TraceTextMatches(ctx, "demo", []string{traceT}, []core.TextTerm{{Side: core.TextKeyText, Words: []string{"shipped"}}})
	if m := got[traceT]; err != nil || len(m) != core.TextMaxMatches || m[0].Name != "step 00" || m[19].Name != "step 19" {
		t.Fatalf("matches: %d %v, want the first 20 steps", len(got[traceT]), err)
	}
}

// A list with a text term past its statement timeout answers ErrTextSearchSlow; one without still answers.
func TestListTracesTextTimeout(t *testing.T) {
	ctx := context.Background()
	st := searchStore(t)
	store.SetTextSearchTimeout(t, 200*time.Millisecond)
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `LOCK TABLE trace_text_index IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	f, _ := traces.ParseListWhere("text:shipped")
	if _, _, err := st.ListTraces(ctx, "demo", core.TraceFilter{Where: f}); !errors.Is(err, core.ErrTextSearchSlow) {
		t.Fatalf("text:shipped with the index locked: %v, want ErrTextSearchSlow", err)
	}
	if _, _, err := st.ListTraces(ctx, "demo", core.TraceFilter{}); err != nil {
		t.Fatalf("no text term: %v", err)
	}
}
