// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var tdAudit = core.Audit{Reason: "the tenant left", Actor: "admin", ActorKind: "key", OnBehalfOf: "OPS-1"}

// tdExec runs one statement of the test's setup.
func tdExec(t *testing.T, st *store.PG, sql string, args ...any) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// tdHex is a lowercase hex id of n characters made from s, so each tenant's trace and span ids differ.
func tdHex(s string, n int) string {
	h := fmt.Sprintf("%x", s)
	for len(h) < n {
		h += h
	}
	return h[len(h)-n:]
}

// tdCall writes one ledger row of tenant: attempt of call callID, in session and trace (each may be "").
func tdCall(t *testing.T, st *store.PG, project, tenant, id, callID string, attempt int, session, trace string) {
	t.Helper()
	tdExec(t, st, `INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor,
		vendor_model, status, cost_source, trusted, source, tenant, session_id, trace_id, parent_span_id, cost_usd)
		VALUES ($1, $2, $3, $4, now() - interval '2 hours', 'support.reply', 'support', 'default', 'chat', 'small', 'fake',
			'small-1', 'ok', 'price', true, 'gateway', $5, $6, $7, $8, 0.001)`,
		id, callID, attempt, project, tenant, session, trace, map[bool]string{true: "", false: "00f067aa0ba902b7"}[trace == ""])
}

// tdSpan writes one span of trace, of tenant, in session.
func tdSpan(t *testing.T, st *store.PG, project, tenant, trace, span, session string) string {
	t.Helper()
	id := core.NewID()
	tdExec(t, st, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, tenant, session_id, has_text)
		VALUES ($1, $2, $3, $4, 'step', 'span', 'internal', now() - interval '1 hour', now() - interval '59 minutes', 'ok', $5, $6, true)`,
		project, trace, span, id, tenant, session)
	return id
}

// tdSummary writes the summary of trace, naming tenant and session.
func tdSummary(t *testing.T, st *store.PG, project, tenant, trace, session string) {
	t.Helper()
	tdExec(t, st, `INSERT INTO traces (project, trace_id, started_at, ended_at, tenant, session_id)
		VALUES ($1, $2, now() - interval '1 hour', now() - interval '59 minutes', $3, $4)`, project, trace, tenant, session)
}

// tdScore writes one score with the given target columns ("" leaves one null).
func tdScore(t *testing.T, st *store.PG, project, callID, traceID, spanID, sessionID, resultID string) {
	t.Helper()
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	tdExec(t, st, `INSERT INTO eval_scores (id, project, call_id, trace_id, span_id, session_id, result_id, name, source, state, value)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'user_rating', 'feedback', 'scored', 1)`,
		core.NewID(), project, null(callID), null(traceID), null(spanID), null(sessionID), null(resultID))
}

// tdRun writes an imported eval run of tenant (parent "" for none) with n results, a score on each, and a label item
// on the first, and answers the run's id.
func tdRun(t *testing.T, st *store.PG, project, tenant, parent string, n int) string {
	t.Helper()
	run := core.NewID()
	var p any
	if parent != "" {
		p = parent
	}
	tdExec(t, st, `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind,
		tenant, parent_run) VALUES ($1, $2, 'import', '{}', '[]', 'client', 'done', 0, 'admin', 'key', $3, $4)`, run, project, tenant, p)
	for i := range n {
		result := core.NewID()
		tdExec(t, st, `INSERT INTO eval_results (id, run_id, project, case_id, candidate, split, status, state)
			VALUES ($1, $2, $3, $4, 'imported', 'dev', 'ok', 'scored')`, result, run, project, fmt.Sprintf("case-%d", i))
		tdScore(t, st, project, "", "", "", "", result)
		if i == 0 {
			tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, reason, status)
				VALUES ($1, $2, 'tone', $3, $4, 'sampled', 'pending')`, core.NewID(), project, "result:"+result, result)
		}
	}
	return run
}

