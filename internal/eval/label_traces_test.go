// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The label queue over traces and sessions (observability task 76): what enqueue takes from traces, a run of a
// trace suite and the trace_online feed, what next hands out and what submit writes.

// ltYes is a submit with yes on every criterion of agent-quality.
const ltYes = `{"choices":{"right_tools":"yes","no_loops":"yes","grounded":"yes"}}`

// ltEnv is trEnv with $T, $L, $R and $V posted in the last 10 minutes and settled, the trace evals applied,
// rubric helpful (a call rubric) and a change key.
func ltEnv(t *testing.T) *labelEnv {
	t.Helper()
	e := trEnv(t)
	at := time.Now().Add(-10 * time.Minute)
	for i, file := range []string{"agent-run.json", "agent-loop.json", "agent-run-3.json", "agent-secret-vip.json"} {
		trPost(t, e, file, at.Add(time.Duration(i)*time.Minute))
	}
	trSettle(t, e)
	trApply(t, e)
	e.Put(t, core.KindRubric, "helpful", helpfulRubric(0))
	return &labelEnv{Env: e, change: labelKey(t, e, "labels-change", core.RoleChange)}
}

// ltSince is an hour ago, as an enqueue body writes it.
func ltSince() string { return time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) }

// ltIDs writes trace ids as a JSON array.
func ltIDs(ids ...string) string {
	b, _ := json.Marshal(ids) // strings always marshal
	return string(b)
}

// ltItem is one row of eval_label_items.
type ltItem struct {
	id, key, traceID, sessionID, resultID, reason, status string
	priority                                              int
}

