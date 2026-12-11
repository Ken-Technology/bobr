// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// The spans of the comment tests: commentSpan in trace traceT, session sess-c.
const commentSpan = "00f067aa0ba90204"

// commentTraces stores, in project demo: traceT with span commentSpan in session sess-c, and listT2 with a gateway
// row only (in session sess-r).
func commentTraces(t *testing.T, st *store.PG) {
	t.Helper()
	span := sumSpan("demo", 1, commentSpan, "", "execute_tool refund", 0, 100)
	span.SessionID = "sess-c"
	row := listRow(listT2, "", 1, 0, 0.001)
	row.SessionID = "sess-r"
	putTrace(t, st, []core.SpanRecord{span}, []core.CallRow{row})
}

// comment is a comment of author on a target, posted by the key of that name, its sealed body the bytes "sealed-<n>".
func comment(project, traceID, spanID, sessionID, author string, n int) (core.TraceComment, []byte) {
	return core.TraceComment{ID: core.NewID(), Project: project, TraceID: traceID, SpanID: spanID, SessionID: sessionID,
		Author: author, PostedBy: author, CreatedAt: spanT0.Add(time.Duration(n) * time.Second)}, fmt.Appendf(nil, "sealed-%d", n)
}

func putComment(t *testing.T, st *store.PG, c core.TraceComment, sealed []byte) {
	t.Helper()
	if err := st.PutComment(context.Background(), c, sealed); err != nil {
		t.Fatalf("PutComment %+v: %v", c, err)
	}
}

func listComments(t *testing.T, st *store.PG, project, traceID, spanID, sessionID string) []core.TraceComment {
	t.Helper()
	got, err := st.ListComments(context.Background(), project, traceID, spanID, sessionID)
	if err != nil || got == nil {
		t.Fatalf("ListComments %s %s %s: %v %v", traceID, spanID, sessionID, got, err)
	}
	return got
}

