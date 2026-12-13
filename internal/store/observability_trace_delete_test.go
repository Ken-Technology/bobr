// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

var delAudit = core.Audit{Reason: "gdpr request", Actor: "admin", ActorKind: "key"}

// delCount counts the rows of sql, a table and its WHERE.
func delCount(t *testing.T, st *store.PG, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM `+sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// deletionChanges answers the trace_deletion changes of project: name, reason and after.
func deletionChanges(t *testing.T, st *store.PG, project string) []map[string]any {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT name, reason, after FROM registry_changes
		WHERE project = $1 AND kind = 'trace_deletion' ORDER BY id`, project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var name, reason string
		var after []byte
		if err := rows.Scan(&name, &reason, &after); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{"name": name, "reason": reason}
		_ = json.Unmarshal(after, &m)
		out = append(out, m)
	}
	return out
}

// A trace goes with its spans, summary, comment, media, its own and its spans' scores, the captures of its spans
// and calls, and its dirty mark; its rows stay with their costs, and so does the score on its call.
func TestDeleteTraceKeepsLedger(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	spans, rows := agentRun("demo")
	putTrace(t, st, spans, rows)
	refresh(t, st, 1)
	var cost float64
	if err := st.Pool().QueryRow(ctx, `SELECT sum(cost_usd) FROM calls WHERE project = 'demo'`).Scan(&cost); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO trace_comments (id, project, trace_id, author, body) VALUES ($1, 'demo', $2, 'ana', 'x')`,
		core.NewID(), traceT); err != nil {
		t.Fatal(err)
	}
	putMedia(t, st, "demo", traceT, sumRoot, time.Now(), time.Now().Add(time.Hour))
	gw := rows[1].CallID
	upsertScores(t, st, keys, targetScore(traceT, "", "", "resolved"), targetScore(traceT, sumRoot, "", "helpful"),
		core.Score{Project: "demo", CallID: gw, Name: "judge", Value: fptr(1), Source: core.ScoreSourceJudge, State: core.StateScored})
	for _, id := range []string{spans[0].ID, spans[1].ID, spans[3].CallID, gw} { // two spans' text, the otel row's and the gateway call's
		putCapture(t, st, "demo", id)
	}
	other := core.NewID()
	putCapture(t, st, "demo", other)
	for _, q := range []string{
		`INSERT INTO traces_dirty (project, trace_id) VALUES ('demo', $1)`,
		`INSERT INTO capture_off_traces (project, trace_id) VALUES ('demo', $1) ON CONFLICT DO NOTHING`,
	} {
		if _, err := st.Pool().Exec(ctx, q, traceT); err != nil {
			t.Fatal(err)
		}
	}

	d, err := st.DeleteTrace(ctx, "demo", traceT, false, delAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TraceDeletion{Traces: 1, Spans: 4, Comments: 1, Media: 1, Scores: 2, Captures: 4}); d != want {
		t.Fatalf("deleted %+v, want %+v", d, want)
	}
	for table, want := range map[string]int{"spans": 0, "traces": 0, "trace_comments": 0, "trace_media": 0, "traces_dirty": 0, "capture_off_traces": 0, "calls": 3} {
		if n := delCount(t, st, table+` WHERE project = 'demo' AND trace_id = $1`, traceT); n != want {
			t.Errorf("%s: %d left, want %d", table, n, want)
		}
	}
	var left float64
	if err := st.Pool().QueryRow(ctx, `SELECT sum(cost_usd) FROM calls WHERE project = 'demo'`).Scan(&left); err != nil || left != cost {
		t.Errorf("rows cost %v after, %v before (%v)", left, cost, err)
	}
	if n := delCount(t, st, `captures WHERE project = 'demo'`); n != 1 || delCount(t, st, `captures WHERE call_id = $1`, other) != 1 {
		t.Errorf("%d captures left, want only the other trace's", n)
	}
	got, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: traceT})
	if err != nil || len(got) != 1 || got[0].Name != "judge" {
		t.Errorf("scores left: %v %v, want the call's", got, err)
	}
	ch := deletionChanges(t, st, "demo")
	if len(ch) != 1 || ch[0]["name"] != traceT || ch[0]["reason"] != "gdpr request" || ch[0]["trace_id"] != traceT {
		t.Fatalf("changes %v", ch)
	}
	if counts, _ := ch[0]["counts"].(map[string]any); counts["spans"] != 4.0 || counts["captures"] != 4.0 || counts["scores"] != 2.0 {
		t.Errorf("the change's counts %v", ch[0]["counts"])
	}
}

func TestDeleteTraceDryRunAndAudit(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	spans, rows := agentRun("demo")
	putTrace(t, st, spans, rows)
	d, err := st.DeleteTrace(ctx, "demo", traceT, true, delAudit)
	if err != nil || d != (core.TraceDeletion{Traces: 1}) {
		t.Fatalf("dry run: %+v %v", d, err)
	}
	if n := delCount(t, st, `spans WHERE project = 'demo'`); n != 4 || len(deletionChanges(t, st, "demo")) != 0 {
		t.Fatalf("a dry run changed something: %d spans", n)
	}
	noReason := delAudit
	noReason.Reason = ""
	if _, err := st.DeleteTrace(ctx, "demo", traceT, false, noReason); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no reason: %v", err)
	}
	if _, err := st.DeleteTrace(ctx, "demo", "1af7651916cd43dd8448eb211c80319c", false, delAudit); !errors.Is(err, core.ErrNotFound) ||
		err.Error() != "trace 1af7651916cd43dd8448eb211c80319c does not exist" {
		t.Errorf("unknown trace: %v", err)
	}
	if n := delCount(t, st, `spans WHERE project = 'demo'`); n != 4 {
		t.Fatalf("%d spans left", n)
	}
}

// putSummaries inserts n trace summaries of user in project directly, started in the last hour.
func putSummaries(t *testing.T, st *store.PG, project, user string, from, n int) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO traces (project, trace_id, name, started_at, ended_at, user_id)
		SELECT $1, lpad(to_hex(i), 32, '0'), 'step', now() - interval '30 minutes' + i * interval '1 millisecond',
			now() - interval '29 minutes', $2
		FROM generate_series($3::int, $3::int + $4::int - 1) AS i`, project, user, from, n); err != nil {
		t.Fatal(err)
	}
}