// ltItems answers rubric's items in queue order.
func (le *labelEnv) ltItems(t *testing.T, rubric string) []ltItem {
	t.Helper()
	rows, err := le.Srv.Store.Pool().Query(context.Background(), `SELECT id::text, subject_key, coalesce(trace_id, ''),
		coalesce(session_id, ''), coalesce(result_id::text, ''), reason, status, priority FROM eval_label_items
		WHERE project = $1 AND rubric = $2 ORDER BY priority DESC, created_at, id`, le.Srv.Project, rubric)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []ltItem
	for rows.Next() {
		var it ltItem
		if err := rows.Scan(&it.id, &it.key, &it.traceID, &it.sessionID, &it.resultID, &it.reason, &it.status, &it.priority); err != nil {
			t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

// ltKeys answers the subject keys of items, sorted.
func ltKeys(items []ltItem) []string {
	var keys []string
	for _, it := range items {
		keys = append(keys, it.key)
	}
	slices.Sort(keys)
	return keys
}

// ltNext takes the next item of rubric with the admin key and answers it, nil for none, and the raw answer.
func (le *labelEnv) ltNext(t *testing.T, rubric string) (*core.LabelTask, []byte) {
	t.Helper()
	status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/next", `{"rubric":"`+rubric+`"}`)
	if status != http.StatusOK {
		t.Fatalf("next %s: %d %s", rubric, status, out)
	}
	var ans struct {
		Item *core.LabelTask `json:"item"`
	}
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatal(err)
	}
	return ans.Item, out
}

// ltSampleKey is the label sample key of an id, worked out apart from the code: sha256 of the salt, a NUL and the id.
func ltSampleKey(id string) []byte {
	sum := sha256.Sum256([]byte("bobr:label-sample:v1\x00" + id))
	return sum[:]
}

// Acceptance step 37's enqueue: where tag:vip over the last hour queues $T and $R and skips the sensitive $V.
func TestEnqueueFromTraces(t *testing.T) {
	le := ltEnv(t)
	out := le.Srv.MustCLI(t, "label", "enqueue", "--rubric", "agent-quality", "--from-traces", "--where", "tag:vip", "--since", "1h", "--json")
	var res api.EnqueueLabelsResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || res != (api.EnqueueLabelsResult{Added: 2, Skipped: 1}) {
		t.Fatalf("label enqueue --from-traces: %v %s, want added 2, duplicates 0, skipped 1", err, out)
	}
	body := `{"rubric":"agent-quality","traces":{"where":"tag:vip","since":"` + ltSince() + `"}}`
	items := le.ltItems(t, "agent-quality")
	if got, want := ltKeys(items), slices.Sorted(slices.Values([]string{"trace:" + trR, "trace:" + trT})); !slices.Equal(got, want) {
		t.Fatalf("subject keys %v, want %v", got, want)
	}
	for _, it := range items {
		if it.traceID != strings.TrimPrefix(it.key, "trace:") || it.sessionID != "" || it.resultID != "" || it.reason != "sample" ||
			it.priority != 100 || it.status != core.LabelPending {
			t.Errorf("item %+v, want trace_id from its key, reason sample, priority 100, pending", it)
		}
	}
	// A trace already queued for the rubric is a duplicate.
	if res, out := le.enqueue(t, body, http.StatusOK); res != (api.EnqueueLabelsResult{Duplicates: 2, Skipped: 1}) {
		t.Fatalf("the same enqueue again: %s, want duplicates 2 and skipped 1", out)
	}
	ids := `{"rubric":"agent-quality","traces":{"trace_ids":` + ltIDs(trV) + `}}`
	if res, out := le.enqueue(t, ids, http.StatusOK); res != (api.EnqueueLabelsResult{Skipped: 1}) {
		t.Fatalf("enqueue $V: %s, want skipped 1", out)
	}
	if n := len(le.ltItems(t, "agent-quality")); n != 2 {
		t.Fatalf("%d items, want 2", n)
	}
}

// Every 400 of an enqueue from traces, each with nothing queued; the limits of 100 ids and n 1000 met; n and the
// sample key picking the items.
func TestEnqueueTraceChecks(t *testing.T) {
	le := ltEnv(t)
	since := ltSince()
	var many []string
	for i := range 101 {
		many = append(many, fmt.Sprintf("%032x", 0xabc000+i))
	}
	for _, c := range []struct{ name, body, want string }{
		{"two sources", `{"rubric":"agent-quality","run":"` + core.NewID() + `","traces":{"trace_ids":` + ltIDs(trT) + `}}`,
			"set one of run, calls and traces"},
		{"no source", `{"rubric":"agent-quality"}`, "set one of run, calls and traces"},
		{"both traces fields", `{"rubric":"agent-quality","traces":{"trace_ids":` + ltIDs(trT) + `,"where":"tag:vip","since":"` + since + `"}}`,
			"set traces.trace_ids or traces.where, not both"},
		{"neither traces field", `{"rubric":"agent-quality","traces":{}}`, "set traces.trace_ids or traces.where"},
		{"101 ids", `{"rubric":"agent-quality","traces":{"trace_ids":` + ltIDs(many...) + `}}`, "at most 100 traces.trace_ids"},
		{"a bad id", `{"rubric":"agent-quality","traces":{"trace_ids":` + ltIDs(trT, strings.Repeat("0", 32)) + `}}`,
			"traces.trace_ids[1] must be 32 lowercase hex characters, not all zeros"},
		{"where without since", `{"rubric":"agent-quality","traces":{"where":"tag:vip"}}`, "traces.since is required with traces.where"},
		{"until before since", `{"rubric":"agent-quality","traces":{"where":"tag:vip","since":"` + since + `","until":"` +
			time.Now().Add(-2*time.Hour).UTC().Format(time.RFC3339) + `"}}`, "traces.since must be before traces.until"},
		{"n 1001", `{"rubric":"agent-quality","traces":{"where":"tag:vip","since":"` + since + `","n":1001}}`, "traces.n must be from 0 to 1000"},
		{"n below 0", `{"rubric":"agent-quality","traces":{"trace_ids":` + ltIDs(trT) + `,"n":-1}}`, "traces.n must be from 0 to 1000"},
		{"a bad where", `{"rubric":"agent-quality","traces":{"where":"color:red","since":"` + since + `"}}`, ""},
		{"traces on a call rubric", `{"rubric":"helpful","traces":{"trace_ids":` + ltIDs(trT) + `}}`,
			"rubric helpful is a call rubric: enqueue calls or a run"},
		{"calls on a trace rubric", `{"rubric":"agent-quality","calls":{"operation":"support.reply","since":"` + since + `"}}`,
			"rubric agent-quality is a trace rubric: enqueue traces or a run"},
	} {
		_, out := le.enqueue(t, c.body, http.StatusBadRequest)
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &e); err != nil || e.Error.Message == "" || (c.want != "" && e.Error.Message != c.want) {
			t.Errorf("%s: %s, want the message %q", c.name, out, c.want)
		}
	}
	if items := append(le.ltItems(t, "agent-quality"), le.ltItems(t, "helpful")...); len(items) != 0 {
		t.Fatalf("the refused enqueues queued %+v", items)
	}

	// 100 ids and n 1000 are taken: 100 traces not stored are skipped.
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","traces":{"trace_ids":`+ltIDs(many[:100]...)+`,"n":1000}}`,
		http.StatusOK); res != (api.EnqueueLabelsResult{Skipped: 100}) {
		t.Fatalf("100 ids not stored: %s, want skipped 100", out)
	}
	// n 1 takes the id with the smallest sample key.
	pick := []string{trT, trR, trL}
	slices.SortFunc(pick, func(a, b string) int { return bytes.Compare(ltSampleKey(a), ltSampleKey(b)) })
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","traces":{"trace_ids":`+ltIDs(trT, trR, trL)+`,"n":1}}`,
		http.StatusOK); res != (api.EnqueueLabelsResult{Added: 1}) {
		t.Fatalf("n 1: %s, want added 1", out)
	}
	if got := ltKeys(le.ltItems(t, "agent-quality")); !slices.Equal(got, []string{"trace:" + pick[0]}) {
		t.Fatalf("n 1 queued %v, want trace:%s, the smallest sample key", got, pick[0])
	}
}