// tdOnlineRun answers the project's one online eval run, which names no tenant, and writes it the first time: every
// tenant's world puts results on its own calls, traces and sessions in it, as online evaluation does.
func tdOnlineRun(t *testing.T, st *store.PG, project string) string {
	t.Helper()
	tdExec(t, st, `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind,
		external_id) VALUES ($1, $2, 'online', '{}', '[]', 'server', 'running', 0, 'admin', 'key', 'online')
		ON CONFLICT (project, external_id) WHERE external_id IS NOT NULL DO NOTHING`, core.NewID(), project)
	var id string
	if err := st.Pool().QueryRow(context.Background(), `SELECT id::text FROM eval_runs WHERE project = $1 AND external_id = 'online'`,
		project).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// tdResult writes a result of run over a call, a trace or a session (the others ""), with a score on it that names
// the same target, as online evaluation stores one, and answers the result's id.
func tdResult(t *testing.T, st *store.PG, project, run, callID, traceID, sessionID string) string {
	t.Helper()
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	id := core.NewID()
	tdExec(t, st, `INSERT INTO eval_results (id, run_id, project, case_id, call_id, trace_id, session_id, candidate, split, status, state,
		output) VALUES ($1, $2, $3, $4, $5, $6, $7, 'online', 'dev', 'ok', 'scored', '\x01')`,
		id, run, project, callID+traceID+sessionID, null(callID), null(traceID), null(sessionID))
	tdScore(t, st, project, callID, traceID, "", sessionID, id)
	return id
}

// tdWorld writes one tenant's data of every kind a tenant delete removes, in project, and answers the counts a delete
// of the tenant must report.
func tdWorld(t *testing.T, st *store.PG, project, tenant string) core.TenantDeletion {
	t.Helper()
	return tdWorldAs(t, st, project, tenant, tenant)
}

// tdWorldAs is tdWorld with every id and name made from key, so one tenant can hold several worlds.
func tdWorldAs(t *testing.T, st *store.PG, project, tenant, key string) core.TenantDeletion {
	t.Helper()
	session, trace := "chat-"+key, tdHex("trace-"+key, 32)
	span1, span2 := tdHex("root-"+key, 16), tdHex("child-"+key, 16)
	call, attempt2, lone := core.NewID(), core.NewID(), core.NewID()

	// Ledger rows: a call with two attempts in the trace and the session, and a call outside both.
	tdCall(t, st, project, tenant, call, call, 1, session, trace)
	tdCall(t, st, project, tenant, attempt2, call, 2, session, trace)
	tdCall(t, st, project, tenant, lone, lone, 1, "", "")
	for _, id := range []string{call, lone} {
		putCapture(t, st, project, id)
		tdExec(t, st, `INSERT INTO call_prefixes (call_id, project, operation, variant, started_at, prompt_bytes, key_parts, marks)
			VALUES ($1, $2, 'support.reply', 'default', now(), 10, '\x00', '\x00')`, id, project)
	}
	tdExec(t, st, `INSERT INTO call_verdicts (call_id, item_id, question_id, project, operation, vendor, vendor_model, kind, probability_source,
		created_at, expires_at) VALUES ($1, 'i1', 'q1', $2, 'support.reply', 'fake', 'small-1', 'choice', 'none', now(), now() + interval '1 day')`, call, project)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, call_id, reason, status)
		VALUES ($1, $2, 'tone', $3, $4, 'sampled', 'pending')`, core.NewID(), project, "call:"+call, call)

	// The trace: summary, two spans with text, a comment, media.
	tdSummary(t, st, project, tenant, trace, session)
	sp1 := tdSpan(t, st, project, tenant, trace, span1, session)
	sp2 := tdSpan(t, st, project, tenant, trace, span2, session)
	putCapture(t, st, project, sp1)
	putCapture(t, st, project, sp2)
	tdExec(t, st, `INSERT INTO trace_comments (id, project, trace_id, author, body) VALUES ($1, $2, $3, 'ana', 'x')`,
		core.NewID(), project, trace)
	putMedia(t, st, project, trace, span1, time.Now(), time.Now().Add(time.Hour))

	// The session's own comment and label item, and a label item on the trace.
	tdExec(t, st, `INSERT INTO trace_comments (id, project, session_id, author, body) VALUES ($1, $2, $3, 'ana', 'x')`,
		core.NewID(), project, session)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, session_id, reason, status)
		VALUES ($1, $2, 'tone', $3, $4, 'sampled', 'pending')`, core.NewID(), project, "session:"+session, session)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, trace_id, reason, status)
		VALUES ($1, $2, 'tone', $3, $4, 'sampled', 'pending')`, core.NewID(), project, "trace:"+trace, trace)

	// Online results, in a run that names no tenant, on the call, the trace and the session, each with a score, and a
	// label item on the trace's.
	online := tdOnlineRun(t, st, project)
	tdResult(t, st, project, online, call, "", "")
	onTrace := tdResult(t, st, project, online, "", trace, "")
	tdResult(t, st, project, online, "", "", session)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, reason, status)
		VALUES ($1, $2, 'tone', $3, $4, 'sampled', 'pending')`, core.NewID(), project, "result:"+onTrace, onTrace)

	// Feedback: on the call, the trace, a span, the session.
	tdScore(t, st, project, call, "", "", "", "")
	tdScore(t, st, project, "", trace, "", "", "")
	tdScore(t, st, project, "", trace, span1, "", "")
	tdScore(t, st, project, "", "", "", session, "")

	// An imported run of 2 results and a rescore made from it with 1.
	tdRun(t, st, project, "", tdRun(t, st, project, tenant, "", 2), 1)

	// Rows that name the tenant.
	tdExec(t, st, `INSERT INTO ab_outcomes (id, project, name, tenant, occurred_at) VALUES ($1, $2, 'conversion', $3, now())`,
		core.NewID(), project, tenant)
	for v := 1; v <= 2; v++ {
		tdExec(t, st, `INSERT INTO prompt_archive (project, tenant, name, version, spec, origin_at, external_id, imported_by)
			VALUES ($1, $2, $3, $4, '{}', now(), $5, 'admin')`, project, tenant, "support/reply-"+key, v, fmt.Sprintf("%s-%d", key, v))
	}
	exp := "exp-" + key
	tdExec(t, st, `INSERT INTO ab_archive_experiments (project, name, tenant, origin_at, external_id, imported_by)
		VALUES ($1, $2, $3, now(), $2, 'admin')`, project, exp, tenant)
	tdExec(t, st, `INSERT INTO ab_archive_readouts (project, experiment, at, payload, external_id) VALUES ($1, $2, now(), '{}', $3)`,
		project, exp, exp+"-r")
	tdExec(t, st, `INSERT INTO ab_archive_assignments (project, experiment, unit_key, arm, at, external_id) VALUES ($1, $2, 'u1', 'a', now(), $3)`,
		project, exp, exp+"-a")
	tdExec(t, st, `INSERT INTO picks (project, operation, tenant, model, set_by) VALUES ($1, $2, $3, 'small', 'admin')`,
		project, "support.reply-"+key, tenant)
	tdExec(t, st, `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		VALUES ($1, $2, $3, $4, '\x01', 'ab12', 'ok', 'admin')`, "tk_live_"+key, project, tenant, "fake-"+key)
	tdExec(t, st, `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by, revoked_at)
		VALUES ($1, $2, $3, $4, NULL, 'ab11', 'ok', 'admin', now())`, "tk_old_"+key, project, tenant, "fake-"+key)
	for i, scope := range []string{core.CacheScopeOfTenant(tenant), core.CacheSharedScope} {
		tdExec(t, st, `INSERT INTO response_cache (key, base_key, project, scope, operation, variant, parts, answer, size_bytes,
			source_call_id, vendor, vendor_model, created_at, expires_at, source_tenant)
			VALUES ($1, $1, $2, $3, 'support.reply', 'default', '\x00', '\x00', 1, $4, 'fake', 'small-1', now(), now() + interval '1 hour', $5)`,
			[]byte(fmt.Sprintf("%s-%d", key, i)), project, scope, call, tenant)
	}
	return core.TenantDeletion{
		Calls: 3, Captures: 4, CallPrefixes: 2, CallVerdicts: 1,
		// the call's, the trace's, the span's and the session's; one on each of the 3 imported results and the 3
		// online ones
		Scores: 4 + 3 + 3,
		// the call's, the session's, the trace's, the first result's of each of the 2 runs, and the online trace
		// result's
		LabelItems: 6,
		Outcomes:   1, EvalRuns: 2, EvalResults: 3 + 3, Traces: 1, Spans: 2, Comments: 2, Media: 1,
		PromptVersions: 2, ABArchive: 1, TenantKeys: 2, Picks: 1, CacheEntries: 2,
	}
}

// tdTables are the tables a tenant delete may touch, each counted whole by tdCounts.
var tdTables = []string{"calls", "captures", "call_prefixes", "call_verdicts", "eval_scores", "eval_label_items", "ab_outcomes",
	"eval_runs", "eval_results", "traces", "spans", "trace_comments", "trace_media", "prompt_archive", "ab_archive_experiments",
	"ab_archive_readouts", "ab_archive_assignments", "picks", "tenant_keys", "response_cache"}

// tdCounts answers the rows of each of tdTables.
func tdCounts(t *testing.T, st *store.PG) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range tdTables {
		out[table] = delCount(t, st, table)
	}
	return out
}

