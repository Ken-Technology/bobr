// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/traces"
)

const sumRoot = "b7ad6b7169203331"

func sumAt(ms int) time.Time { return spanT0.Add(time.Duration(ms) * time.Millisecond) }

// sumSpan is a span of trace traceT, n making its id unique.
func sumSpan(project string, n int, spanID, parent, name string, start, end int) core.SpanRecord {
	return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8000-%012x", n), Project: project, TraceID: traceT,
		SpanID: spanID, ParentSpanID: parent, Name: name, Type: core.SpanTypeSpan, Kind: "internal", StartedAt: sumAt(start),
		EndedAt: sumAt(end), LatencyMS: int64(end - start), Status: core.SpanStatusOK, Level: core.SpanLevelDefault,
		HasText: true, ReceivedAt: sumAt(5000)}
}

// agentRun is the trace of the traces package's TestSummarize: a root agent span carrying the trace's user, session,
// environment, release, tags and metadata; a child; a failed tool span; a model-call span with its otel row;
// and a gateway call made inside the root span, attempt 1 failed and attempt 2 ok.
func agentRun(project string) ([]core.SpanRecord, []core.CallRow) {
	root := sumSpan(project, 1, sumRoot, "", "invoke_agent support-bot", 0, 2000)
	root.Type, root.Agent, root.Operation, root.UserID, root.SessionID = core.SpanTypeAgent, "support-bot", "invoke_agent", "user-7", "sess-42"
	root.Environment, root.Release, root.Tags, root.TraceMetadata = "staging", "1.4.0", []string{"vip", "beta"}, map[string]string{"plan": "pro"}
	child := sumSpan(project, 2, "00f067aa0ba90202", sumRoot, "execute_tool lookup_order", 100, 300)
	child.Type, child.Tool, child.Operation = core.SpanTypeTool, "lookup_order", "execute_tool"
	refund := sumSpan(project, 3, "00f067aa0ba90204", sumRoot, "execute_tool refund", 400, 500)
	refund.Type, refund.Tool, refund.Operation, refund.Status = core.SpanTypeTool, "refund", "execute_tool", core.SpanStatusError
	model := sumSpan(project, 4, "00f067aa0ba90201", sumRoot, "chat", 600, 900)
	model.Type, model.Model, model.Operation = core.SpanTypeGeneration, "small-1", "chat"
	model.CallID, model.ID = fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0xa1), fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0xa1)

	row := func(id, callID string, attempt, start int, status string, cost float64) core.CallRow {
		return core.CallRow{ID: id, CallID: callID, Attempt: attempt, Project: project, StartedAt: sumAt(start),
			Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: status, CostUSD: cost,
			CostSource: core.CostPriceTable, LatencyMS: 200, TraceID: traceT, ParentSpanID: sumRoot, CacheStatus: core.CacheOff,
			Lane: core.LaneSync, Payer: core.PayerOperator, Source: "gateway",
			Usage: core.Usage{InputTokens: 10, CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 1, ReasoningTokens: 4, OutputTokens: 5}}
	}
	otelRow := row(model.CallID, model.CallID, 1, 600, "ok", 0.000123456)
	otelRow.Operation, otelRow.Source, otelRow.LatencyMS = "chat", "otel", 300
	gw := fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0xb1)
	first := row(gw, gw, 1, 1000, "error", 0)
	first.ErrorKind, first.HTTPStatus = core.ErrRateLimit, 429
	second := row(fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0xb2), gw, 2, 1100, "ok", 0.000021)
	return []core.SpanRecord{root, child, refund, model}, []core.CallRow{otelRow, first, second}
}

func putTrace(t *testing.T, st *store.PG, spans []core.SpanRecord, rows []core.CallRow) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
}

func refresh(t *testing.T, st *store.PG, want int) {
	t.Helper()
	if n, err := st.RefreshTraces(context.Background(), 1000); err != nil || n != want {
		t.Fatalf("RefreshTraces: %d %v, want %d", n, err, want)
	}
}

func getTrace(t *testing.T, st *store.PG, project, traceID string) core.TraceSummary {
	t.Helper()
	s, err := st.GetTrace(context.Background(), project, traceID)
	if err != nil {
		t.Fatalf("GetTrace: %v", err)
	}
	return *s
}