// n defaults to 50, and a where reads at most 1,000 traces, newest first.
func TestEnqueueTraceLimits(t *testing.T) {
	e := trEnv(t)
	trApply(t, e)
	le := &labelEnv{Env: e, change: labelKey(t, e, "labels-change", core.RoleChange)}
	base := time.Now().Add(-30 * time.Minute)
	ids := trTraces(t, e, "bulk", 0x20000, 1010, func(i int) time.Time { return base.Add(time.Duration(i) * 10 * time.Millisecond) })
	trSettle(t, e)
	where := `{"rubric":"agent-quality","traces":{"where":"tag:bulk","since":"` + ltSince() + `"%s}}`
	if res, out := le.enqueue(t, fmt.Sprintf(where, ""), http.StatusOK); res != (api.EnqueueLabelsResult{Added: 50}) {
		t.Fatalf("no n: %s, want added 50", out)
	}
	if res, out := le.enqueue(t, fmt.Sprintf(where, `,"n":1000`), http.StatusOK); res != (api.EnqueueLabelsResult{Added: 950, Duplicates: 50}) {
		t.Fatalf("n 1000: %s, want added 950 and duplicates 50", out)
	}
	queued := map[string]bool{}
	for _, it := range le.ltItems(t, "agent-quality") {
		queued[it.traceID] = true
	}
	for _, id := range ids[:10] {
		if queued[id] {
			t.Errorf("trace %s, one of the 10 oldest past the 1,000 read, is queued", id)
		}
	}
}