// tdChanges answers the tenant_deletion changes of project, oldest first: id, name, reason, on_behalf_of and after.
func tdChanges(t *testing.T, st *store.PG, project string) []map[string]any {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT id, name, reason, on_behalf_of, actor, after FROM registry_changes
		WHERE project = $1 AND kind = 'tenant_deletion' ORDER BY id`, project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id int64
		var name, reason, obo, actor string
		var after []byte
		if err := rows.Scan(&id, &name, &reason, &obo, &actor, &after); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{"id": float64(id), "name": name, "reason": reason, "on_behalf_of": obo, "actor": actor}
		if err := json.Unmarshal(after, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Deleting tenant acme removes every row of every kind it owns, and leaves every row of tenant beta, whose data is the
// same in shape; the dry run counts exactly what the delete then removes and writes nothing; a second run deletes
// nothing and counts 0; each real run writes one tenant_deletion change with the reason and the counts.
func TestDeleteTenantDataLeavesOtherTenant(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdWorld(t, st, "demo", "beta")
	beta := tdCounts(t, st)
	want := tdWorld(t, st, "demo", "acme")
	both := tdCounts(t, st)

	dry, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, core.Audit{Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.ChangeID != 0 || dry.Tenant != "acme" || dry.Complete != nil || dry.Remaining != nil {
		t.Errorf("dry run answer %+v", dry)
	}
	if got := tdCounts(t, st); !maps.Equal(got, both) {
		t.Fatalf("the dry run deleted rows: %v, want %v", got, both)
	}
	if n := len(tdChanges(t, st, "demo")); n != 0 {
		t.Fatalf("the dry run wrote %d changes", n)
	}

	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts != dry.Counts {
		t.Errorf("deleted %+v, the dry run counted %+v", res.Counts, dry.Counts)
	}
	if res.Counts != want {
		t.Errorf("deleted %+v, want %+v", res.Counts, want)
	}
	if res.Complete == nil || !*res.Complete || res.Remaining == nil || *res.Remaining != (core.TenantRemaining{}) {
		t.Errorf("complete %v, remaining %v: want complete, nothing left", res.Complete, res.Remaining)
	}
	if got := tdCounts(t, st); !maps.Equal(got, beta) {
		for _, table := range tdTables {
			if got[table] != beta[table] {
				t.Errorf("%s: %d rows after, beta alone has %d", table, got[table], beta[table])
			}
		}
	}
	for _, q := range []string{`calls WHERE tenant = 'acme'`, `traces WHERE tenant = 'acme'`, `spans WHERE tenant = 'acme'`,
		`eval_runs WHERE tenant = 'acme'`, `prompt_archive WHERE tenant = 'acme'`, `tenant_keys WHERE tenant = 'acme'`,
		`picks WHERE tenant = 'acme'`, `response_cache WHERE source_tenant = 'acme'`, `eval_scores WHERE session_id = 'chat-acme'`} {
		if n := delCount(t, st, q); n != 0 {
			t.Errorf("%s: %d left", q, n)
		}
	}
	if !slices.Equal(res.ForgottenKeys, []string{"tk_live_acme"}) {
		t.Errorf("forgotten keys %v, want the live one", res.ForgottenKeys)
	}
	// Two changes: the one written before anything went, and the one written at the end, with the counts.
	ch := tdChanges(t, st, "demo")
	if len(ch) != 2 || res.ChangeID == 0 {
		t.Fatalf("changes %v (id %d), want two", ch, res.ChangeID)
	}
	for i, stage := range []string{"started", "done"} {
		if c := ch[i]; c["name"] != "acme" || c["tenant"] != "acme" || c["reason"] != "the tenant left" || c["on_behalf_of"] != "OPS-1" ||
			c["actor"] != "admin" || c["scope"] != core.TenantDeleteAll || c["stage"] != stage || c["complete"] != (stage == "done") {
			t.Errorf("change %d: %v", i, c)
		}
	}
	if counts, _ := ch[1]["counts"].(map[string]any); counts["calls"] != 3.0 || counts["traces"] != 1.0 || counts["cache_entries"] != 2.0 {
		t.Errorf("the change's counts %v", ch[1]["counts"])
	}
	// The done change names the started one, and holds what it found left: nothing.
	if left, _ := ch[1]["remaining"].(map[string]any); ch[1]["started_change"] != ch[0]["id"] || len(left) != 6 || left["calls"] != 0.0 {
		t.Errorf("the done change's started_change %v (started %v), remaining %v", ch[1]["started_change"], ch[0]["id"], left)
	}
	if _, ok := ch[0]["started_change"]; ok {
		t.Errorf("the started change names a started change: %v", ch[0])
	}
	// The cache purge writes its own change too, so a process never stores an answer it filled before the delete.
	if n := delCount(t, st, `registry_changes WHERE project = 'demo' AND kind = 'cache' AND name = 'tenant:acme'`); n != 1 {
		t.Errorf("%d cache purge changes, want 1", n)
	}
	// The hours the rows were summed in are marked, so the rollups are computed again without them.
	if n := delCount(t, st, `calls_hourly_dirty WHERE project = 'demo'`); n == 0 {
		t.Error("no hour marked dirty")
	}

	again, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts != (core.TenantDeletion{}) {
		t.Errorf("the second run deleted %+v, want nothing", again.Counts)
	}
	if got := tdCounts(t, st); !maps.Equal(got, beta) {
		t.Errorf("the second run changed rows: %v, want %v", got, beta)
	}
	if ch := tdChanges(t, st, "demo"); len(ch) != 4 {
		t.Errorf("%d changes after the second run, want 4", len(ch))
	} else if counts, _ := ch[3]["counts"].(map[string]any); counts["calls"] != 0.0 {
		t.Errorf("the second change's counts %v", counts)
	}
}

// A trace that holds another tenant's span stays, with that span, and loses only acme's span; a session another
// tenant's call carries keeps its own score; a trace whose spans name no tenant goes whole when its call is acme's;
// beta's rows in the same trace and session stay.
func TestDeleteTenantDataStrictScope(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	mixed, plain := tdHex("mixed", 32), tdHex("plain", 32)
	shared := "shared-session"

	tdSummary(t, st, "demo", "beta", mixed, "")
	acmeSpan := tdSpan(t, st, "demo", "acme", mixed, tdHex("acme-span", 16), "")
	betaSpan := tdSpan(t, st, "demo", "beta", mixed, tdHex("beta-span", 16), "")
	putCapture(t, st, "demo", acmeSpan)
	putCapture(t, st, "demo", betaSpan)
	tdScore(t, st, "demo", "", mixed, tdHex("acme-span", 16), "", "")
	tdScore(t, st, "demo", "", mixed, tdHex("beta-span", 16), "", "")
	tdScore(t, st, "demo", "", mixed, "", "", "") // on beta's trace itself

	acmeCall, betaCall := core.NewID(), core.NewID()
	tdCall(t, st, "demo", "acme", acmeCall, acmeCall, 1, shared, mixed)
	tdCall(t, st, "demo", "beta", betaCall, betaCall, 1, shared, "")
	tdScore(t, st, "demo", "", "", "", shared, "") // the shared session's own score

	plainCall := core.NewID()
	tdCall(t, st, "demo", "acme", plainCall, plainCall, 1, "", plain)
	tdSummary(t, st, "demo", "", plain, "")
	tdSpan(t, st, "demo", "", plain, tdHex("plain-span", 16), "")

	// A comment on acme's span of the mixed trace goes; one on beta's stays.
	for _, span := range []string{tdHex("acme-span", 16), tdHex("beta-span", 16)} {
		tdExec(t, st, `INSERT INTO trace_comments (id, project, trace_id, span_id, author, body) VALUES ($1, 'demo', $2, $3, 'ana', 'x')`,
			core.NewID(), mixed, span)
	}

	// A session beta shares only through a span: acme's trace summary and root span carry it, and so does beta's child
	// span. It is not acme's, so its own score and comment stay; acme's span goes, as of any trace beta shares.
	spanShared, spanTrace := "span-shared-session", tdHex("span-shared", 32)
	tdSummary(t, st, "demo", "acme", spanTrace, spanShared)
	tdSpan(t, st, "demo", "acme", spanTrace, tdHex("acme-root", 16), spanShared)
	tdSpan(t, st, "demo", "beta", spanTrace, tdHex("beta-child", 16), spanShared)
	tdScore(t, st, "demo", "", "", "", spanShared, "")
	tdExec(t, st, `INSERT INTO trace_comments (id, project, session_id, author, body) VALUES ($1, 'demo', $2, 'ana', 'x')`,
		core.NewID(), spanShared)

	// Beta's trace that holds a span of acme and no call of acme: acme's span goes, with the score on it.
	betaTrace := tdHex("beta-trace", 32)
	tdSummary(t, st, "demo", "beta", betaTrace, "")
	tdSpan(t, st, "demo", "beta", betaTrace, tdHex("beta-own", 16), "")
	tdSpan(t, st, "demo", "acme", betaTrace, tdHex("acme-guest", 16), "")
	tdScore(t, st, "demo", "", betaTrace, tdHex("acme-guest", 16), "", "")
	// Both are summed up already: no dirty mark leads to their spans.
	tdExec(t, st, `DELETE FROM traces_dirty WHERE trace_id IN ($1, $2)`, spanTrace, betaTrace)

	// A session id beta's import also uses: acme's call carries it, and so does a result of beta's imported run, with
	// a score and a label item on it. The session is not acme's alone, so all of beta's stays, and its own score too.
	collided, collidedCall := "imported-collision", core.NewID()
	tdCall(t, st, "demo", "acme", collidedCall, collidedCall, 1, collided, "")
	_, betaResults := tdImported(t, st, "demo", "beta", "", collided)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, reason, status)
		VALUES ($1, 'demo', 'tone', $2, $3, 'sampled', 'pending')`, core.NewID(), "result:"+betaResults[0], betaResults[0])
	tdScore(t, st, "demo", "", "", "", collided, "")

	dry, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts != dry.Counts {
		t.Errorf("deleted %+v, the dry run counted %+v", res.Counts, dry.Counts)
	}
	// Spans: acme's of the mixed trace, of the span-shared trace and of beta's trace, and the plain trace's.
	if want := (core.TenantDeletion{Calls: 3, Traces: 1, Spans: 4, Captures: 1, Scores: 2, Comments: 1}); res.Counts != want {
		t.Errorf("deleted %+v, want %+v", res.Counts, want)
	}
	for q, want := range map[string]int{
		`trace_comments WHERE trace_id = '` + mixed + `'`:                           1,
		`trace_comments WHERE span_id = '` + tdHex("beta-span", 16) + `'`:           1,
		`eval_scores WHERE session_id = '` + spanShared + `'`:                       1,
		`trace_comments WHERE session_id = '` + spanShared + `'`:                    1,
		`spans WHERE trace_id = '` + spanTrace + `'`:                                1,
		`spans WHERE trace_id = '` + betaTrace + `'`:                                1,
		`eval_scores WHERE span_id = '` + tdHex("acme-guest", 16) + `'`:             0,
		`traces WHERE trace_id IN ('` + spanTrace + `', '` + betaTrace + `')`:       2,
		`spans WHERE tenant = 'acme'`:                                               0,
		`traces_dirty WHERE trace_id IN ('` + spanTrace + `', '` + betaTrace + `')`: 2,
		`eval_results WHERE session_id = '` + collided + `'`:                        1,
		`eval_scores WHERE session_id = '` + collided + `'`:                         2,
		`eval_label_items WHERE result_id = '` + betaResults[0] + `'`:               1,
	} {
		if n := delCount(t, st, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
	for q, want := range map[string]int{
		`traces WHERE trace_id = '` + mixed + `'`:                           1,
		`spans WHERE trace_id = '` + mixed + `'`:                            1,
		`spans WHERE tenant = 'beta'`:                                       3,
		`captures WHERE call_id = '` + betaSpan + `'`:                       1,
		`captures WHERE call_id = '` + acmeSpan + `'`:                       0,
		`eval_scores WHERE trace_id = '` + mixed + `'`:                      2,
		`eval_scores WHERE session_id = '` + shared + `'`:                   1,
		`calls WHERE tenant = 'beta'`:                                       1,
		`traces WHERE trace_id = '` + plain + `'`:                           0,
		`spans WHERE trace_id = '` + plain + `'`:                            0,
		`traces_dirty WHERE trace_id = '` + mixed + `'`:                     1,
		`calls WHERE tenant = 'acme'`:                                       0,
		`eval_scores WHERE span_id = '` + tdHex("acme-span", 16) + `'`:      0,
		`eval_scores WHERE span_id = '` + tdHex("beta-span", 16) + `'`:      1,
		`registry_changes WHERE kind = 'tenant_deletion' AND name = 'acme'`: 2,
	} {
		if n := delCount(t, st, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
}

// Every kind goes in batches: with batches of 2, a tenant with three worlds (more ledger rows, traces, sessions, runs
// and named rows than one batch holds) and an imported run of 5 results loses all of them, each counted once, and the
// dry run counts the same; the other tenant's three worlds stay. No transaction deletes more than 2 results or 2
// ledger rows.
func TestDeleteTenantDataBatches(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	store.SetTenantBatches(t, 2, 2, 2)
	for i := range 3 {
		tdWorldAs(t, st, "demo", "beta", fmt.Sprintf("beta-%d", i))
	}
	beta := tdCounts(t, st)
	var want core.TenantDeletion
	for i := range 3 {
		want.Add(tdWorldAs(t, st, "demo", "acme", fmt.Sprintf("acme-%d", i)))
	}
	tdRun(t, st, "demo", "acme", "", 5)
	want.Add(core.TenantDeletion{EvalRuns: 1, EvalResults: 5, Scores: 5, LabelItems: 1})
	// Each deleted result and ledger row records the transaction that deleted it.
	tdExec(t, st, `CREATE TABLE td_deleted (tbl text, xid bigint)`)
	tdExec(t, st, `CREATE FUNCTION td_deleted() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO td_deleted VALUES (TG_TABLE_NAME, txid_current()); RETURN OLD; END $$`)
	for _, table := range []string{"eval_results", "calls"} {
		tdExec(t, st, `CREATE TRIGGER td_deleted AFTER DELETE ON `+table+` FOR EACH ROW EXECUTE FUNCTION td_deleted()`)
	}

	dry, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, tdAudit)
	if err != nil || dry.Counts != want {
		t.Fatalf("dry run %+v %v, want %+v", dry.Counts, err, want)
	}
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil || res.Counts != want {
		t.Fatalf("delete %+v %v, want %+v", res.Counts, err, want)
	}
	if got := tdCounts(t, st); !maps.Equal(got, beta) {
		t.Errorf("rows after the delete %v, want beta's %v", got, beta)
	}
	rows, err := st.Pool().Query(ctx, `SELECT tbl, xid, count(*) FROM td_deleted GROUP BY 1, 2 HAVING count(*) > 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table string
		var xid, n int64
		if err := rows.Scan(&table, &xid, &n); err != nil {
			t.Fatal(err)
		}
		t.Errorf("transaction %d deleted %d rows of %s, more than a batch of 2", xid, n, table)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit); err != nil || res.Counts != (core.TenantDeletion{}) {
		t.Errorf("second run %+v %v, want nothing", res.Counts, err)
	}
}

// The dry run only reads: it takes none of the locks the delete takes, so it answers while another transaction holds
// the capture lock of acme's trace and row locks on acme's ledger rows and cache entries, and its counts equal the
// delete's.
func TestDeleteTenantDataDryRunTakesNoLocks(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	want := tdWorld(t, st, "demo", "acme")
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, q := range []string{
		`SELECT pg_advisory_xact_lock(hashtextextended('bobr.trace/demo/' || $1, 0))`,
		`SELECT 1 FROM calls WHERE project = 'demo' AND tenant = 'acme' AND $1 <> '' FOR UPDATE`,
		`SELECT 1 FROM response_cache WHERE project = 'demo' AND $1 <> '' FOR UPDATE`,
	} {
		if _, err := tx.Exec(ctx, q, tdHex("trace-acme", 32)); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	dryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dry, err := st.DeleteTenantData(dryCtx, "demo", "acme", "", true, tdAudit)
	if err != nil || dry.Counts != want {
		t.Fatalf("dry run under the locks: %+v %v, want %+v", dry.Counts, err, want)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil || res.Counts != dry.Counts {
		t.Fatalf("delete %+v %v, want the dry run's %+v", res.Counts, err, dry.Counts)
	}
}

// The delete writes its change before it deletes anything, in the transaction that deletes the tenant's keys and
// picks: a run that stops on an error leaves that started change, then one that says where it stopped, with the
// counts so far, and the tenant's keys and picks already gone. Running it again finishes the rest.
func TestDeleteTenantDataAuditFirst(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	want := tdWorld(t, st, "demo", "acme")
	tdExec(t, st, `CREATE FUNCTION td_refuse() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'ledger rows are held'; END $$`)
	tdExec(t, st, `CREATE TRIGGER td_refuse BEFORE DELETE ON calls FOR EACH STATEMENT EXECUTE FUNCTION td_refuse()`)

	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err == nil {
		t.Fatal("the delete went through a refused ledger delete")
	}
	if res.Counts.TenantKeys != 2 || res.Counts.Picks != 1 || res.Counts.Calls != 0 || res.ChangeID == 0 {
		t.Errorf("stopped run %+v (change %d), want the keys and picks deleted and no ledger row", res.Counts, res.ChangeID)
	}
	for q, n := range map[string]int{`tenant_keys WHERE tenant = 'acme'`: 0, `picks WHERE tenant = 'acme'`: 0,
		`calls WHERE tenant = 'acme'`: 3} {
		if got := delCount(t, st, q); got != n {
			t.Errorf("%s: %d after the stopped run, want %d", q, got, n)
		}
	}
	ch := tdChanges(t, st, "demo")
	if len(ch) != 2 {
		t.Fatalf("changes %v, want the started one and the stopped one", ch)
	}
	if c := ch[0]; c["stage"] != "started" || c["complete"] != false || c["reason"] != "the tenant left" {
		t.Errorf("first change %v, want the started one", c)
	} else if counts, _ := c["counts"].(map[string]any); counts["calls"] != 0.0 || counts["tenant_keys"] != 0.0 {
		t.Errorf("the started change counts %v, want zeros", counts)
	}
	if c := ch[1]; c["stage"] != "stopped" || c["complete"] != false || c["started_change"] != ch[0]["id"] {
		t.Errorf("second change %v, want the stopped one, naming the started one", c)
	} else if counts, _ := c["counts"].(map[string]any); counts["tenant_keys"] != 2.0 || counts["traces"] != 1.0 || counts["calls"] != 0.0 {
		t.Errorf("the stopped change counts %v, want what went before the error", counts)
	}

	tdExec(t, st, `DROP TRIGGER td_refuse ON calls`)
	again, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	total := res.Counts
	total.Add(again.Counts)
	if total != want {
		t.Errorf("the two runs deleted %+v, want %+v", total, want)
	}
	if ch := tdChanges(t, st, "demo"); len(ch) != 4 || ch[2]["stage"] != "started" || ch[3]["stage"] != "done" || ch[3]["complete"] != true ||
		ch[3]["started_change"] != ch[2]["id"] {
		t.Errorf("changes after the second run %v", ch)
	}
}

// A tenant delete refuses what it cannot run: no tenant, a tenant no call could carry, no actor, and no reason on a
// real run. A dry run needs no reason.
func TestDeleteTenantDataRefuses(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, c := range []struct {
		name, tenant string
		dry          bool
		a            core.Audit
	}{
		{"no tenant", "", true, tdAudit},
		{"spaces", " acme", true, tdAudit},
		{"control", "ac\x01me", true, tdAudit},
		{"no actor", "acme", true, core.Audit{Reason: "x", ActorKind: "key"}},
		{"no reason", "acme", false, core.Audit{Actor: "admin", ActorKind: "key"}},
	} {
		if _, err := st.DeleteTenantData(ctx, "demo", c.tenant, "", c.dry, c.a); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %v, want invalid", c.name, err)
		}
		if _, err := st.DeleteSessionScores(ctx, "demo", c.tenant, "s1", c.dry, c.a); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("session scores, %s: %v, want invalid", c.name, err)
		}
	}
	if _, err := st.DeleteSessionScores(ctx, "demo", "acme", "", true, tdAudit); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no session: %v, want invalid", err)
	}
	if _, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, core.Audit{Actor: "admin", ActorKind: "key"}); err != nil {
		t.Errorf("a dry run without a reason: %v", err)
	}
}

// A session scores delete removes the scores of one of acme's sessions: on the session itself, on acme's calls in it
// and on acme's trace in it (and its span). It leaves acme's other session, beta's session of the same name, beta's
// calls in it, and every call and trace. The dry run counts what it removes; a second run counts 0.
func TestDeleteSessionScores(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	type world struct{ call, trace string }
	seed := func(tenant, session string) world {
		call, trace := core.NewID(), tdHex(tenant+session, 32)
		tdCall(t, st, "demo", tenant, call, call, 1, session, trace)
		tdSummary(t, st, "demo", tenant, trace, session)
		tdSpan(t, st, "demo", tenant, trace, tdHex(tenant+session+"span", 16), session)
		tdScore(t, st, "demo", call, "", "", "", "")
		tdScore(t, st, "demo", "", trace, "", "", "")
		tdScore(t, st, "demo", "", trace, tdHex(tenant+session+"span", 16), "", "")
		tdScore(t, st, "demo", "", "", "", session, "")
		return world{call, trace}
	}
	one := seed("acme", "s1")
	seed("acme", "s2")
	seed("beta", "s3")
	before := delCount(t, st, `eval_scores`)

	dry, err := st.DeleteSessionScores(ctx, "demo", "acme", "s1", true, core.Audit{Actor: "admin", ActorKind: "key"})
	if err != nil || dry.Counts.Scores != 4 || !dry.DryRun || dry.ChangeID != 0 {
		t.Fatalf("dry run %+v %v, want 4 scores", dry, err)
	}
	if n := delCount(t, st, `eval_scores`); n != before {
		t.Fatalf("the dry run deleted scores: %d left of %d", n, before)
	}
	res, err := st.DeleteSessionScores(ctx, "demo", "acme", "s1", false, tdAudit)
	if err != nil || res.Counts != dry.Counts || res.ChangeID == 0 {
		t.Fatalf("delete %+v %v, want the dry run's %+v", res, err, dry.Counts)
	}
	for q, want := range map[string]int{
		`eval_scores`: before - 4,
		`eval_scores WHERE call_id = '` + one.call + `'`:   0,
		`eval_scores WHERE trace_id = '` + one.trace + `'`: 0,
		`eval_scores WHERE session_id = 's1'`:              0,
		`eval_scores WHERE session_id = 's2'`:              1,
		`eval_scores WHERE session_id = 's3'`:              1,
		`calls`:                                            3,
		`traces`:                                           3,
	} {
		if n := delCount(t, st, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
	ch := tdChanges(t, st, "demo")
	if len(ch) != 1 || ch[0]["name"] != "acme" || ch[0]["session"] != "s1" || ch[0]["scope"] != core.TenantDeleteSessionScores ||
		ch[0]["reason"] != "the tenant left" {
		t.Fatalf("changes %v", ch)
	}
	if counts, _ := ch[0]["counts"].(map[string]any); counts["scores"] != 4.0 {
		t.Errorf("the change's counts %v", counts)
	}

	again, err := st.DeleteSessionScores(ctx, "demo", "acme", "s1", false, tdAudit)
	if err != nil || again.Counts.Scores != 0 {
		t.Errorf("second run %+v %v, want 0", again, err)
	}

	// A session beta also carries keeps its own score, though acme's call and trace scores in it go.
	shared := "shared"
	acme, beta := core.NewID(), core.NewID()
	tdCall(t, st, "demo", "acme", acme, acme, 1, shared, "")
	tdCall(t, st, "demo", "beta", beta, beta, 1, shared, "")
	tdScore(t, st, "demo", acme, "", "", "", "")
	tdScore(t, st, "demo", beta, "", "", "", "")
	tdScore(t, st, "demo", "", "", "", shared, "")
	res, err = st.DeleteSessionScores(ctx, "demo", "acme", shared, false, tdAudit)
	if err != nil || res.Counts.Scores != 1 {
		t.Fatalf("shared session: %+v %v, want acme's call score only", res, err)
	}
	if n := delCount(t, st, `eval_scores WHERE session_id = $1 OR call_id = $2`, shared, beta); n != 2 {
		t.Errorf("%d of beta's and the session's scores left, want 2", n)
	}
	// Another tenant cannot reach beta's session through acme's name.
	if res, err := st.DeleteSessionScores(ctx, "demo", "acme", "s3", false, tdAudit); err != nil || res.Counts.Scores != 0 {
		t.Errorf("beta's session through acme: %+v %v, want 0", res, err)
	}

	// A session beta carries only through a span keeps its own score: in a trace summed up already (acme's summary and
	// root span, beta's child span), and in one not summed up yet (acme's call, beta's span of a trace still dirty).
	summed, summedTrace := "span-summed", tdHex("span-summed", 32)
	tdSummary(t, st, "demo", "acme", summedTrace, summed)
	tdSpan(t, st, "demo", "acme", summedTrace, tdHex("acme-root", 16), summed)
	tdSpan(t, st, "demo", "beta", summedTrace, tdHex("beta-child", 16), summed)
	tdExec(t, st, `DELETE FROM traces_dirty WHERE trace_id = $1`, summedTrace)
	dirty, acmeCall := "span-dirty", core.NewID()
	tdCall(t, st, "demo", "acme", acmeCall, acmeCall, 1, dirty, "")
	tdSpan(t, st, "demo", "beta", tdHex("span-dirty", 32), tdHex("beta-dirty", 16), dirty)
	for _, session := range []string{summed, dirty} {
		tdScore(t, st, "demo", "", "", "", session, "")
		dry, err := st.DeleteSessionScores(ctx, "demo", "acme", session, true, tdAudit)
		if err != nil || dry.Counts.Scores != 0 {
			t.Errorf("%s, dry run: %+v %v, want 0", session, dry, err)
		}
		if res, err := st.DeleteSessionScores(ctx, "demo", "acme", session, false, tdAudit); err != nil || res.Counts.Scores != 0 {
			t.Errorf("%s: %+v %v, want 0", session, res, err)
		}
		if n := delCount(t, st, `eval_scores WHERE session_id = $1`, session); n != 1 {
			t.Errorf("%s: %d session scores left, want 1", session, n)
		}
	}
}

// tdImported writes a run an import tagged with tenant (parent "" for none), with one result in each of sessions and
// a score on each that names the run and the session, as an import stores them, and answers the run's id and the
// results' ids.
func tdImported(t *testing.T, st *store.PG, project, tenant, parent string, sessions ...string) (string, []string) {
	t.Helper()
	run := core.NewID()
	var p any
	if parent != "" {
		p = parent
	}
	tdExec(t, st, `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind,
		tenant, parent_run) VALUES ($1, $2, 'import', '{}', '[]', 'client', 'done', 0, 'admin', 'key', $3, $4)`, run, project, tenant, p)
	var results []string
	for i, session := range sessions {
		result := core.NewID()
		tdExec(t, st, `INSERT INTO eval_results (id, run_id, project, case_id, session_id, candidate, split, status, state, output)
			VALUES ($1, $2, $3, $4, $5, 'imported', 'dev', 'ok', 'scored', '\x01')`, result, run, project, fmt.Sprintf("case-%d", i), session)
		tdExec(t, st, `INSERT INTO eval_scores (id, project, result_id, run_id, session_id, name, source, state, value)
			VALUES ($1, $2, $3, $4, $5, 'rating', 'imported', 'scored', 1)`, core.NewID(), project, result, run, session)
		results = append(results, result)
	}
	return run, results
}

// The session scores delete reaches imported ratings: of session chat-1 it deletes the results of acme's imported run
// and of the rescore made from it, with their scores and label items. It leaves their results of chat-2, beta's run
// and a run that names no tenant, both with results of chat-1, and the runs themselves. The dry run counts the same,
// and a second run counts 0.
func TestDeleteSessionScoresImported(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	run, results := tdImported(t, st, "demo", "acme", "", "chat-1", "chat-1", "chat-2")
	tdImported(t, st, "demo", "", run, "chat-1") // a rescore: it names no tenant
	tdImported(t, st, "demo", "beta", "", "chat-1")
	tdImported(t, st, "demo", "", "", "chat-1")
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, reason, status)
		VALUES ($1, 'demo', 'tone', $2, $3, 'sampled', 'pending')`, core.NewID(), "result:"+results[0], results[0])

	want := core.SessionScoreDeletion{Scores: 3, EvalResults: 3, LabelItems: 1}
	dry, err := st.DeleteSessionScores(ctx, "demo", "acme", "chat-1", true, tdAudit)
	if err != nil || dry.Counts != want {
		t.Fatalf("dry run %+v %v, want %+v", dry.Counts, err, want)
	}
	res, err := st.DeleteSessionScores(ctx, "demo", "acme", "chat-1", false, tdAudit)
	if err != nil || res.Counts != want {
		t.Fatalf("delete %+v %v, want %+v", res.Counts, err, want)
	}
	for q, n := range map[string]int{
		`eval_results r JOIN eval_runs u ON u.id = r.run_id WHERE r.session_id = 'chat-1' AND (u.tenant = 'acme' OR u.parent_run IS NOT NULL)`: 0,
		`eval_results WHERE session_id = 'chat-1'`: 2, // beta's and the untagged run's
		`eval_scores WHERE session_id = 'chat-1'`:  2,
		`eval_results WHERE session_id = 'chat-2'`: 1,
		`eval_scores WHERE session_id = 'chat-2'`:  1,
		`eval_label_items`:                         0,
		`eval_runs`:                                4,
	} {
		if got := delCount(t, st, q); got != n {
			t.Errorf("%s: %d, want %d", q, got, n)
		}
	}
	if ch := tdChanges(t, st, "demo"); len(ch) != 1 {
		t.Errorf("changes %v, want one", ch)
	} else if counts, _ := ch[0]["counts"].(map[string]any); counts["eval_results"] != 3.0 || counts["label_items"] != 1.0 {
		t.Errorf("the change's counts %v", counts)
	}
	if again, err := st.DeleteSessionScores(ctx, "demo", "acme", "chat-1", false, tdAudit); err != nil || again.Counts != (core.SessionScoreDeletion{}) {
		t.Errorf("second run %+v %v, want nothing", again.Counts, err)
	}
}

// A session id is the app's own string, so two tenants can carry the same one. Beta's import put a result in session
// conv-1, where acme has a call and beta has no call, trace or span: the session is not acme's alone, so deleting acme
// leaves beta's result, the score and the label item on it, and the dry run counts the same.
func TestDeleteTenantDataImportedSessionCollision(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	call := core.NewID()
	tdCall(t, st, "demo", "acme", call, call, 1, "conv-1", "")
	_, betaResults := tdImported(t, st, "demo", "beta", "", "conv-1")
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, reason, status)
		VALUES ($1, 'demo', 'tone', $2, $3, 'sampled', 'pending')`, core.NewID(), "result:"+betaResults[0], betaResults[0])
	tdScore(t, st, "demo", "", "", "", "conv-1", "") // the session's own score: beta's too

	dry, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantDeletion{Calls: 1}); res.Counts != want || dry.Counts != want {
		t.Errorf("deleted %+v, the dry run counted %+v, want %+v", res.Counts, dry.Counts, want)
	}
	for q, n := range map[string]int{
		`eval_results r JOIN eval_runs u ON u.id = r.run_id WHERE u.tenant = 'beta'`: 1,
		`eval_scores e JOIN eval_runs u ON u.id = e.run_id WHERE u.tenant = 'beta'`:  1,
		`eval_label_items`: 1,
		`eval_scores WHERE session_id = 'conv-1' AND result_id IS NULL`: 1,
	} {
		if got := delCount(t, st, q); got != n {
			t.Errorf("beta's rows: %s: %d left, want %d", q, got, n)
		}
	}
}

// Whose a session is is decided again in each batch: beta's call joins acme's session chat-acme while the run deletes
// acme's imported runs, the step before the sessions, so the session's own score and comment stay; the trace step
// keeps beta's span in acme's trace as well.
func TestDeleteTenantDataSessionOwnershipRace(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdWorld(t, st, "demo", "acme")
	tdExec(t, st, `CREATE FUNCTION td_join() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		  INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor,
		    vendor_model, status, cost_source, trusted, source, tenant, session_id, trace_id)
		  SELECT gen_random_uuid(), gen_random_uuid(), 1, 'demo', now(), 'support.reply', 'support', 'default', 'chat', 'small',
		    'fake', 'small-1', 'ok', 'price', true, 'gateway', 'beta', 'chat-acme', ''
		  WHERE NOT EXISTS (SELECT 1 FROM calls WHERE tenant = 'beta');
		  INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, tenant)
		  SELECT 'demo', '`+tdHex("trace-acme", 32)+`', 'beefbeefbeefbeef', gen_random_uuid(), 'x', 'span', 'internal', now(), now(), 'ok', 'beta'
		  WHERE NOT EXISTS (SELECT 1 FROM spans WHERE tenant = 'beta');
		  RETURN NULL;
		END $$`)
	tdExec(t, st, `CREATE TRIGGER td_join AFTER DELETE ON eval_runs FOR EACH STATEMENT EXECUTE FUNCTION td_join()`)
	if _, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit); err != nil {
		t.Fatal(err)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'beta' AND session_id = 'chat-acme'`); n != 1 {
		t.Fatalf("beta's call did not join: %d", n)
	}
	for q, n := range map[string]int{
		`spans WHERE tenant = 'beta'`: 1,
		`eval_scores WHERE session_id = 'chat-acme' AND call_id IS NULL AND trace_id IS NULL AND result_id IS NULL`: 1,
		`trace_comments WHERE session_id = 'chat-acme' AND trace_id = ''`:                                           1,
		`eval_label_items WHERE session_id = 'chat-acme'`:                                                           1,
		`eval_results WHERE session_id = 'chat-acme'`:                                                               1,
	} {
		if got := delCount(t, st, q); got != n {
			t.Errorf("now shared with beta: %s: %d left, want %d", q, got, n)
		}
	}
}