func commentCount(t *testing.T, st *store.PG) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM trace_comments`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPutAndListComments(t *testing.T) {
	st := testdb.Store(t)
	commentTraces(t, st)
	onSpan, sealedSpan := comment("demo", traceT, commentSpan, "", "k-change", 2)
	onTrace, sealedTrace := comment("demo", traceT, "", "", "ana@example.com", 1)
	onSession, sealedSession := comment("demo", "", "", "sess-c", "k-change", 3)
	putComment(t, st, onSpan, sealedSpan)
	putComment(t, st, onTrace, sealedTrace)
	putComment(t, st, onSession, sealedSession)
	// A trace that is only a gateway row, and a session that is only a row, take comments too.
	onRow, sealedRow := comment("demo", listT2, "", "", "k-change", 4)
	putComment(t, st, onRow, sealedRow)
	onRowSession, sealedRowSession := comment("demo", "", "", "sess-r", "k-change", 5)
	putComment(t, st, onRowSession, sealedRowSession)

	all := listComments(t, st, "demo", traceT, "", "")
	if len(all) != 2 || all[0].ID != onTrace.ID || all[1].ID != onSpan.ID {
		t.Fatalf("trace list: %+v, want the trace's comment then the span's", all)
	}
	if !bytes.Equal(all[0].Sealed, sealedTrace) || !bytes.Equal(all[1].Sealed, sealedSpan) || all[1].SpanID != commentSpan ||
		all[1].Author != "k-change" || !all[1].CreatedAt.Equal(onSpan.CreatedAt) || all[1].Project != "demo" || all[1].Text != "" {
		t.Fatalf("trace list: %+v", all)
	}
	// The poster comes back, so the API can tell each caller whether it may delete.
	if all[0].PostedBy != "ana@example.com" || all[1].PostedBy != "k-change" {
		t.Fatalf("posters %q and %q", all[0].PostedBy, all[1].PostedBy)
	}
	if got := listComments(t, st, "demo", traceT, commentSpan, ""); len(got) != 1 || got[0].ID != onSpan.ID {
		t.Fatalf("span list: %+v", got)
	}
	if got := listComments(t, st, "demo", "", "", "sess-c"); len(got) != 1 || got[0].ID != onSession.ID ||
		!bytes.Equal(got[0].Sealed, sealedSession) || got[0].SessionID != "sess-c" || got[0].TraceID != "" {
		t.Fatalf("session list: %+v", got)
	}
	if got := listComments(t, st, "demo", listT3, "", ""); len(got) != 0 {
		t.Fatalf("a trace with no comment: %+v", got)
	}
	if _, err := st.ListComments(context.Background(), "demo", "", "", ""); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "name a trace or a session" {
		t.Fatalf("no target: %v", err)
	}
	// A zero CreatedAt is now; a comment stored with no poster lists one of "".
	now, sealed := comment("demo", traceT, "", "", "k-change", 6)
	now.CreatedAt, now.PostedBy = time.Time{}, ""
	putComment(t, st, now, sealed)
	if got := listComments(t, st, "demo", traceT, "", ""); len(got) != 3 || time.Since(got[2].CreatedAt) > time.Minute || got[2].PostedBy != "" {
		t.Fatalf("a comment with no time: %+v", got)
	}
}

func TestPutCommentUnknownTarget(t *testing.T) {
	st := testdb.Store(t)
	commentTraces(t, st)
	for _, tc := range []struct {
		traceID, spanID, sessionID, want string
	}{
		{listT3, "", "", "trace " + listT3 + " does not exist"},
		{traceT, "00f067aa0ba90299", "", "span 00f067aa0ba90299 is not in trace " + traceT},
		{listT2, "00f067aa0ba90204", "", "span 00f067aa0ba90204 is not in trace " + listT2}, // a trace of rows has no span
		{"", "", "sess-none", "session sess-none does not exist"},
	} {
		c, sealed := comment("demo", tc.traceID, tc.spanID, tc.sessionID, "k-change", 1)
		if err := st.PutComment(context.Background(), c, sealed); !errors.Is(err, core.ErrNotFound) || err.Error() != tc.want {
			t.Errorf("%+v: %v, want ErrNotFound %q", tc, err, tc.want)
		}
	}
	// A trace of another project is unknown here.
	c, sealed := comment("other", traceT, "", "", "k-change", 1)
	if err := st.PutComment(context.Background(), c, sealed); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("another project's trace: %v", err)
	}
	if n := commentCount(t, st); n != 0 {
		t.Fatalf("%d comments written", n)
	}
}

// Security rule: no comment is kept on a trace or session that holds a sensitive span or row, or a zero-retention row.
func TestPutCommentSensitive(t *testing.T) {
	st := testdb.Store(t)
	const (
		spanSensitive = "3af7651916cd43dd8448eb211c80319c"
		rowZDR        = "4af7651916cd43dd8448eb211c80319c"
		rowSensitive  = "5af7651916cd43dd8448eb211c80319c"
	)
	span := listSpan(spanSensitive, 1, "00f067aa0ba90201", "", "chat", 0, 10)
	span.Sensitive = true
	plain := listSpan(spanSensitive, 2, "00f067aa0ba90202", "", "tool", 0, 10)
	zdr := listRow(rowZDR, "", 1, 0, 0.001)
	zdr.Privacy = "region=eu, zdr"
	sens := listRow(rowSensitive, "", 2, 0, 0.001)
	sens.Sensitive, sens.SessionID = true, "sess-s"
	putTrace(t, st, []core.SpanRecord{span, plain}, []core.CallRow{zdr, sens})

	for _, tc := range []struct{ traceID, spanID, sessionID, want string }{
		{spanSensitive, "", "", "comments are not kept on a sensitive trace"},
		{spanSensitive, "00f067aa0ba90202", "", "comments are not kept on a sensitive trace"}, // a plain span of a sensitive trace
		{rowZDR, "", "", "comments are not kept on a sensitive trace"},
		{rowSensitive, "", "", "comments are not kept on a sensitive trace"},
		{"", "", "sess-s", "comments are not kept on a sensitive session"},
	} {
		c, sealed := comment("demo", tc.traceID, tc.spanID, tc.sessionID, "k-change", 1)
		if err := st.PutComment(context.Background(), c, sealed); !errors.Is(err, core.ErrInvalid) || err.Error() != tc.want {
			t.Errorf("%+v: %v, want ErrInvalid %q", tc, err, tc.want)
		}
	}
	if n := commentCount(t, st); n != 0 {
		t.Fatalf("%d comments written", n)
	}
}

// Security rule: an app often sets the session on the root span only. A sensitive child span with no session id
// still makes the session sensitive: before the trace is summarized, after, and when a sensitive span came after
// the summary.
func TestPutCommentSessionSensitiveChild(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	put := func(sessionID string) error {
		c, sealed := comment("demo", "", "", sessionID, "k-change", 1)
		return st.PutComment(ctx, c, sealed)
	}
	const want = "comments are not kept on a sensitive session"
	root := listSpan(traceT, 1, "00f067aa0ba90201", "", "invoke_agent support-bot", 0, 100)
	root.SessionID = "sess-gap"
	child := listSpan(traceT, 2, "00f067aa0ba90202", "00f067aa0ba90201", "execute_tool refund", 10, 20)
	child.Sensitive = true
	putTrace(t, st, []core.SpanRecord{root, child}, nil)
	if err := put("sess-gap"); !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("not summarized yet: %v, want ErrInvalid %q", err, want)
	}
	refresh(t, st, 1)
	if err := put("sess-gap"); !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("summarized: %v, want ErrInvalid %q", err, want)
	}

	// A summary built before the sensitive span came, whose dirty mark the summary job has taken.
	late := listSpan(listT2, 3, "00f067aa0ba90203", "", "invoke_agent support-bot", 0, 100)
	late.SessionID = "sess-late"
	putTrace(t, st, []core.SpanRecord{late}, nil)
	refresh(t, st, 1)
	if err := put("sess-late"); err != nil {
		t.Fatalf("a plain session: %v", err)
	}
	lateChild := listSpan(listT2, 4, "00f067aa0ba90204", "00f067aa0ba90203", "execute_tool refund", 10, 20)
	lateChild.Sensitive = true
	putTrace(t, st, []core.SpanRecord{lateChild}, nil)
	sqlT(t, st, `DELETE FROM traces_dirty`)
	if err := put("sess-late"); !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("stale summary: %v, want ErrInvalid %q", err, want)
	}
	if n := commentCount(t, st); n != 1 {
		t.Fatalf("%d comments written, want only the plain session's", n)
	}
}

// A comment writes no change row, so it never waits on the project's config lock.
func TestPutCommentTakesNoProjectLock(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	commentTraces(t, st)
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bobr.changes'), hashtext('demo'))"); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, target := range [][2]string{{traceT, ""}, {"", "sess-c"}} {
		c, sealed := comment("demo", target[0], "", target[1], "k-change", 1)
		if err := st.PutComment(wait, c, sealed); err != nil {
			t.Fatalf("comment on %v while the project's config lock is held: %v", target, err)
		}
	}
}

// The session check reads only the spans of the session's traces: spans has no session index, and a session
// comment must not read every span the project keeps.
func TestSessionCommentCheckReadsOnlyItsTraces(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	root := listSpan(traceT, 1, "00f067aa0ba90201", "", "invoke_agent support-bot", 0, 100)
	root.SessionID = "sess-plan"
	child := listSpan(traceT, 2, "00f067aa0ba90202", "00f067aa0ba90201", "execute_tool refund", 10, 20)
	putTrace(t, st, []core.SpanRecord{root, child}, nil)
	// 2,000 spans of 200 other traces and sessions, their dirty marks taken.
	sqlT(t, st, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, session_id)
		SELECT 'demo', 'c' || lpad(to_hex(g / 10 + 1), 31, '0'), lpad(to_hex(g % 10 + 1), 16, '0'), gen_random_uuid(), 'step',
		  'span', 'internal', $1::timestamptz + g * interval '1 second', $1::timestamptz + g * interval '1 second', 'ok',
		  'other-' || (g / 10)
		FROM generate_series(0, 1999) AS g`, spanT0)
	sqlT(t, st, `DELETE FROM traces_dirty WHERE trace_id <> $1`, traceT)
	refresh(t, st, 1)
	sqlT(t, st, `ANALYZE spans, traces, calls, traces_dirty`)

	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var out []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+store.CommentTargetSQL("session_id"),
		"demo", "sess-plan", "").Scan(&out); err != nil {
		t.Fatal(err)
	}
	var plans []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal(out, &plans); err != nil || len(plans) != 1 {
		t.Fatalf("plan %s: %v", out, err)
	}
	if read := plans[0].Plan.read("spans"); read > 20 {
		t.Fatalf("the session check read %.0f spans, want only its trace's 2; plan %s", read, out)
	}
	c, sealed := comment("demo", "", "", "sess-plan", "k-change", 1)
	putComment(t, st, c, sealed)
}