// A session rubric queues the sessions of the traces picked; a trace with no session, and a session with a
// sensitive trace, are skipped.
func TestEnqueueSessions(t *testing.T) {
	le := ltEnv(t)
	plain := trTraces(t, le.Env, "plain", 0x500, 1, func(int) time.Time { return time.Now().Add(-time.Minute) })
	// A sensitive turn of sess-70, $R's session.
	at := time.Now().Add(-2 * time.Minute)
	trPostJSON(t, le.Env, fmt.Appendf(nil, `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[{"traceId":"9b9cadbecfd0e1f2031425364758697a","spanId":"f000000000000002","name":"invoke_agent secret-bot","kind":1,
		"startTimeUnixNano":"%d","endTimeUnixNano":"%d","attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"invoke_agent"}},
		{"key":"bobr.operation","value":{"stringValue":"support.secret"}},{"key":"bobr.session","value":{"stringValue":"sess-70"}},
		{"key":"bobr.input","value":{"stringValue":"secret 7"}}]}]}]}]}`, at.UnixNano(), at.Add(time.Second).UnixNano()))
	trSettle(t, le.Env)

	body := `{"rubric":"session-quality","traces":{"trace_ids":` + ltIDs(trT) + `}}`
	if res, out := le.enqueue(t, body, http.StatusOK); res != (api.EnqueueLabelsResult{Added: 1}) {
		t.Fatalf("enqueue $T on session-quality: %s, want added 1", out)
	}
	items := le.ltItems(t, "session-quality")
	if len(items) != 1 || items[0].key != "session:sess-42" || items[0].sessionID != "sess-42" || items[0].traceID != "" {
		t.Fatalf("items %+v, want one session:sess-42 with its session_id", items)
	}
	body = `{"rubric":"session-quality","traces":{"trace_ids":` + ltIDs(plain[0], trR) + `}}`
	if res, out := le.enqueue(t, body, http.StatusOK); res != (api.EnqueueLabelsResult{Skipped: 2}) {
		t.Fatalf("a trace with no session and one of a session with a sensitive turn: %s, want skipped 2", out)
	}
	if n := len(le.ltItems(t, "session-quality")); n != 1 {
		t.Fatalf("%d items, want 1", n)
	}
}

// Acceptance step 37's next: with the admin key and no sign-in provider, a trace item is handed out with its
// transcript, input and output, and no judge's choice. A run of a trace suite queues its traces by trace id.
func TestNextTraceTask(t *testing.T) {
	le := ltEnv(t)
	run := trBackfill(t, le.Env, "agent-quality")
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","traces":{"trace_ids":`+ltIDs(trT)+`}}`, http.StatusOK); res.Added != 1 {
		t.Fatalf("enqueue $T: %s", out)
	}
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","run":"`+run.ID+`"}`, http.StatusOK); res != (api.EnqueueLabelsResult{Added: 2, Duplicates: 1}) {
		t.Fatalf("enqueue the backfill run: %s, want $L and $R added and $T a duplicate", out)
	}
	for _, it := range le.ltItems(t, "agent-quality") {
		if it.key != "trace:"+it.traceID || (it.traceID != trT && it.resultID == "") {
			t.Errorf("item %+v, want trace:<its trace id>, and a result from the run", it)
		}
	}

	task, out := le.ltNext(t, "agent-quality")
	if task == nil || task.Trace == nil || task.Trace.TraceID != trT || len(task.Trace.Steps) != 5 {
		t.Fatalf("next: %s, want $T with 5 steps", out)
	}
	if len(task.Input.Messages) != 1 || task.Input.Messages[0].Role != core.RoleUser || len(task.Input.Messages[0].Content) != 1 ||
		task.Input.Messages[0].Content[0].Text != task.Trace.Input || !strings.Contains(task.Trace.Input, "Where is order 1234?") {
		t.Errorf("input %+v, want one user message with the transcript's input", task.Input)
	}
	if task.Output == "" || task.Output != task.Trace.Output || task.Operation != "" || task.Variant != "" || task.Model != "" ||
		task.RunID != "" || task.CaseID != "" || task.Rubric != "agent-quality" || task.Reason != "sample" || task.LockedUntil.IsZero() {
		t.Errorf("next: %s", out)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	walkKeys(v, map[string]bool{"input": true, "trace": true}, func(k string) {
		switch k {
		case "judge", "choice", "choices", "score", "scores", "value":
			t.Errorf("next answered the key %q: %s", k, out)
		}
	})
}