// Each session batch reads the foreign runs again: beta's import lands after the plan read them (here while the run
// deletes acme's imported runs, the step before the sessions), with a result in acme's session chat-acme. The session
// is now shared, so beta's result, the score on it and the session's own score stay.
func TestDeleteTenantDataForeignImportAfterPlan(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdWorld(t, st, "demo", "acme")
	tdExec(t, st, `CREATE FUNCTION td_import() RETURNS trigger LANGUAGE plpgsql AS $$
		DECLARE run uuid := '00000000-0000-0000-0000-0000000000b2'; res uuid := '00000000-0000-0000-0000-0000000000b3';
		BEGIN
		  IF NOT EXISTS (SELECT 1 FROM eval_runs WHERE id = run) THEN
		    INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind, tenant)
		    VALUES (run, 'demo', 'import', '{}', '[]', 'client', 'done', 0, 'admin', 'key', 'beta');
		    INSERT INTO eval_results (id, run_id, project, case_id, session_id, candidate, split, status, state, output)
		    VALUES (res, run, 'demo', 'b-1', 'chat-acme', 'imported', 'dev', 'ok', 'scored', '\x01');
		    INSERT INTO eval_scores (id, project, result_id, run_id, session_id, name, source, state, value)
		    VALUES (gen_random_uuid(), 'demo', res, run, 'chat-acme', 'r', 'imported', 'scored', 1);
		  END IF;
		  RETURN OLD;
		END $$`)
	tdExec(t, st, `CREATE TRIGGER td_import AFTER DELETE ON eval_runs FOR EACH ROW EXECUTE FUNCTION td_import()`)
	if _, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit); err != nil {
		t.Fatal(err)
	}
	for q, n := range map[string]int{
		`eval_results WHERE run_id = '00000000-0000-0000-0000-0000000000b2'`:                                        1,
		`eval_scores WHERE result_id = '00000000-0000-0000-0000-0000000000b3'`:                                      1,
		`eval_scores WHERE session_id = 'chat-acme' AND call_id IS NULL AND trace_id IS NULL AND result_id IS NULL`: 1,
	} {
		if got := delCount(t, st, q); got != n {
			t.Errorf("beta's import landed after the plan: %s: %d left, want %d", q, got, n)
		}
	}
}