// 2,500 matching traces go in three transactions under one change; the trace that does not match stays.
func TestDeleteTracesByFilter(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	putSummaries(t, st, "demo", "user-8", 1, 2500)
	putSummaries(t, st, "demo", "user-7", 3000, 1)
	// Each statement that deletes summaries notes its transaction.
	if _, err := st.Pool().Exec(ctx, `CREATE TABLE scratch_delete_txids (txid bigint);
		CREATE FUNCTION scratch_note_txid() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO scratch_delete_txids VALUES (txid_current()); RETURN NULL; END $$;
		CREATE TRIGGER scratch_traces_deleted AFTER DELETE ON traces FOR EACH STATEMENT EXECUTE FUNCTION scratch_note_txid();`); err != nil {
		t.Fatal(err)
	}
	f := core.TraceFilter{Where: where(t, "user:user-8"), Since: time.Now().Add(-time.Hour)}
	for _, c := range []struct {
		f    core.TraceFilter
		want string
	}{
		{core.TraceFilter{Since: f.Since}, "where is required: to delete traces by age, use retention (bobr traces settings --keep-days)"},
		{core.TraceFilter{Where: f.Where}, "since is required"},
	} {
		if _, err := st.DeleteTraces(ctx, "demo", c.f, false, delAudit); !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%+v: %v, want %q", c.f, err, c.want)
		}
	}
	if d, err := st.DeleteTraces(ctx, "demo", f, true, delAudit); err != nil || d != (core.TraceDeletion{Traces: 2500}) {
		t.Fatalf("dry run: %+v %v", d, err)
	}
	d, err := st.DeleteTraces(ctx, "demo", f, false, delAudit)
	if err != nil || d.Traces != 2500 {
		t.Fatalf("delete: %+v %v", d, err)
	}
	if n := delCount(t, st, `traces WHERE project = 'demo'`); n != 1 || delCount(t, st, `traces WHERE user_id = 'user-7'`) != 1 {
		t.Errorf("%d summaries left, want the other user's", n)
	}
	if n := delCount(t, st, `(SELECT DISTINCT txid FROM scratch_delete_txids) AS x`); n != 3 {
		t.Errorf("%d transactions, want 3", n)
	}
	ch := deletionChanges(t, st, "demo")
	if len(ch) != 1 || ch[0]["name"] != "filter" || ch[0]["traces"] != 2500.0 || ch[0]["reason"] != "gdpr request" {
		t.Fatalf("changes %v", ch)
	}
	if fs := fmt.Sprint(ch[0]["filters"]); fs != "[map[key:user op:eq values:[user-8]]]" {
		t.Errorf("the change's filters %s", fs)
	}
}

func TestDeleteTracesCap(t *testing.T) {
	st, _ := dsSetup(t)
	putSummaries(t, st, "demo", "user-8", 1, 100001)
	_, err := st.DeleteTraces(context.Background(), "demo", core.TraceFilter{Where: where(t, "user:user-8"), Since: time.Now().Add(-time.Hour)}, false, delAudit)
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "the filter matches more than 100000 traces; narrow it with since and until" {
		t.Fatalf("%v", err)
	}
	if n := delCount(t, st, `traces WHERE project = 'demo'`); n != 100001 || len(deletionChanges(t, st, "demo")) != 0 {
		t.Fatalf("%d summaries left, want all", n)
	}
}

// The same trace id in two projects: a delete in one leaves the other whole.
func TestDeleteStaysInProject(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	newProject(t, st, "other")
	spans, rows := agentRun("demo")
	putTrace(t, st, spans, rows)
	ospans, orows := agentRun("other")
	ids := map[string]string{}
	fresh := func(id string) string {
		if ids[id] == "" {
			ids[id] = core.NewID()
		}
		return ids[id]
	}
	for i := range ospans {
		ospans[i].ID = fresh(ospans[i].ID)
		if ospans[i].CallID != "" {
			ospans[i].CallID = fresh(ospans[i].CallID)
		}
	}
	for i := range orows {
		orows[i].ID, orows[i].CallID = fresh(orows[i].ID), fresh(orows[i].CallID)
	}
	putTrace(t, st, ospans, orows)
	refresh(t, st, 2)
	putCapture(t, st, "other", ospans[0].ID)
	upsertScores(t, st, keys, targetScore(traceT, "", "", "resolved"))
	other := targetScore(traceT, "", "", "resolved")
	other.Project = "other"
	upsertScores(t, st, keys, other)

	if _, err := st.DeleteTrace(ctx, "demo", traceT, false, delAudit); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"spans": 4, "traces": 1, "calls": 3, "captures": 1, "eval_scores": 1} {
		if n := delCount(t, st, table+` WHERE project = 'other'`); n != want {
			t.Errorf("other's %s: %d, want %d", table, n, want)
		}
	}
	if n := delCount(t, st, `spans WHERE project = 'demo'`); n != 0 {
		t.Errorf("demo's spans: %d", n)
	}
}