func TestDeleteComment(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	commentTraces(t, st)
	mine, sealed := comment("demo", traceT, "", "", "k-change", 1)
	putComment(t, st, mine, sealed)
	theirs, sealed := comment("demo", traceT, "", "", "ana@example.com", 2)
	putComment(t, st, theirs, sealed)

	if err := st.DeleteComment(ctx, "demo", mine.ID, "k-change", false); err != nil {
		t.Fatalf("the author deletes: %v", err)
	}
	want := "comment " + theirs.ID + " was posted by another key; only that key or an admin key can delete it"
	if err := st.DeleteComment(ctx, "demo", theirs.ID, "k-change", false); !errors.Is(err, core.ErrConflict) || err.Error() != want {
		t.Fatalf("another author: %v", err)
	}
	if got := listComments(t, st, "demo", traceT, "", ""); len(got) != 1 || got[0].ID != theirs.ID {
		t.Fatalf("after the refused delete: %+v", got)
	}
	if err := st.DeleteComment(ctx, "demo", theirs.ID, "k-change", true); err != nil {
		t.Fatalf("with any: %v", err)
	}
	for _, id := range []string{theirs.ID, core.NewID(), "not-a-uuid"} {
		if err := st.DeleteComment(ctx, "demo", id, "k-change", true); !errors.Is(err, core.ErrNotFound) ||
			err.Error() != "comment "+id+" does not exist" {
			t.Fatalf("delete %s: %v", id, err)
		}
	}
}