// A call and a span of acme that arrive after the ledger step stay, and the run says so: its answer and its done
// change have complete false, with the call and the span in remaining. A rerun deletes them and has complete true.
func TestDeleteTenantDataLateCallNotComplete(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdWorld(t, st, "demo", "acme")
	late := tdHex("late", 32)
	tdExec(t, st, `CREATE FUNCTION td_late() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		  INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor,
		    vendor_model, status, cost_source, trusted, source, tenant, session_id, trace_id)
		  VALUES (gen_random_uuid(), gen_random_uuid(), 1, 'demo', now(), 'support.reply', 'support', 'default', 'chat', 'small',
		    'fake', 'small-1', 'ok', 'price', true, 'gateway', 'acme', 'late-session', '`+late+`');
		  INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, tenant)
		  VALUES ('demo', '`+late+`', 'abababababababab', gen_random_uuid(), 'x', 'span', 'internal', now(), now(), 'ok', 'acme');
		  RETURN NULL;
		END $$`)
	tdExec(t, st, `CREATE TRIGGER td_late AFTER DELETE ON ab_archive_experiments FOR EACH STATEMENT EXECUTE FUNCTION td_late()`)
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantRemaining{Calls: 1, Spans: 1}); res.Complete == nil || *res.Complete || res.Remaining == nil ||
		*res.Remaining != want {
		t.Errorf("answered complete %v, remaining %+v, want false with %+v", res.Complete, res.Remaining, want)
	}
	ch := tdChanges(t, st, "demo")
	last := ch[len(ch)-1]
	remaining, _ := last["remaining"].(map[string]any)
	if last["stage"] != "done" || last["complete"] != false || remaining["calls"] != 1.0 || remaining["spans"] != 1.0 {
		t.Errorf("done change %v, want complete false with the late call and span remaining", last)
	}
	tdExec(t, st, `DROP TRIGGER td_late ON ab_archive_experiments`)
	again, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts.Calls != 1 || again.Counts.Spans != 1 || again.Counts.Traces != 1 {
		t.Errorf("the rerun deleted %+v, want the late call, span and trace", again.Counts)
	}
	if ch := tdChanges(t, st, "demo"); ch[len(ch)-1]["complete"] != true {
		t.Errorf("the rerun's done change %v, want complete true", ch[len(ch)-1])
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme'`) + delCount(t, st, `spans WHERE tenant = 'acme'`); n != 0 {
		t.Errorf("%d of acme's ledger rows and spans left after the rerun", n)
	}
}