func dirtyMarks(t *testing.T, st *store.PG) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM traces_dirty`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The stored summary is Summarize's answer, and its cost the sum of the rows' cost_usd to the nano-dollar.
func TestRefreshTraces(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	spans, rows := agentRun("demo")
	putTrace(t, st, spans, rows)
	if n := dirtyMarks(t, st); n != 1 {
		t.Fatalf("marks %d, want 1", n)
	}
	refresh(t, st, 1)
	got := getTrace(t, st, "demo", traceT)
	stored, err := st.TraceSpans(ctx, "demo", traceT)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := traces.Summarize("demo", traceT, stored, rows, core.DefaultMaxSpansPerTrace, got.UpdatedAt)
	var sum float64
	if err := st.Pool().QueryRow(ctx, `SELECT sum(cost_usd)::float8 FROM calls WHERE trace_id = $1`, traceT).Scan(&sum); err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.CostUSD-sum) > 1e-9 || math.Abs(got.CostUSD-0.000144456) > 1e-12 {
		t.Fatalf("cost %.12f, rows %.12f", got.CostUSD, sum)
	}
	want.CostUSD = got.CostUSD
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summary\n got %+v\nwant %+v", got, want)
	}
	if got.Name != "invoke_agent support-bot" || got.Status != "error" || got.Errors != 1 || got.Calls != 2 || got.Spans != 4 ||
		got.UserID != "user-7" || got.SessionID != "sess-42" || got.Environment != "staging" || got.Release != "1.4.0" ||
		!reflect.DeepEqual(got.Tags, []string{"beta", "vip"}) || got.Metadata["plan"] != "pro" || got.CacheWriteTokens != 12 {
		t.Fatalf("summary %+v", got)
	}
	if n := dirtyMarks(t, st); n != 0 {
		t.Fatalf("marks %d after the refresh, want 0", n)
	}
}

// A span that comes after the trace was summarized marks it again, and the next refresh counts it (acceptance step 19).
func TestRefreshLateSpan(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	var spans []core.SpanRecord
	for i := range 6 {
		parent := sumRoot
		id := fmt.Sprintf("00f067aa0ba9020%d", i)
		if i == 0 {
			id, parent = sumRoot, ""
		}
		spans = append(spans, sumSpan("demo", i+1, id, parent, "step", i*10, i*10+5))
	}
	putTrace(t, st, spans, nil)
	refresh(t, st, 1)
	if s := getTrace(t, st, "demo", traceT); s.Spans != 6 {
		t.Fatalf("spans %d, want 6", s.Spans)
	}
	if _, err := st.PutSpans(ctx, []core.SpanRecord{sumSpan("demo", 7, "00f067aa0ba90207", sumRoot, "late", 100, 200)}, nil); err != nil {
		t.Fatal(err)
	}
	refresh(t, st, 1)
	if s := getTrace(t, st, "demo", traceT); s.Spans != 7 {
		t.Fatalf("spans %d, want 7", s.Spans)
	}
}

// A write in flight when the marks are taken, whose trigger found the mark there and added none, is waited for.
// The writer commits once the refresh waits for it, or, when the refresh never waits (the 0s control), once the
// refresh has ended, so no clock decides which side of the commit the refresh reads.
func TestRefreshWaitsForWriter(t *testing.T) {
	for _, c := range []struct {
		wait  time.Duration
		spans int64
	}{{15 * time.Second, 2}, {0, 1}} {
		t.Run(fmt.Sprint(c.wait), func(t *testing.T) {
			ctx := context.Background()
			st := testdb.Store(t)
			store.SetSettleWait(t, c.wait)
			putTrace(t, st, []core.SpanRecord{sumSpan("demo", 1, sumRoot, "", "root", 0, 10)}, nil)
			tx, err := st.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, parent_span_id, name, type, kind,
				started_at, ended_at, status) VALUES ('demo', $1, '00f067aa0ba90201', '0190a000-0000-7000-8000-000000000002',
				$2, 'child', 'span', 'internal', $3, $3, 'ok')`, traceT, sumRoot, sumAt(5)); err != nil {
				t.Fatal(err)
			}
			commit := sync.OnceValue(func() error { return tx.Commit(ctx) })
			store.SetSettleHook(t, func() { _ = commit() })
			if _, err := st.RefreshTraces(ctx, 1000); err != nil {
				t.Fatal(err)
			}
			if err := commit(); err != nil {
				t.Fatal(err)
			}
			if s := getTrace(t, st, "demo", traceT); s.Spans != c.spans {
				t.Fatalf("spans %d, want %d", s.Spans, c.spans)
			}
		})
	}
}