// Whose comment it is to delete is the key that posted it, not its author; a comment stored with no poster, from
// before posted_by was kept, is an admin key's to delete only.
func TestDeleteCommentChecksThePoster(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	commentTraces(t, st)
	imported, sealed := comment("demo", traceT, "", "", "alice", 1)
	imported.PostedBy = "k-admin"
	putComment(t, st, imported, sealed)
	var postedBy string
	if err := st.Pool().QueryRow(ctx, `SELECT posted_by FROM trace_comments WHERE id = $1`, imported.ID).Scan(&postedBy); err != nil ||
		postedBy != "k-admin" {
		t.Fatalf("posted_by %q (%v), want k-admin", postedBy, err)
	}
	if err := st.DeleteComment(ctx, "demo", imported.ID, "alice", false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("the key named like the author: %v, want ErrConflict", err)
	}
	if err := st.DeleteComment(ctx, "demo", imported.ID, "k-admin", false); err != nil {
		t.Fatalf("the key that posted it: %v", err)
	}

	before := core.NewID()
	if _, err := st.Pool().Exec(ctx, `INSERT INTO trace_comments (id, project, trace_id, author, body)
		VALUES ($1, 'demo', $2, 'alice', 'x')`, before, traceT); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteComment(ctx, "demo", before, "alice", false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("a comment with no poster, by its author: %v, want ErrConflict", err)
	}
	if err := st.DeleteComment(ctx, "demo", before, "alice", true); err != nil {
		t.Fatalf("a comment with no poster, by an admin key: %v", err)
	}
}