// A span of acme that comes with no ledger row (an agent or tool span, which often arrives last) and lands after the
// trace step stays, and the run says so: complete false with the span in remaining, counted while its trace is not
// summed up yet (the span's write marks it). A rerun deletes it and has complete true.
func TestDeleteTenantDataLateSpanNotComplete(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdWorld(t, st, "demo", "acme")
	late := tdHex("late-span", 32)
	tdExec(t, st, `CREATE FUNCTION td_late_span() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		  INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, tenant, session_id)
		  VALUES ('demo', '`+late+`', 'cdcdcdcdcdcdcdcd', gen_random_uuid(), 'tool', 'span', 'internal', now(), now(), 'ok', 'acme',
		    'late-s')
		  ON CONFLICT DO NOTHING;
		  RETURN NULL;
		END $$`)
	tdExec(t, st, `CREATE TRIGGER td_late_span AFTER DELETE ON ab_archive_experiments FOR EACH STATEMENT EXECUTE FUNCTION td_late_span()`)
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantRemaining{Spans: 1}); res.Complete == nil || *res.Complete || res.Remaining == nil || *res.Remaining != want {
		t.Errorf("answered complete %v, remaining %+v, want false with %+v", res.Complete, res.Remaining, want)
	}
	tdExec(t, st, `DROP TRIGGER td_late_span ON ab_archive_experiments`)
	again, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts.Spans != 1 || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun deleted %+v and answered complete %v, want the late span and true", again.Counts, again.Complete)
	}
	if n := delCount(t, st, `spans WHERE tenant = 'acme'`); n != 0 {
		t.Errorf("%d of acme's spans left after the rerun", n)
	}
}