// Acceptance step 37's submit: three yes on $T answer the judge's choices on it, write three human scores on $T and
// the example t-<$T> into labels.agent-quality, a trace dataset.
func TestSubmitTraceLabel(t *testing.T) {
	ctx := context.Background()
	le := ltEnv(t)
	trBackfill(t, le.Env, "agent-quality")
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","traces":{"trace_ids":`+ltIDs(trT)+`}}`, http.StatusOK); res.Added != 1 {
		t.Fatalf("enqueue $T: %s", out)
	}
	task, out := le.ltNext(t, "agent-quality")
	if task == nil || task.Trace == nil || task.Trace.TraceID != trT {
		t.Fatalf("next: %s, want $T", out)
	}
	jc := le.submit(t, "", task.ID, ltYes)
	yes := map[string]string{"right_tools": "yes", "no_loops": "yes", "grounded": "yes"}
	if jc == nil || jc.Judge != "agent-judge" || jc.Version != 1 || !maps.Equal(jc.Choices, yes) {
		t.Fatalf("judge %+v, want agent-judge version 1 with yes on all three", jc)
	}

	_, me := le.do(t, "", "GET", "/admin/v1/me", "")
	var p core.Principal
	if err := json.Unmarshal(me, &p); err != nil || p.Name == "" {
		t.Fatalf("me: %v %s", err, me)
	}
	// score list --trace $T: the three human scores.
	var list struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal([]byte(le.Srv.MustCLI(t, "score", "list", "--trace", trT, "--json")), &list); err != nil {
		t.Fatal(err)
	}
	human := map[string]string{}
	for _, sc := range list.Scores {
		if sc.Source != core.ScoreSourceHuman {
			continue
		}
		human[sc.Criterion] = sc.Choice
		if sc.TraceID != trT || sc.Labeler != p.Name || sc.Rubric != "agent-quality" || sc.ResultID != "" || sc.Value == nil || *sc.Value != 1 {
			t.Errorf("human score %+v, want on $T by %s", sc, p.Name)
		}
	}
	if !maps.Equal(human, yes) {
		t.Errorf("human scores %v on $T, want yes on all three", human)
	}

	// dataset show labels.agent-quality: subject trace, one case.
	var d core.Dataset
	if err := json.Unmarshal([]byte(le.Srv.MustCLI(t, "dataset", "show", "labels.agent-quality", "--json")), &d); err != nil {
		t.Fatal(err)
	}
	if d.Subject != core.SubjectTrace || d.Kind != core.DatasetLabels || d.Rubric != "agent-quality" || d.Cases != 1 {
		t.Fatalf("dataset %+v, want a labels dataset of subject trace with 1 case", d)
	}
	cases, _, err := le.Srv.Store.ListCases(ctx, le.Keys(), le.Srv.Project, "labels.agent-quality", core.CaseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 {
		t.Fatalf("%d cases, want 1", len(cases))
	}
	c := cases[0]
	if c.ID != "t-"+trT || c.Meta.SourceCase != "trace:"+trT || c.Meta.TraceID != trT || c.Trace == nil || len(c.Trace.Steps) != 5 ||
		c.Recorded == nil || len(c.Recorded.Content) != 1 || c.Recorded.Content[0].Text != c.Trace.Output ||
		len(c.Input.Messages) != 1 || c.Input.Messages[0].Content[0].Text != c.Trace.Input {
		t.Fatalf("case %s: meta %+v, recorded %+v, trace %v; want t-<$T> from trace:<$T> with its 5 steps", c.ID, c.Meta, c.Recorded, c.Trace != nil)
	}
	if labels := caseLabels(t, c); len(labels) != 1 || labels[0].Labeler != p.Name || !maps.Equal(labels[0].Choices, yes) {
		t.Fatalf("labels %+v, want one, yes on all three", labels)
	}
}