// A transaction of another database on the same server, open when the marks are taken, is not waited for: it
// cannot write this one. Before, one such transaction held every refresh for settleWait.
func TestRefreshIgnoresOtherDatabases(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	other, err := pgx.Connect(ctx, testdb.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close(context.Background()) })
	tx, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rollback := sync.OnceValue(func() error { return tx.Rollback(ctx) })
	defer func() { _ = rollback() }()
	if _, err := tx.Exec(ctx, `SELECT pg_current_xact_id()`); err != nil { // an xid, as a write takes
		t.Fatal(err)
	}
	putTrace(t, st, []core.SpanRecord{sumSpan("demo", 1, sumRoot, "", "root", 0, 10)}, nil)
	store.SetSettleWait(t, 15*time.Second)
	// A wait fails the test, and ends the other transaction so the refresh does not sit out settleWait.
	store.SetSettleHook(t, func() {
		t.Error("the refresh waited for a transaction of another database")
		_ = rollback()
	})
	if n, err := st.RefreshTraces(ctx, 1000); err != nil || n != 1 {
		t.Fatalf("refresh: %d %v, want 1 mark", n, err)
	}
	if s := getTrace(t, st, "demo", traceT); s.Spans != 1 {
		t.Fatalf("spans %d, want 1", s.Spans)
	}
}