// What the docs warn of: a capture is written off the call path, and one that lands after the batch that deleted its
// call has nothing left that ties it to the tenant. A rerun cannot find it and answers complete, so the docs say to
// stop the tenant's traffic and wait for queued captures before the delete, not after.
func TestDeleteTenantDataCaptureAfterItsCallStays(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	call := core.NewID()
	tdCall(t, st, "demo", "acme", call, call, 1, "s-late", "")
	if _, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit); err != nil {
		t.Fatal(err)
	}
	putCapture(t, st, "demo", call) // the queued capture lands
	again, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts.Captures != 0 || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun deleted %d captures and answered complete %v, want 0 and true", again.Counts.Captures, again.Complete)
	}
	if n := delCount(t, st, `captures WHERE call_id = $1`, call); n != 1 {
		t.Errorf("captures of the deleted call: %d left, want the late one kept", n)
	}
}

// Of a trace beta shares, acme's span goes with its media; beta's span keeps its own. The dry run counts the media.
func TestDeleteTenantDataOwnSpanMedia(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	mixed := tdHex("mixed", 32)
	tdSummary(t, st, "demo", "beta", mixed, "")
	tdSpan(t, st, "demo", "acme", mixed, tdHex("acme-span", 16), "")
	tdSpan(t, st, "demo", "beta", mixed, tdHex("beta-span", 16), "")
	putMedia(t, st, "demo", mixed, tdHex("acme-span", 16), time.Now(), time.Now().Add(24*time.Hour))
	putMedia(t, st, "demo", mixed, tdHex("beta-span", 16), time.Now(), time.Now().Add(24*time.Hour))
	dry, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantDeletion{Spans: 1, Media: 1}); res.Counts != want || dry.Counts != want {
		t.Errorf("deleted %+v, the dry run counted %+v, want %+v", res.Counts, dry.Counts, want)
	}
	for span, n := range map[string]int{tdHex("acme-span", 16): 0, tdHex("beta-span", 16): 1} {
		if got := delCount(t, st, `trace_media WHERE span_id = $1`, span); got != n {
			t.Errorf("media of span %s: %d left, want %d", span, got, n)
		}
	}
}