// A trace deleted after enqueue expires its item at next, which serves the next item; one deleted after next
// answers 409 at submit and expires its item.
func TestTraceLabelExpires(t *testing.T) {
	ctx := context.Background()
	le := ltEnv(t)
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","traces":{"trace_ids":`+ltIDs(trT, trR)+`}}`, http.StatusOK); res.Added != 2 {
		t.Fatalf("enqueue: %s", out)
	}
	items := le.ltItems(t, "agent-quality")
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	if _, err := le.Srv.Store.DeleteTrace(ctx, le.Srv.Project, items[0].traceID, false, audit); err != nil {
		t.Fatal(err)
	}
	task, out := le.ltNext(t, "agent-quality")
	if task == nil || task.ID != items[1].id || task.Trace == nil || task.Trace.TraceID != items[1].traceID {
		t.Fatalf("next: %s, want the second item", out)
	}
	if it, err := le.Srv.Store.GetLabelItem(ctx, le.Srv.Project, items[0].id); err != nil || it.Status != core.LabelExpired {
		t.Fatalf("the first item: %+v, %v; want expired", it, err)
	}

	if _, err := le.Srv.Store.DeleteTrace(ctx, le.Srv.Project, items[1].traceID, false, audit); err != nil {
		t.Fatal(err)
	}
	status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/"+task.ID+"/submit", ltYes)
	if status != http.StatusConflict || !strings.Contains(string(out), "item "+task.ID+": its trace text is gone") {
		t.Fatalf("submit after the delete: %d %s, want 409", status, out)
	}
	if it, err := le.Srv.Store.GetLabelItem(ctx, le.Srv.Project, task.ID); err != nil || it.Status != core.LabelExpired {
		t.Fatalf("the second item: %+v, %v; want expired", it, err)
	}
	if task, out := le.ltNext(t, "agent-quality"); task != nil {
		t.Fatalf("next: %s, want null", out)
	}
	if _, _, err := le.Srv.Store.ListCases(ctx, le.Keys(), le.Srv.Project, "labels.agent-quality", core.CaseFilter{}); err == nil {
		t.Errorf("labels.agent-quality exists after no label was kept")
	}
}