func TestListCommentsCap(t *testing.T) {
	st := testdb.Store(t)
	commentTraces(t, st)
	rows := make([][]any, 501)
	for i := range rows {
		c, sealed := comment("demo", traceT, "", "", "k-change", i)
		rows[i] = []any{c.ID, c.Project, c.TraceID, c.Author, sealed, c.CreatedAt}
	}
	if _, err := st.Pool().CopyFrom(context.Background(), []string{"trace_comments"},
		[]string{"id", "project", "trace_id", "author", "body", "created_at"}, pgx.CopyFromRows(rows)); err != nil {
		t.Fatal(err)
	}
	got := listComments(t, st, "demo", traceT, "", "")
	if len(got) != 500 || !got[0].CreatedAt.Equal(spanT0) || !got[499].CreatedAt.Equal(spanT0.Add(499*time.Second)) {
		t.Fatalf("%d comments, first %v, last %v; want the oldest 500", len(got), got[0].CreatedAt, got[len(got)-1].CreatedAt)
	}
}

func TestCommentsStayInProject(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	commentTraces(t, st)
	c, sealed := comment("demo", traceT, "", "", "k-change", 1)
	putComment(t, st, c, sealed)
	if got := listComments(t, st, "other", traceT, "", ""); len(got) != 0 {
		t.Fatalf("project other lists %+v", got)
	}
	if err := st.DeleteComment(ctx, "other", c.ID, "k-change", true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("project other deletes: %v", err)
	}
	if got := listComments(t, st, "demo", traceT, "", ""); len(got) != 1 {
		t.Fatalf("demo lists %+v", got)
	}
}