// Marks go oldest first, at most limit a call.
func TestRefreshOrderAndLimit(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	ids := []string{"00000000000000000000000000000003", "00000000000000000000000000000001", "00000000000000000000000000000002"}
	for i, id := range ids {
		if _, err := st.Pool().Exec(ctx, `INSERT INTO traces_dirty (project, trace_id, marked_at) VALUES ('demo', $1, $2)`,
			id, sumAt(i)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := st.RefreshTraces(ctx, 2); err != nil || n != 2 {
		t.Fatalf("first call: %d %v", n, err)
	}
	var left string
	if err := st.Pool().QueryRow(ctx, `SELECT string_agg(trace_id, ',') FROM traces_dirty`).Scan(&left); err != nil || left != ids[2] {
		t.Fatalf("left %q %v, want %s", left, err, ids[2])
	}
	if n, err := st.RefreshTraces(ctx, 2); err != nil || n != 1 {
		t.Fatalf("second call: %d %v", n, err)
	}
	if n, err := st.RefreshTraces(ctx, 0); err != nil || n != 0 {
		t.Fatalf("limit 0: %d %v", n, err)
	}
}

// With sample 0, or disabled, a trace of rows only gets no summary; a trace with a stored span still gets one.
func TestRefreshSampledOut(t *testing.T) {
	for _, settings := range []string{`{"observability":{"traces":{"sample":0}}}`, `{"observability":{"traces":{"disabled":true}}}`} {
		t.Run(settings, func(t *testing.T) {
			st := testdb.Store(t)
			newProject(t, st, "demo")
			if err := putObs(st, "demo", core.KindSettings, "project", settings); err != nil {
				t.Fatal(err)
			}
			_, rows := agentRun("demo")
			putTrace(t, st, nil, rows[1:]) // the gateway call: a parent span, no stored span
			refresh(t, st, 1)
			if _, err := st.GetTrace(context.Background(), "demo", traceT); !errors.Is(err, core.ErrNotFound) {
				t.Fatalf("rows only: %v, want not found", err)
			}
			putTrace(t, st, []core.SpanRecord{sumSpan("demo", 1, sumRoot, "", "root", 0, 10)}, nil)
			refresh(t, st, 1)
			if s := getTrace(t, st, "demo", traceT); s.Spans != 1 || s.Calls != 1 {
				t.Fatalf("summary %+v", s)
			}
		})
	}
}

// A trace that is no longer listed loses its summary.
func TestRefreshNoLongerListed(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	putTrace(t, st, []core.SpanRecord{sumSpan("demo", 1, sumRoot, "", "root", 0, 10)}, nil)
	refresh(t, st, 1)
	getTrace(t, st, "demo", traceT)
	if _, err := st.Pool().Exec(ctx, `DELETE FROM spans WHERE trace_id = $1`, traceT); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO traces_dirty (project, trace_id) VALUES ('demo', $1)`, traceT); err != nil {
		t.Fatal(err)
	}
	refresh(t, st, 1)
	if _, err := st.GetTrace(ctx, "demo", traceT); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetTrace: %v, want not found", err)
	}
}

// A trace deleted while a refresh of it runs stays deleted. The deletion holds the project lock with the trace's
// spans and summary gone when the refresh starts, and commits once the refresh waits on it: the refresh must not
// write the summary back from spans it read before the deletion committed.
func TestRefreshRacingDelete(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	store.SetSettleWait(t, 0) // the deletion in flight is not waited for
	spans, _ := agentRun("demo")
	putTrace(t, st, spans, nil) // no ledger rows, so nothing lists the trace once its spans are gone
	refresh(t, st, 1)
	getTrace(t, st, "demo", traceT)
	if _, err := st.PutSpans(ctx, []core.SpanRecord{sumSpan("demo", 9, "00f067aa0ba90209", sumRoot, "late", 100, 200)}, nil); err != nil {
		t.Fatal(err)
	}
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := store.LockProjectWrites(ctx, tx, "demo"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`DELETE FROM spans WHERE project = 'demo' AND trace_id = $1`,
		`DELETE FROM traces WHERE project = 'demo' AND trace_id = $1`} {
		if _, err := tx.Exec(ctx, sql, traceT); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := st.RefreshTraces(ctx, 1000)
		done <- err
	}()
	// The refresh waits on the deletion: on its lock, or on the summary row it deleted.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the refresh never waited on the deletion")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if sum, err := st.GetTrace(ctx, "demo", traceT); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetTrace after the deletion: %+v %v, want not found", sum, err)
	}
}

func putMedia(t *testing.T, st *store.PG, project, traceID, spanID string, created, expires time.Time) string {
	t.Helper()
	id := core.NewID()
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO trace_media (id, project, trace_id, span_id, content_type,
		size, sha256, source, created_at, expires_at) VALUES ($1, $2, $3, $4, 'image/png', 1, $5, 'upload', $6, $7)`,
		id, project, traceID, spanID, fmt.Sprintf("%x", sha256.Sum256([]byte(id))), created, expires); err != nil {
		t.Fatal(err)
	}
	return id
}

func mediaLeft(t *testing.T, st *store.PG) map[string]bool {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT id::text FROM trace_media`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	left := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left[id] = true
	}
	return left
}

// Media on a sensitive span, on a span stored with no text, and with no span id on a trace whose root is
// sensitive, goes at the refresh; media on a span with text stays (security rule).
func TestRefreshMediaCheck(t *testing.T) {
	st := testdb.Store(t)
	root := sumSpan("demo", 1, sumRoot, "", "root", 0, 10)
	sensitive := sumSpan("demo", 2, "00f067aa0ba90201", sumRoot, "a", 1, 2)
	sensitive.Sensitive, sensitive.HasText = true, false
	noText := sumSpan("demo", 3, "00f067aa0ba90202", sumRoot, "b", 2, 3)
	noText.HasText = false
	withText := sumSpan("demo", 4, "00f067aa0ba90203", sumRoot, "c", 3, 4)
	const other = "1af7651916cd43dd8448eb211c80319c"
	otherRoot := sumSpan("demo", 5, sumRoot, "", "root", 0, 10)
	otherRoot.TraceID, otherRoot.Sensitive, otherRoot.HasText = other, true, false
	putTrace(t, st, []core.SpanRecord{root, sensitive, noText, withText, otherRoot}, nil)
	now, later := time.Now(), time.Now().Add(time.Hour)
	putMedia(t, st, "demo", traceT, sensitive.SpanID, now, later)
	putMedia(t, st, "demo", traceT, noText.SpanID, now, later)
	keep := putMedia(t, st, "demo", traceT, withText.SpanID, now, later)
	putMedia(t, st, "demo", other, "", now, later)
	refresh(t, st, 2)
	if left := mediaLeft(t, st); len(left) != 1 || !left[keep] {
		t.Fatalf("media left %v, want only %s", left, keep)
	}
}

// One trace that fails is marked again; the others get their summaries.
func TestRefreshOneTraceFails(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	const broken = "1af7651916cd43dd8448eb211c80319c"
	bad := sumSpan("demo", 2, sumRoot, "", "root", 0, 10)
	bad.TraceID = broken
	putTrace(t, st, []core.SpanRecord{sumSpan("demo", 1, sumRoot, "", "root", 0, 10), bad}, nil)
	// A metadata value that is no string: the span cannot be read.
	if _, err := st.Pool().Exec(ctx, `UPDATE spans SET trace_metadata = '{"plan": 1}' WHERE trace_id = $1`, broken); err != nil {
		t.Fatal(err)
	}
	if n, err := st.RefreshTraces(ctx, 1000); n != 2 || err == nil {
		t.Fatalf("RefreshTraces: %d %v, want 2 and an error", n, err)
	}
	getTrace(t, st, "demo", traceT)
	var left string
	if err := st.Pool().QueryRow(ctx, `SELECT string_agg(trace_id, ',') FROM traces_dirty`).Scan(&left); err != nil || left != broken {
		t.Fatalf("marks %q %v, want %s", left, err, broken)
	}
}

func TestGetTraceMissing(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	if _, err := st.GetTrace(ctx, "demo", traceT); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown trace: %v", err)
	}
	putTrace(t, st, []core.SpanRecord{sumSpan("a", 1, sumRoot, "", "root", 0, 10)}, nil)
	refresh(t, st, 1)
	getTrace(t, st, "a", traceT)
	if _, err := st.GetTrace(ctx, "b", traceT); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("project b: %v", err)
	}
}

func putCapture(t *testing.T, st *store.PG, project, id string) {
	t.Helper()
	c := core.Capture{CallID: id, Project: project, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := st.PutCapture(context.Background(), c, []byte("req"), []byte("resp")); err != nil {
		t.Fatal(err)
	}
}

func traceRows(t *testing.T, st *store.PG, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// Retention deletes an old trace's spans in batches, then its summary, comments, media and marks, and the text of
// its spans that are no model call; ledger rows and a model-call span's capture stay, and a newer trace is untouched.
func TestDeleteTracesBefore(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	var spans []core.SpanRecord
	for i := range 5 {
		id, parent := fmt.Sprintf("00f067aa0ba9020%d", i), sumRoot
		if i == 0 {
			id, parent = sumRoot, ""
		}
		spans = append(spans, sumSpan("demo", i+1, id, parent, "step", i*10, i*10+5))
	}
	_, rows := agentRun("demo")
	model := rows[0] // the otel row; its span is spans[4]
	spans[4].ID, spans[4].CallID = model.ID, model.CallID
	const newer = "1af7651916cd43dd8448eb211c80319c"
	fresh := sumSpan("demo", 9, sumRoot, "", "root", 0, 10)
	fresh.TraceID, fresh.StartedAt, fresh.EndedAt = newer, spanT0.AddDate(0, 6, 0), spanT0.AddDate(0, 6, 0).Add(time.Second)
	putTrace(t, st, append(spans, fresh), []core.CallRow{model})
	for _, s := range append(spans, fresh) {
		putCapture(t, st, "demo", s.ID) // spans[4]'s is its row's capture
	}
	refresh(t, st, 2)
	before := spanT0.AddDate(0, 3, 0)
	for _, c := range []struct {
		trace, session string
		at             time.Time
	}{{traceT, "", spanT0}, {newer, "", spanT0}, {"", "sess-42", spanT0}, {"", "sess-43", before.Add(time.Hour)}} {
		if _, err := st.Pool().Exec(ctx, `INSERT INTO trace_comments (id, project, trace_id, session_id, author, body, created_at)
			VALUES ($1, 'demo', $2, $3, 'admin', 'x', $4)`, core.NewID(), c.trace, c.session, c.at); err != nil {
			t.Fatal(err)
		}
	}
	putMedia(t, st, "demo", traceT, spans[1].SpanID, spanT0, before.AddDate(1, 0, 0))
	putMedia(t, st, "demo", newer, "", spanT0, before.AddDate(1, 0, 0))
	if _, err := st.Pool().Exec(ctx, `INSERT INTO traces_dirty (project, trace_id) VALUES ('demo', $1)`, traceT); err != nil {
		t.Fatal(err)
	}

	n, err := st.DeleteTracesBefore(ctx, "demo", before, 3)
	if err != nil || traceRows(t, st, `SELECT count(*) FROM spans WHERE trace_id = $1`, traceT) != 2 {
		t.Fatalf("first call: %d %v", n, err)
	}
	if n < 3 || traceRows(t, st, `SELECT count(*) FROM traces WHERE trace_id = $1`, traceT) != 1 {
		t.Fatalf("first call answered %d; the summary must stay while spans are left", n)
	}
	for {
		n, err = st.DeleteTracesBefore(ctx, "demo", before, 3)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	for sql, want := range map[string]int{
		`SELECT count(*) FROM spans WHERE trace_id = '` + traceT + `'`:          0,
		`SELECT count(*) FROM traces WHERE trace_id = '` + traceT + `'`:         0,
		`SELECT count(*) FROM trace_comments WHERE trace_id = '` + traceT + `'`: 0,
		`SELECT count(*) FROM trace_media WHERE trace_id = '` + traceT + `'`:    0,
		`SELECT count(*) FROM traces_dirty`:                                     0,
		`SELECT count(*) FROM trace_comments WHERE session_id = 'sess-42'`:      0,
		`SELECT count(*) FROM trace_comments WHERE session_id = 'sess-43'`:      1,
		`SELECT count(*) FROM spans WHERE trace_id = '` + newer + `'`:           1,
		`SELECT count(*) FROM traces WHERE trace_id = '` + newer + `'`:          1,
		`SELECT count(*) FROM trace_comments WHERE trace_id = '` + newer + `'`:  1,
		`SELECT count(*) FROM trace_media WHERE trace_id = '` + newer + `'`:     1,
		`SELECT count(*) FROM captures`:                                         2, // the model-call row's and the newer span's
		`SELECT count(*) FROM captures WHERE call_id = '` + model.CallID + `'`:  1,
		`SELECT count(*) FROM calls WHERE trace_id = '` + traceT + `'`:          1,
		`SELECT count(*) FROM captures WHERE call_id = '` + spans[1].ID + `'`:   0,
		`SELECT count(*) FROM captures WHERE call_id = '` + fresh.ID + `'`:      1,
	} {
		if got := traceRows(t, st, sql); got != want {
			t.Errorf("%s: %d, want %d", sql, got, want)
		}
	}
	if n, err := st.DeleteTracesBefore(ctx, "demo", before, 0); err == nil {
		t.Fatalf("batch 0: %d, want an error", n)
	}
}

// Only the project's captures of valid ids go.
func TestDeleteCaptures(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	a1, a2, b1 := core.NewID(), core.NewID(), core.NewID()
	putCapture(t, st, "a", a1)
	putCapture(t, st, "a", a2)
	putCapture(t, st, "b", b1)
	if n, err := st.DeleteCaptures(ctx, "a", []string{a1, a2, b1, "not-a-uuid"}); err != nil || n != 2 {
		t.Fatalf("DeleteCaptures: %d %v, want 2", n, err)
	}
	if got := traceRows(t, st, `SELECT count(*) FROM captures WHERE project = 'b'`); got != 1 {
		t.Fatalf("project b's captures: %d", got)
	}
	if n, err := st.DeleteCaptures(ctx, "a", nil); err != nil || n != 0 {
		t.Fatalf("no ids: %d %v", n, err)
	}
}

// Media past expires_at and media no stored span claimed for 24 hours go; claimed or younger media stays.
func TestDeleteExpiredMedia(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	putTrace(t, st, []core.SpanRecord{sumSpan("demo", 1, sumRoot, "", "root", 0, 10)}, nil)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	later := now.Add(30 * 24 * time.Hour)
	putMedia(t, st, "demo", traceT, sumRoot, now.Add(-48*time.Hour), now.Add(-time.Minute))              // expired
	putMedia(t, st, "demo", traceT, "00f067aa0ba90209", now.Add(-25*time.Hour), later)                   // its span is not stored
	claimed := putMedia(t, st, "demo", traceT, sumRoot, now.Add(-25*time.Hour), later)                   // claimed
	young := putMedia(t, st, "demo", "1af7651916cd43dd8448eb211c80319c", "", now.Add(-time.Hour), later) // not yet 24 hours
	if n, err := st.DeleteExpiredMedia(ctx, now); err != nil || n != 2 {
		t.Fatalf("DeleteExpiredMedia: %d %v, want 2", n, err)
	}
	if left := mediaLeft(t, st); len(left) != 2 || !left[claimed] || !left[young] {
		t.Fatalf("left %v", left)
	}
}