// The feed reads trace_online runs: agent-online with label_per_day 1 queues $R from its first run, and a second
// run the same day adds nothing.
func TestFeedFromTraceOnline(t *testing.T) {
	ctx := context.Background()
	e := trEnv(t)
	trApply(t, e)
	le := &labelEnv{Env: e, change: labelKey(t, e, "labels-change", core.RoleChange)}
	e.Put(t, core.KindSuite, "agent-online", core.SuiteSpec{Subject: core.SubjectTrace, Where: "tag:vip",
		Scorers: []core.ScorerSpec{{Name: "agent-judge", Type: core.ScorerJudge, Judge: "agent-judge"}},
		Online:  &core.OnlineSpec{Share: 1, Every: "1m", Settle: "10s", LabelPerDay: 1}})
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE registry_objects SET updated_at = now() - interval '5 minutes'
		WHERE project = $1 AND kind = 'suite' AND name = 'agent-online'`, e.Srv.Project); err != nil {
		t.Fatal(err)
	}
	written := trUpdatedAt(t, e, "agent-online")
	trPost(t, e, "agent-run-3.json", written.Add(time.Minute))
	trSettle(t, e)
	trRound(t, e, written.Add(2*time.Minute))
	runs := trRuns(t, e, "agent-online", core.RunKindTraceOnline)
	if len(runs) != 1 {
		t.Fatalf("%d trace_online runs, want 1", len(runs))
	}
	first := e.Wait(t, runs[0].ID)
	results := e.Results(t, first.ID)
	if len(results) != 1 || results[0].TraceID != trR {
		t.Fatalf("results %+v, want one on $R", results)
	}
	items := le.ltItems(t, "agent-quality")
	if len(items) != 1 || items[0].key != "trace:"+trR || items[0].traceID != trR || items[0].resultID != results[0].ID {
		t.Fatalf("items %+v, want trace:<$R> from the run's result", items)
	}
	task, out := le.ltNext(t, "agent-quality")
	if task == nil || task.Trace == nil || task.Trace.TraceID != trR || task.RunID != first.ID || task.CaseID != "t-"+trR {
		t.Fatalf("next: %s, want $R with the run and its case", out)
	}

	// $T, a vip trace in the next window: a second run scores it, and the day's allowance is spent.
	trPost(t, e, "agent-run.json", written.Add(150*time.Second))
	trSettle(t, e)
	trRound(t, e, written.Add(4*time.Minute))
	runs = trRuns(t, e, "agent-online", core.RunKindTraceOnline)
	if len(runs) != 2 {
		t.Fatalf("%d trace_online runs, want 2", len(runs))
	}
	second := e.Wait(t, runs[0].ID)
	if results := e.Results(t, second.ID); len(results) != 1 || results[0].TraceID != trT {
		t.Fatalf("the second run's results %+v, want one on $T", results)
	}
	if got := ltKeys(le.ltItems(t, "agent-quality")); !slices.Equal(got, []string{"trace:" + trR}) {
		t.Fatalf("items %v after the second run, want trace:<$R> only", got)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	if n, err := e.Srv.Store.CountOnlineLabels(ctx, e.Srv.Project, "agent-quality", "agent-online", day); err != nil || n != 1 {
		t.Fatalf("CountOnlineLabels: %d, %v; want 1", n, err)
	}
}

// Submitting a session item writes human scores on the session, the example s-<session> into labels.<rubric> of
// subject session, and answers the judge's choices read from the session's scores.
func TestSubmitSessionLabel(t *testing.T) {
	ctx := context.Background()
	le := ltEnv(t)
	run := trBackfill(t, le.Env, "session-quality")
	judged := trRunScores(t, le.Env, core.ScoreTarget{SessionID: "sess-42"}, run.ID)
	if len(judged) != 1 || judged[0].Criterion != "resolved" || judged[0].Choice == "" {
		t.Fatalf("the judge's scores on sess-42: %+v", judged)
	}
	if res, out := le.enqueue(t, `{"rubric":"session-quality","traces":{"trace_ids":`+ltIDs(trT)+`}}`, http.StatusOK); res.Added != 1 {
		t.Fatalf("enqueue sess-42: %s", out)
	}
	task, out := le.ltNext(t, "session-quality")
	if task == nil || task.Trace == nil || task.Trace.SessionID != "sess-42" {
		t.Fatalf("next: %s, want sess-42", out)
	}
	jc := le.submit(t, "", task.ID, `{"choices":{"resolved":"no"}}`)
	if jc == nil || jc.Judge != "session-judge" || !maps.Equal(jc.Choices, map[string]string{"resolved": judged[0].Choice}) {
		t.Fatalf("judge %+v, want session-judge with resolved %s", jc, judged[0].Choice)
	}
	scores, err := le.Srv.Store.ListTargetScores(ctx, le.Keys(), le.Srv.Project, core.ScoreTarget{SessionID: "sess-42"})
	if err != nil {
		t.Fatal(err)
	}
	var human []core.Score
	for _, sc := range scores {
		if sc.Source == core.ScoreSourceHuman {
			human = append(human, sc)
		}
	}
	if len(human) != 1 || human[0].SessionID != "sess-42" || human[0].TraceID != "" || human[0].Criterion != "resolved" ||
		human[0].Choice != "no" || human[0].Rubric != "session-quality" {
		t.Fatalf("human scores %+v, want resolved no on sess-42", human)
	}
	var d core.Dataset
	if err := json.Unmarshal([]byte(le.Srv.MustCLI(t, "dataset", "show", "labels.session-quality", "--json")), &d); err != nil {
		t.Fatal(err)
	}
	if d.Subject != core.SubjectSession || d.Kind != core.DatasetLabels || d.Rubric != "session-quality" || d.Cases != 1 {
		t.Fatalf("dataset %+v, want a labels dataset of subject session with 1 case", d)
	}
	cases, _, err := le.Srv.Store.ListCases(ctx, le.Keys(), le.Srv.Project, "labels.session-quality", core.CaseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 || cases[0].ID != "s-sess-42" || cases[0].Meta.SessionID != "sess-42" || cases[0].Trace == nil ||
		cases[0].Trace.SessionID != "sess-42" {
		t.Fatalf("cases %+v, want s-sess-42 of session sess-42", cases)
	}
}

// A session enqueue checks sessions in sample order until n are kept, and a session reached through a sensitive
// trace and a plain one counts once in skipped.
func TestEnqueueSessionsChecked(t *testing.T) {
	le := ltEnv(t)
	const secret = "9b9cadbecfd0e1f2031425364758697a" // a sensitive turn of sess-70, $R's session
	at := time.Now().Add(-2 * time.Minute)
	trPostJSON(t, le.Env, fmt.Appendf(nil, `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[{"traceId":%q,"spanId":"f000000000000002","name":"invoke_agent secret-bot","kind":1,
		"startTimeUnixNano":"%d","endTimeUnixNano":"%d","attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"invoke_agent"}},
		{"key":"bobr.operation","value":{"stringValue":"support.secret"}},{"key":"bobr.session","value":{"stringValue":"sess-70"}},
		{"key":"bobr.input","value":{"stringValue":"secret 7"}}]}]}]}]}`, secret, at.UnixNano(), at.Add(time.Second).UnixNano()))
	trSettle(t, le.Env)
	if bytes.Compare(ltSampleKey("sess-42"), ltSampleKey("sess-70")) >= 0 {
		t.Fatal("the test needs sess-42's sample key before sess-70's")
	}
	body := `{"rubric":"session-quality","traces":{"trace_ids":` + ltIDs(trR, secret) + `}}`
	if res, out := le.enqueue(t, body, http.StatusOK); res != (api.EnqueueLabelsResult{Skipped: 1}) {
		t.Fatalf("sess-70 through a plain and a sensitive trace: %s, want skipped 1", out)
	}
	body = `{"rubric":"session-quality","traces":{"trace_ids":` + ltIDs(trT, trR) + `,"n":1}}`
	if res, out := le.enqueue(t, body, http.StatusOK); res != (api.EnqueueLabelsResult{Added: 1}) {
		t.Fatalf("n 1 over sess-42 and sess-70: %s, want sess-42 added and sess-70 never checked", out)
	}
}

// With trace ids and no n every id is taken; a trace with a zero-retention call is skipped, as its transcript is
// refused.
func TestEnqueueTraceIDsAll(t *testing.T) {
	e := trEnv(t)
	trApply(t, e)
	le := &labelEnv{Env: e, change: labelKey(t, e, "labels-change", core.RoleChange)}
	ids := trTraces(t, e, "many", 0x30000, 61, func(int) time.Time { return time.Now().Add(-time.Minute) })
	zdr := ids[60]
	id := core.NewID()
	if _, err := e.Srv.Store.InsertCalls(context.Background(), []core.CallRow{{ID: id, CallID: id, Attempt: 1, Project: e.Srv.Project,
		StartedAt: time.Now().Add(-time.Minute), Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
		VendorModel: "small-1", Status: "ok", CostSource: core.CostPriceTable, Source: core.SourceGateway, Lane: core.LaneSync,
		TraceID: zdr, ParentSpanID: fmt.Sprintf("%016x", 0x30000+60), Privacy: "zdr"}}); err != nil {
		t.Fatal(err)
	}
	trSettle(t, e)
	if res, out := le.enqueue(t, `{"rubric":"agent-quality","traces":{"trace_ids":`+ltIDs(ids...)+`}}`, http.StatusOK); res !=
		(api.EnqueueLabelsResult{Added: 60, Skipped: 1}) {
		t.Fatalf("61 ids, one with a zero-retention call: %s, want added 60 and skipped 1", out)
	}
	for _, it := range le.ltItems(t, "agent-quality") {
		if it.traceID == zdr {
			t.Fatal("the trace with a zero-retention call is queued")
		}
	}
}