// retainAll runs DeleteTracesBefore on project demo until it answers 0.
func retainAll(t *testing.T, st *store.PG, before time.Time) {
	t.Helper()
	for {
		n, err := st.DeleteTracesBefore(context.Background(), "demo", before, 3)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// A session's comment goes with the session, as a trace's comment goes with its trace: a comment dated long before
// keep_days, as an import from another tool dates it, stays while the session has a trace that ended or a call that
// started at or after the cutoff, and goes once neither is that new, though the session's ledger rows stay.
func TestRetentionKeepsSessionCommentWhileItsSessionIsActive(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	commentTraces(t, st) // traceT in sess-c; listT2, a gateway row outside traces, in sess-r
	refresh(t, st, 1)
	old := spanT0.AddDate(-1, 0, 0)
	for _, session := range []string{"sess-c", "sess-r"} {
		c, sealed := comment("demo", "", "", session, "ana@example.com", 1)
		c.CreatedAt = old
		putComment(t, st, c, sealed)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO trace_comments (id, project, session_id, author, body, created_at)
		VALUES ($1, 'demo', 'sess-gone', 'ana@example.com', 'x', $2)`, core.NewID(), old); err != nil {
		t.Fatal(err)
	}
	count := func(session string) int {
		return traceRows(t, st, `SELECT count(*) FROM trace_comments WHERE session_id = $1`, session)
	}

	retainAll(t, st, spanT0) // both sessions' trace and call are as new as the cutoff; every comment is older
	if c, r, gone := count("sess-c"), count("sess-r"), count("sess-gone"); c != 1 || r != 1 || gone != 0 {
		t.Fatalf("with the traces kept: sess-c %d, sess-r %d, sess-gone %d comments; want 1, 1 and 0", c, r, gone)
	}
	// A later call keeps sess-r active past a cutoff that takes traceT, and sess-c's comment with it.
	later := listRow("", "", 9, 0, 0.001)
	later.SessionID, later.StartedAt = "sess-r", spanT0.AddDate(2, 0, 0)
	if _, err := st.InsertCalls(ctx, []core.CallRow{later}); err != nil {
		t.Fatal(err)
	}
	retainAll(t, st, spanT0.AddDate(1, 0, 0))
	if c, r := count("sess-c"), count("sess-r"); c != 0 || r != 1 {
		t.Fatalf("with traceT gone and a later sess-r call: sess-c %d, sess-r %d comments; want 0 and 1", c, r)
	}
	retainAll(t, st, spanT0.AddDate(3, 0, 0)) // every sess-r call is older now: its rows stay, its comment goes
	if r := count("sess-r"); r != 0 {
		t.Fatalf("with every sess-r call older than the cutoff: %d sess-r comments; want 0", r)
	}
	if n := traceRows(t, st, `SELECT count(*) FROM calls WHERE session_id = 'sess-r'`); n != 2 {
		t.Fatalf("sess-r has %d ledger rows after retention; want 2", n)
	}
}

// An app that only calls through the gateway with a session header has sessions with no trace. Their comments still
// go keep_days after the session's last call: the ledger rows retention never deletes do not keep them forever.
func TestRetentionDeletesCommentOfSessionWithOnlyDirectCalls(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	row := listRow("", "", 1, 0, 0.001)
	row.SessionID = "sess-direct"
	if _, err := st.InsertCalls(ctx, []core.CallRow{row}); err != nil {
		t.Fatal(err)
	}
	c, sealed := comment("demo", "", "", "sess-direct", "ana@example.com", 1)
	putComment(t, st, c, sealed)

	retainAll(t, st, spanT0.AddDate(0, 0, 400))
	if n := traceRows(t, st, `SELECT count(*) FROM trace_comments WHERE session_id = 'sess-direct'`); n != 0 {
		t.Fatalf("the comment of a session with only direct calls, all older than the cutoff, is kept (%d rows)", n)
	}
}

// The session comment check of retention reads only the session's own traces and calls through traces_session and
// calls_session: an old comment on a live session stays a candidate every round, and must not read every call and
// trace the project keeps each time, nor every one newer than the cutoff.
func TestStaleSessionCommentsReadOnlyTheirSessions(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	cutoff := spanT0.AddDate(0, 0, 1)
	// 4,000 calls, half of them in 400 sessions other-<n> (10 calls of n*10 to n*10+9), the first half older than
	// the cutoff and the second half newer; 400 traces, one per session other-<n>, older for n up to 200.
	calls := make([]core.CallRow, 4000)
	for g := range calls {
		calls[g] = listRow("", "", 100+g, g*1000, 0.001)
		if g >= 2000 {
			calls[g].StartedAt = cutoff.Add(time.Duration(g) * time.Second)
		}
		if g%2 == 0 {
			calls[g].SessionID = fmt.Sprintf("other-%d", g/10)
		}
	}
	if _, err := st.InsertCalls(ctx, calls); err != nil {
		t.Fatal(err)
	}
	sqlT(t, st, `INSERT INTO traces (project, trace_id, started_at, ended_at, session_id)
		SELECT 'demo', 'd' || lpad(to_hex(g), 31, '0'), at, at, 'other-' || g
		FROM generate_series(1, 400) AS g,
		  LATERAL (SELECT CASE WHEN g <= 200 THEN $1::timestamptz ELSE $2::timestamptz END + g * interval '1 second') AS a(at)`,
		spanT0, cutoff)
	// One session with a newer trace and no call, and comments on sessions all old, newer by calls, and newer by a trace.
	sqlT(t, st, `INSERT INTO traces (project, trace_id, started_at, ended_at, session_id)
		VALUES ('demo', $1, $2, $2, 'trace-only')`, listT3, cutoff.Add(time.Hour))
	for _, session := range []string{"other-3", "other-30", "other-200", "trace-only"} {
		c, sealed := comment("demo", "", "", session, "ana@example.com", 1)
		putComment(t, st, c, sealed)
	}
	sqlT(t, st, `ANALYZE calls, traces, trace_comments, traces_dirty, spans`)

	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var out []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+store.StaleSessionCommentsSQL,
		"demo", cutoff, 100).Scan(&out); err != nil {
		t.Fatal(err)
	}
	var plans []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal(out, &plans); err != nil || len(plans) != 1 {
		t.Fatalf("plan %s: %v", out, err)
	}
	if calls, traces := plans[0].Plan.read("calls"), plans[0].Plan.read("traces"); calls > 40 || traces > 40 {
		t.Fatalf("the check read %.0f calls and %.0f traces for 4 comments, want only their sessions'; plan %s",
			calls, traces, out)
	}
	_ = tx.Rollback(ctx)
	retainAll(t, st, cutoff)
	rows, _ := st.Pool().Query(ctx, `SELECT session_id FROM trace_comments ORDER BY session_id`)
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || fmt.Sprint(left) != "[other-200 trace-only]" {
		t.Fatalf("comments left %v %v, want other-200's and trace-only's", left, err)
	}
}