// A session scores delete reaches only the traces of its own session: acme's call in session s1 sits in a trace whose
// summary puts it in session s2, so the s1 delete takes the call's score and leaves the trace's.
func TestDeleteSessionScoresOtherSessionTrace(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	trace := tdHex("t-s2", 32)
	tdSummary(t, st, "demo", "acme", trace, "s2")
	tdSpan(t, st, "demo", "acme", trace, tdHex("root", 16), "s2")
	c := core.NewID()
	tdCall(t, st, "demo", "acme", c, c, 1, "s1", trace)
	tdScore(t, st, "demo", c, "", "", "", "")
	tdScore(t, st, "demo", "", trace, "", "", "")
	dry, err := st.DeleteSessionScores(ctx, "demo", "acme", "s1", true, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.DeleteSessionScores(ctx, "demo", "acme", "s1", false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts.Scores != 1 || dry.Counts.Scores != 1 {
		t.Errorf("deleted %+v, the dry run counted %+v, want the call's score only", res.Counts, dry.Counts)
	}
	if n := delCount(t, st, `eval_scores WHERE trace_id = $1`, trace); n != 1 {
		t.Errorf("session s1's delete removed the score of acme's trace in s2: %d left", n)
	}
}

// A capture of another tenant, on a trace of its own, never waits out a batch of a tenant delete: the data batches
// take no project lock, so PutCapture, which takes that lock shared and answers busy after 200ms, stores it while a
// batch of each kind (imported runs, sessions, traces, ledger rows) is held open.
func TestDeleteTenantDataCapturesNotBusy(t *testing.T) {
	for _, table := range []string{"eval_results", "trace_comments", "spans", "calls"} {
		t.Run(table, func(t *testing.T) {
			ctx := context.Background()
			st := testdb.Store(t)
			newProject(t, st, "demo")
			tdWorld(t, st, "demo", "acme")
			// The first batch that deletes from table waits, its transaction open, on a lock the test holds.
			const key = 424242
			tdExec(t, st, `CREATE FUNCTION td_hold() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN PERFORM pg_advisory_xact_lock(424242); RETURN NULL; END $$`)
			tdExec(t, st, `CREATE TRIGGER td_hold AFTER DELETE ON `+table+` FOR EACH STATEMENT EXECUTE FUNCTION td_hold()`)
			conn, err := st.Pool().Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Release()
			if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
				done <- err
			}()
			for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
				var n int
				if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND objid = $1 AND NOT granted`,
					key).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n > 0 {
					break
				}
				if time.Since(start) > 10*time.Second {
					t.Fatalf("no batch of %s waits on the lock", table)
				}
			}
			capture := core.Capture{CallID: core.NewID(), Project: "demo", TraceID: tdHex("other-trace", 32), CreatedAt: time.Now(),
				ExpiresAt: time.Now().Add(time.Hour)}
			start := time.Now()
			perr := st.PutCapture(ctx, capture, []byte("req"), []byte("resp"))
			took := time.Since(start)
			if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, key); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if perr != nil {
				t.Errorf("a capture of another trace while a batch of %s is open: %v after %s", table, perr, took.Round(time.Millisecond))
			}
		})
	}
}
