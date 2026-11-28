// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// The traces of the fixtures in examples/traces.
const (
	trT = "0af7651916cd43dd8448eb211c80319c" // agent-run.json: session sess-42, tags beta and vip, a failed refund
	trL = "4bf92f3577b34da6a3ce929d0e0e4736" // agent-loop.json: tag loop, twelve lookups that answer not_found
	trR = "7a1b2c3d4e5f60718293a4b5c6d7e8f9" // agent-run-3.json: tag vip
	trV = "8b9cadbecfd0e1f2031425364758697a" // agent-secret-vip.json: tag vip, sensitive
)

// trEnv is evaltest's env for the trace runs: model judge-1 (JSON schema, as examples/evals/demo.yaml writes it),
// operation support.secret registered sensitive, and on the fake vendor the rules of examples/traces/judge-rules.json
// then those of examples/evals/fake-rules.json.
func trEnv(t *testing.T) *evaltest.Env {
	t.Helper()
	// Only the test's own rounds start trace_online runs, and only trSettle builds summaries: the summary job takes
	// dirty marks with SKIP LOCKED, so trSettle could return while the job still builds the rest.
	e := evaltest.Start(t, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "eval.trace_online" || j.Name == "observability.traces" })
	})
	e.Model(t, "judge-1", 100, 400, core.Capabilities{JSONSchema: true})
	e.Srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	var rules []json.RawMessage
	for _, file := range []string{"../../examples/traces/judge-rules.json", "../../examples/evals/fake-rules.json"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var list []json.RawMessage
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		rules = append(rules, list...)
	}
	body, _ := json.Marshal(rules) // raw messages always marshal
	req, err := http.NewRequest("PUT", e.Fake.URL+"/_fake/rules", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put the fake vendor's rules: %d", resp.StatusCode)
	}
	return e
}

var trFixtureTime = regexp.MustCompile(`([tT]imeUnixNano": ")(\d+)"`)

// trPost posts a fixture of examples/traces with its times moved so its first span starts at at.
func trPost(t *testing.T, e *evaltest.Env, file string, at time.Time) {
	t.Helper()
	b, err := os.ReadFile("../../examples/traces/" + file)
	if err != nil {
		t.Fatal(err)
	}
	first := int64(-1)
	for _, m := range trFixtureTime.FindAllSubmatch(b, -1) {
		if n, _ := strconv.ParseInt(string(m[2]), 10, 64); first < 0 || n < first {
			first = n
		}
	}
	b = trFixtureTime.ReplaceAllFunc(b, func(m []byte) []byte {
		sub := trFixtureTime.FindSubmatch(m)
		n, _ := strconv.ParseInt(string(sub[2]), 10, 64)
		return fmt.Appendf(nil, `%s%d"`, sub[1], n-first+at.UnixNano())
	})
	trPostJSON(t, e, b)
}

func trPostJSON(t *testing.T, e *evaltest.Env, body []byte) {
	t.Helper()
	if resp, out := e.Srv.Do(t, "POST", "/otlp/v1/traces", string(body)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post spans: %d %s", resp.StatusCode, out)
	}
}

// trKV is one OTLP string attribute.
func trKV(key, value string) map[string]any {
	return map[string]any{"key": key, "value": map[string]any{"stringValue": value}}
}

// trTraces posts n one-span traces tagged tag, trace i starting at at(i) and ending 5 ms later with an input and an
// output, and answers their ids: trace i is the 32 hex digits of base + i.
func trTraces(t *testing.T, e *evaltest.Env, tag string, base, n int, at func(i int) time.Time) []string {
	t.Helper()
	ids := make([]string, n)
	for from := 0; from < n; from += 250 {
		var spans []any
		for i := from; i < min(n, from+250); i++ {
			ids[i] = fmt.Sprintf("%032x", base+i)
			start := at(i)
			attrs := []any{trKV("gen_ai.operation.name", "invoke_agent"), trKV("bobr.input", fmt.Sprintf("question %d", i)),
				trKV("bobr.output", fmt.Sprintf("answer %d", i)),
				map[string]any{"key": "bobr.tags", "value": map[string]any{"arrayValue": map[string]any{"values": []any{map[string]any{"stringValue": tag}}}}}}
			spans = append(spans, map[string]any{"traceId": ids[i], "spanId": fmt.Sprintf("%016x", base+i), "name": "invoke_agent shop-bot",
				"kind": 1, "startTimeUnixNano": strconv.FormatInt(start.UnixNano(), 10),
				"endTimeUnixNano": strconv.FormatInt(start.Add(5*time.Millisecond).UnixNano(), 10), "attributes": attrs})
		}
		body, err := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
			"resource":   map[string]any{"attributes": []any{trKV("service.name", "shop-agent")}},
			"scopeSpans": []any{map[string]any{"spans": spans}}}}})
		if err != nil {
			t.Fatal(err)
		}
		trPostJSON(t, e, body)
	}
	return ids
}

// trSettle waits for the ledger and the captures, then builds every trace summary marked dirty.
func trSettle(t *testing.T, e *evaltest.Env) {
	t.Helper()
	e.Srv.Settle(t)
	for {
		n, err := e.Srv.Store.RefreshTraces(context.Background(), 1000)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// trApply applies examples/traces/agent-evals.yaml.
func trApply(t *testing.T, e *evaltest.Env) {
	t.Helper()
	e.Srv.MustCLI(t, "apply", "../../examples/traces/agent-evals.yaml", "--reason", "trace evals")
}

// trRound runs one round of the loop trace_online at now.
func trRound(t *testing.T, e *evaltest.Env, now time.Time) {
	t.Helper()
	e.Srv.Settle(t)
	svc, ok := e.Srv.Parts.Evals.(*eval.Service)
	if !ok {
		t.Fatalf("the server's eval runner is a %T, want *eval.Service", e.Srv.Parts.Evals)
	}
	if err := eval.TraceOnlineRound(context.Background(), svc, now); err != nil {
		t.Fatalf("trace online round: %v", err)
	}
}

// trRuns answers the runs of a suite of one kind, newest first.
func trRuns(t *testing.T, e *evaltest.Env, suite, kind string) []core.EvalRun {
	t.Helper()
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{Suite: suite, Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// trUpdatedAt answers a suite's last write.
func trUpdatedAt(t *testing.T, e *evaltest.Env, suite string) time.Time {
	t.Helper()
	obj, err := e.Srv.Store.GetObject(context.Background(), e.Srv.Project, core.KindSuite, suite)
	if err != nil {
		t.Fatal(err)
	}
	return obj.UpdatedAt
}

// trAge dates a suite's last write and every change of it ago, as if it was written then: the trace_online
// watermark reads the time of the change that set its online block.
func trAge(t *testing.T, e *evaltest.Env, suite string, ago time.Duration) {
	t.Helper()
	at := time.Now().Add(-ago).UTC().Truncate(time.Microsecond)
	for _, q := range []string{
		`UPDATE registry_objects SET updated_at = $3 WHERE project = $1 AND kind = 'suite' AND name = $2`,
		`UPDATE registry_changes SET created_at = $3 WHERE project = $1 AND kind = 'suite' AND name = $2`,
	} {
		if _, err := e.Srv.Store.Pool().Exec(context.Background(), q, e.Srv.Project, suite, at); err != nil {
			t.Fatal(err)
		}
	}
}

// trBackfill runs bobr eval backfill on a suite over the last hour with share 1 and answers the run ended.
func trBackfill(t *testing.T, e *evaltest.Env, suite string) *core.EvalRun {
	t.Helper()
	var started core.EvalRun
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "eval", "backfill", "--suite", suite, "--since", "1h", "--sample", "1", "--json")), &started); err != nil {
		t.Fatal(err)
	}
	if started.Kind != core.RunKindTraceBackfill {
		t.Fatalf("eval backfill of %s started a %s run, want trace_backfill", suite, started.Kind)
	}
	run := e.Wait(t, started.ID)
	if run.Status != core.RunDone {
		t.Fatalf("run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	return run
}

// trSkipped answers a run's context.skipped.
func trSkipped(t *testing.T, run *core.EvalRun) map[string]int {
	t.Helper()
	var c struct {
		Skipped map[string]int `json:"skipped"`
	}
	if err := json.Unmarshal(run.Context, &c); err != nil || c.Skipped == nil {
		t.Fatalf("run %s: context %s has no skipped object (%v)", run.ID, run.Context, err)
	}
	return c.Skipped
}

// trChoices answers a result's judge choices by criterion.
func trChoices(r core.EvalResult) map[string]string {
	out := map[string]string{}
	for _, sc := range r.Scores {
		if sc.Source == core.ScoreSourceJudge {
			out[sc.Criterion] = sc.Choice
		}
	}
	return out
}

// trRunScores answers the scores of a trace or session that the run wrote.
func trRunScores(t *testing.T, e *evaltest.Env, target core.ScoreTarget, runID string) []core.Score {
	t.Helper()
	all, err := e.Srv.Store.ListTargetScores(context.Background(), e.Keys(), e.Srv.Project, target)
	if err != nil {
		t.Fatal(err)
	}
	var out []core.Score
	for _, sc := range all {
		if sc.RunID == runID {
			out = append(out, sc)
		}
	}
	return out
}

// trCaseIDs answers the trace ids of a run's results, sorted.
func trCaseIDs(results []core.EvalResult) []string {
	var ids []string
	for _, r := range results {
		ids = append(ids, strings.TrimPrefix(r.CaseID, "t-"))
	}
	slices.Sort(ids)
	return ids
}

// trSuite is a trace suite on the traces tagged tag, scored by trace_loops, online every minute with the settle.
func trSuite(tag, settle string, share float64) core.SuiteSpec {
	return core.SuiteSpec{Subject: core.SubjectTrace, Where: "tag:" + tag, Scorers: []core.ScorerSpec{{Name: "loops", Type: core.ScorerTraceLoops}},
		Online: &core.OnlineSpec{Share: share, Every: "1m", Settle: settle}}
}

// Acceptance step 33: the code checks of agent-checks over the trace dataset agent-gold.
func TestTraceChecksRunEndToEnd(t *testing.T) {
	e := trEnv(t)
	at := time.Now().Add(-10 * time.Minute)
	trPost(t, e, "agent-run.json", at)
	trPost(t, e, "agent-loop.json", at.Add(time.Minute))
	trSettle(t, e)
	e.Srv.MustCLI(t, "dataset", "create", "agent-gold", "--subject", "trace")
	e.Srv.MustCLI(t, "dataset", "add", "agent-gold", "--from-traces", "--where", "tag:vip,loop", "--since", "1h")
	trApply(t, e)

	run := e.Run(t, core.StartRun{Suite: "agent-checks", Candidates: []string{core.CandidateRecorded}})
	if run.Status != core.RunDone {
		t.Fatalf("run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	results := byCase(e.Results(t, run.ID))
	want := map[string]map[string]float64{
		trT: {"trace_tools": 1, "order": 1, "trace_loops": 1, "trace_limits": 0},
		trL: {"trace_tools": 0, "order": 0, "trace_loops": 0, "trace_limits": 1},
	}
	if len(results) != 2 {
		t.Fatalf("%d results, want 2: %v", len(results), slices.Collect(maps.Keys(results)))
	}
	for id, scores := range want {
		r, ok := results["t-"+id]
		if !ok || r.TraceID != id || r.SessionID != "" {
			t.Fatalf("the result of %s: %+v, want one with its trace_id", id, r)
		}
		got := map[string]float64{}
		for _, sc := range r.Scores {
			if sc.Value != nil && sc.TraceID == id {
				got[sc.Name] = *sc.Value
			}
		}
		if !maps.Equal(got, scores) {
			t.Errorf("%s scores %v, want %v", id, got, scores)
		}
	}
	// score list --trace $T: the four code scores, on $T.
	scores := trRunScores(t, e, core.ScoreTarget{TraceID: trT}, run.ID)
	if len(scores) != 4 {
		t.Fatalf("%d scores of the run on $T, want 4: %+v", len(scores), scores)
	}
	for _, sc := range scores {
		if sc.Source != core.ScoreSourceCode || sc.TraceID != trT {
			t.Errorf("score %s: source %s, trace %s; want code on $T", sc.Name, sc.Source, sc.TraceID)
		}
	}
}

// Acceptance step 34: a backfill of a trace suite runs as trace_backfill and the judge reads the numbered steps.
func TestTraceBackfillJudge(t *testing.T) {
	e := trEnv(t)
	at := time.Now().Add(-10 * time.Minute)
	trPost(t, e, "agent-run.json", at)
	trPost(t, e, "agent-loop.json", at.Add(time.Minute))
	trSettle(t, e)
	trApply(t, e)

	run := trBackfill(t, e, "agent-quality")
	results := byCase(e.Results(t, run.ID))
	if len(results) != 2 {
		t.Fatalf("%d results, want 2", len(results))
	}
	yes := map[string]string{"right_tools": "yes", "no_loops": "yes", "grounded": "yes"}
	if r := results["t-"+trT]; r.TraceID != trT || !maps.Equal(trChoices(r), yes) {
		t.Errorf("$T: trace %s, choices %v; want yes on all three", r.TraceID, trChoices(r))
	}
	if r := results["t-"+trL]; r.TraceID != trL || trChoices(r)["no_loops"] != "no" {
		t.Errorf("$L: trace %s, choices %v; want no_loops no", r.TraceID, trChoices(r))
	}
	if f := funnelOf(t, run); f != (core.Funnel{Sampled: 2}) {
		t.Errorf("funnel %+v, want sampled 2 and nothing skipped", f)
	}

	// $T's judge request holds the numbered steps inside the nonce fence.
	fence := regexp.MustCompile(`\[BEGIN STEPS ([0-9a-f]{8})\]\n((?s).*?)\n\[END STEPS ([0-9a-f]{8})\]`)
	texts, _ := judgeRequests(t, e)
	found := false
	for _, text := range texts {
		if !strings.Contains(text, "Where is order 1234?") {
			continue
		}
		m := fence.FindStringSubmatch(text)
		if m == nil || m[1] != m[3] {
			t.Fatalf("the judge request of $T has no steps fenced by one nonce:\n%s", text)
		}
		if !regexp.MustCompile(`(?m)^\d+\. tool execute_tool refund error`).MatchString(m[2]) ||
			!strings.Contains(m[2], "refund not allowed for order 1234") {
			t.Errorf("the steps of $T:\n%s", m[2])
		}
		found = true
	}
	if !found {
		t.Fatalf("no judge request for $T among %d", len(texts))
	}
	var noLoops bool
	for _, sc := range trRunScores(t, e, core.ScoreTarget{TraceID: trL}, run.ID) {
		noLoops = noLoops || (sc.Criterion == "no_loops" && sc.Source == core.ScoreSourceJudge && sc.Choice == "no" && sc.TraceID == trL)
	}
	if !noLoops {
		t.Errorf("the scores on $L hold no judge no_loops no")
	}
}

// Acceptance step 36: a session suite's backfill judges the session's turns.
func TestTraceBackfillSession(t *testing.T) {
	e := trEnv(t)
	at := time.Now().Add(-10 * time.Minute)
	trPost(t, e, "agent-run.json", at)
	// A second turn of sess-42 with no text.
	quiet := fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[{"traceId":"9af7651916cd43dd8448eb211c80319c","spanId":"f000000000000001","name":"invoke_agent support-bot","kind":1,
		"startTimeUnixNano":"%d","endTimeUnixNano":"%d","attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"invoke_agent"}},
		{"key":"bobr.session","value":{"stringValue":"sess-42"}}]}]}]}]}`, at.Add(6*time.Minute).UnixNano(), at.Add(6*time.Minute+time.Second).UnixNano())
	trPostJSON(t, e, []byte(quiet))
	trSettle(t, e)
	trApply(t, e)

	run := trBackfill(t, e, "session-quality")
	results := e.Results(t, run.ID)
	if len(results) != 1 || results[0].SessionID != "sess-42" || results[0].CaseID != "s-sess-42" || results[0].TraceID != "" {
		t.Fatalf("results %+v, want one on session sess-42", results)
	}
	texts, _ := judgeRequests(t, e)
	if len(texts) != 1 {
		t.Fatalf("%d judge requests, want 1", len(texts))
	}
	for _, want := range []string{"Turn 1 - user: Where is order 1234? / agent: Order 1234 ships today.", "Turn 2 - user: (no text)"} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("the judge request holds no %q:\n%s", want, texts[0])
		}
	}
	scores := trRunScores(t, e, core.ScoreTarget{SessionID: "sess-42"}, run.ID)
	if len(scores) != 1 || scores[0].Criterion != "resolved" || scores[0].Source != core.ScoreSourceJudge || scores[0].Choice != "yes" {
		t.Errorf("the scores on sess-42: %+v, want resolved yes from the judge", scores)
	}
}

// Acceptance step 35: the loop scores a settled vip trace once, and refuses a sensitive one.
func TestTraceOnlineRound(t *testing.T) {
	e := trEnv(t)
	at := time.Now().Add(-10 * time.Minute)
	trPost(t, e, "agent-run.json", at)
	trPost(t, e, "agent-loop.json", at.Add(time.Minute))
	trSettle(t, e)
	trApply(t, e)
	// The suite was written five minutes ago, and $R and $V started a minute after it: every window is past.
	trAge(t, e, "agent-online", 5*time.Minute)
	written := trUpdatedAt(t, e, "agent-online")
	trPost(t, e, "agent-run-3.json", written.Add(time.Minute))
	trPost(t, e, "agent-secret-vip.json", written.Add(time.Minute))
	trSettle(t, e)

	// every 1m and settle 10s: due 70 seconds after the suite's write.
	trRound(t, e, written.Add(69*time.Second))
	if runs := trRuns(t, e, "agent-online", core.RunKindTraceOnline); len(runs) != 0 {
		t.Fatalf("a round 69s after the suite's write started %d runs, want none", len(runs))
	}
	trRound(t, e, written.Add(2*time.Minute))
	runs := trRuns(t, e, "agent-online", core.RunKindTraceOnline)
	if len(runs) != 1 {
		t.Fatalf("the round started %d trace_online runs, want 1", len(runs))
	}
	if r := runs[0]; r.CreatedBy != "evals" || r.CreatedByKind != "key" || r.CallFilter == nil || !r.CallFilter.Since.Equal(written) ||
		!r.CallFilter.Until.Equal(written.Add(2*time.Minute-10*time.Second)) {
		t.Errorf("the run: by %s %q, window %+v; want the key evals over (the write, the round - 10s]", r.CreatedByKind, r.CreatedBy, r.CallFilter)
	}
	run := e.Wait(t, runs[0].ID)
	if run.Status != core.RunDone {
		t.Fatalf("run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 1 || results[0].TraceID != trR {
		t.Fatalf("results %+v, want one on $R", results)
	}
	judged := 0
	for _, sc := range results[0].Scores {
		if sc.Source == core.ScoreSourceJudge && sc.TraceID == trR && sc.State == core.StateScored {
			judged++
		}
	}
	if judged != 3 {
		t.Errorf("$R has %d judge scores on it, want 3: %+v", judged, results[0].Scores)
	}
	if f := funnelOf(t, run); f != (core.Funnel{Sampled: 1, SkippedNoCapture: 1}) {
		t.Errorf("funnel %+v, want sampled 1 and skipped_no_capture 1", f)
	}
	if s := trSkipped(t, run); !maps.Equal(s, map[string]int{core.SkipTraceSensitive: 1}) {
		t.Errorf("context.skipped %v, want trace_sensitive 1", s)
	}

	// A later round adds no second result for $R. Its window (the run's until, +4m - 10s] holds no settled vip
	// trace, so it starts no run at all.
	trRound(t, e, written.Add(4*time.Minute))
	if runs := trRuns(t, e, "agent-online", core.RunKindTraceOnline); len(runs) != 1 {
		t.Errorf("the round at +4m, whose window holds no settled vip trace, left %d trace_online runs, want 1", len(runs))
	}
	scored := 0
	for _, r := range trRuns(t, e, "agent-online", core.RunKindTraceOnline) {
		e.Wait(t, r.ID)
		for _, res := range e.Results(t, r.ID) {
			if res.TraceID == trT || res.TraceID == trL || res.TraceID == trV {
				t.Errorf("run %s scored %s", r.ID, res.TraceID)
			}
			if res.TraceID == trR {
				scored++
			}
		}
	}
	if scored != 1 {
		t.Errorf("$R has %d results across the trace_online runs, want 1", scored)
	}

	// The once rule: a backfill of the suite over the last hour skips $R, scored by its trace_online run, and
	// scores $T, the other vip trace.
	back := trBackfill(t, e, "agent-online")
	if got := trCaseIDs(e.Results(t, back.ID)); !slices.Equal(got, []string{trT}) {
		t.Errorf("the backfill scored %v, want $T only", got)
	}
	if s := trSkipped(t, back); !maps.Equal(s, map[string]int{"already_scored": 1, core.SkipTraceSensitive: 1}) {
		t.Errorf("the backfill's context.skipped %v, want already_scored 1 and trace_sensitive 1", s)
	}
}

// The settle, the 24-hour gap and the running rule of the loop.
func TestTraceOnlineSettleAndGap(t *testing.T) {
	ctx := context.Background()
	e := trEnv(t)
	e.Put(t, core.KindSuite, "settle", trSuite("settle", "2m", 1))
	t0 := trUpdatedAt(t, e, "settle")
	ids := trTraces(t, e, "settle", 0x100, 1, func(int) time.Time { return time.Now() })
	trSettle(t, e)
	tr, err := e.Srv.Store.GetTrace(ctx, e.Srv.Project, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	end := tr.EndedAt
	if !end.After(t0) {
		t.Fatalf("the trace ended at %s, not after the suite's write %s", end, t0)
	}

	trRound(t, e, end.Add(time.Minute)) // end + 1m - 2m is before t0 + 1m
	if runs := trRuns(t, e, "settle", ""); len(runs) != 0 {
		t.Fatalf("a round a minute after the trace ended started %d runs, want none", len(runs))
	}
	trRound(t, e, end.Add(3*time.Minute+time.Second))
	runs := trRuns(t, e, "settle", core.RunKindTraceOnline)
	if len(runs) != 1 || runs[0].CallFilter == nil || !runs[0].CallFilter.Until.Equal(end.Add(time.Minute+time.Second)) ||
		!runs[0].CallFilter.Since.Equal(t0) {
		t.Fatalf("runs %+v, want one over (the write, the trace's end + 1m1s]", runs)
	}
	first := e.Wait(t, runs[0].ID)
	if got := trCaseIDs(e.Results(t, first.ID)); !slices.Equal(got, ids) {
		t.Errorf("the run scored %v, want %v", got, ids)
	}

	// A watermark 3 days old starts the window at now - 24h.
	e.Put(t, core.KindSuite, "gap", trSuite("gap", "", 1))
	trAge(t, e, "gap", 72*time.Hour)
	gap := trTraces(t, e, "gap", 0x200, 1, func(int) time.Time { return time.Now().Add(-time.Hour) })
	trSettle(t, e)
	now := time.Now().Truncate(time.Microsecond)
	trRound(t, e, now)
	runs = trRuns(t, e, "gap", core.RunKindTraceOnline)
	if len(runs) != 1 || runs[0].CallFilter == nil || !runs[0].CallFilter.Since.Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("gap runs %+v, want one since now - 24h", runs)
	}
	if got := trCaseIDs(e.Results(t, e.Wait(t, runs[0].ID).ID)); !slices.Equal(got, gap) {
		t.Errorf("the gap run scored %v, want %v", got, gap)
	}

	// A suite whose newest trace_online run is paused, or running, gets no new run, though a trace settled after
	// that run's window (its until is end + 1m1s). Once the run is done, the same round starts one.
	setStatus := func(status string) {
		t.Helper()
		// Another owner with a fresh lease: no process here takes a running run over within a minute.
		if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_runs SET status = $2, owner = 'another-process', heartbeat_at = now()
			WHERE id = $1`, first.ID, status); err != nil {
			t.Fatal(err)
		}
	}
	trTraces(t, e, "settle", 0x101, 1, func(int) time.Time { return end.Add(2 * time.Minute) })
	trSettle(t, e)
	later := end.Add(10 * time.Minute)
	for _, status := range []string{core.RunPaused, core.RunRunning} {
		setStatus(status)
		trRound(t, e, later)
		if runs := trRuns(t, e, "settle", ""); len(runs) != 1 {
			t.Fatalf("the suite whose newest run is %s has %d runs after a round, want 1", status, len(runs))
		}
	}
	setStatus(core.RunDone)
	trRound(t, e, later)
	runs = trRuns(t, e, "settle", core.RunKindTraceOnline)
	if len(runs) != 2 {
		t.Fatalf("the suite whose newest run is done has %d runs after the round, want 2", len(runs))
	}
	e.Wait(t, runs[0].ID)
}

// An edit of a trace suite that keeps what its windows read (here its item_pass) leaves the trace_online watermark
// where it is: a trace that ended after the last window and before the edit is in the next window. An edit of its
// where moves the watermark to the edit, as setting the online block does.
func TestTraceOnlineWatermarkKeptAcrossEdits(t *testing.T) {
	e := trEnv(t)
	spec := trSuite("edit", "10s", 1)
	e.Put(t, core.KindSuite, "edit", spec)
	trAge(t, e, "edit", 30*time.Minute)
	first := trTraces(t, e, "edit", 0x300, 1, func(int) time.Time { return time.Now().Add(-20 * time.Minute) })
	trSettle(t, e)
	trRound(t, e, time.Now().Add(-15*time.Minute))
	runs := trRuns(t, e, "edit", core.RunKindTraceOnline)
	if len(runs) != 1 || runs[0].CallFilter == nil {
		t.Fatalf("%d trace_online runs, want 1 with a window", len(runs))
	}
	last := e.Wait(t, runs[0].ID)
	if got := trCaseIDs(e.Results(t, last.ID)); !slices.Equal(got, first) {
		t.Fatalf("the first run scored %v, want %v", got, first)
	}

	between := trTraces(t, e, "edit", 0x301, 1, func(int) time.Time { return time.Now().Add(-10 * time.Minute) })
	trSettle(t, e)
	spec.ItemPass = 0.6
	e.Put(t, core.KindSuite, "edit", spec)
	trRound(t, e, trUpdatedAt(t, e, "edit").Add(time.Minute))
	runs = trRuns(t, e, "edit", core.RunKindTraceOnline)
	if len(runs) != 2 || runs[0].CallFilter == nil || !runs[0].CallFilter.Since.Equal(last.CallFilter.Until) {
		t.Fatalf("after an edit of item_pass: trace_online runs %+v, want a second one since the first's until %s", runs, last.CallFilter.Until)
	}
	if got := trCaseIDs(e.Results(t, e.Wait(t, runs[0].ID).ID)); !slices.Equal(got, between) {
		t.Errorf("the second run scored %v, want the trace that ended before the edit %v", got, between)
	}

	e.Put(t, core.KindSuite, "moved", trSuite("old", "10s", 1))
	trAge(t, e, "moved", 30*time.Minute)
	e.Put(t, core.KindSuite, "moved", trSuite("new", "10s", 1))
	moved := trUpdatedAt(t, e, "moved")
	trTraces(t, e, "new", 0x310, 1, func(int) time.Time { return moved.Add(-10 * time.Minute) })
	after := trTraces(t, e, "new", 0x311, 1, func(int) time.Time { return moved.Add(time.Second) })
	trSettle(t, e)
	trRound(t, e, moved.Add(2*time.Minute))
	runs = trRuns(t, e, "moved", core.RunKindTraceOnline)
	if len(runs) != 1 || runs[0].CallFilter == nil || !runs[0].CallFilter.Since.Equal(moved) {
		t.Fatalf("after an edit of where: trace_online runs %+v, want one since the edit %s", runs, moved)
	}
	if got := trCaseIDs(e.Results(t, e.Wait(t, runs[0].ID).ID)); !slices.Equal(got, after) {
		t.Errorf("the run after the where edit scored %v, want only the trace after it %v", got, after)
	}
}

// 200 items a trace_online run, 500 a trace_backfill run, 1,000 traces read.
func TestTraceOnlineCap(t *testing.T) {
	e := trEnv(t)
	e.Put(t, core.KindSuite, "capped", trSuite("cap", "10s", 1))
	start := time.Now()
	ids := trTraces(t, e, "cap", 0x1000, 205, func(i int) time.Time { return start.Add(time.Duration(i) * time.Millisecond) })
	trSettle(t, e)
	trRound(t, e, time.Now().Add(2*time.Minute))
	runs := trRuns(t, e, "capped", core.RunKindTraceOnline)
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	run := e.Wait(t, runs[0].ID)
	if got := trCaseIDs(e.Results(t, run.ID)); !slices.Equal(got, ids[:200]) {
		t.Errorf("the online run scored %d traces, want the first 200 by end", len(got))
	}
	if s := trSkipped(t, run); !maps.Equal(s, map[string]int{"over_cap": 5}) {
		t.Errorf("context.skipped %v, want over_cap 5", s)
	}

	e.Put(t, core.KindSuite, "many", trSuite("many", "", 1))
	base := time.Now().Add(-30 * time.Minute)
	many := trTraces(t, e, "many", 0x10000, 1001, func(i int) time.Time { return base.Add(time.Duration(i) * 10 * time.Millisecond) })
	trSettle(t, e)
	run = e.Run(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "many", Candidates: []string{core.CandidateRecorded},
		Calls: &core.RunCalls{Since: base.Add(-time.Minute)}})
	if run.Kind != core.RunKindTraceBackfill || run.Status != core.RunDone {
		t.Fatalf("run %s: kind %s, %s (%s); want a done trace_backfill", run.ID, run.Kind, run.Status, run.StopReason)
	}
	if got := trCaseIDs(e.Results(t, run.ID)); !slices.Equal(got, many[:500]) {
		t.Errorf("the backfill scored %d traces, want the first 500 by end", len(got))
	}
	// The latest trace is past the 1,000 read: it gets no item and no count.
	if s := trSkipped(t, run); !maps.Equal(s, map[string]int{"over_cap": 500}) {
		t.Errorf("context.skipped %v, want over_cap 500", s)
	}
	if f := funnelOf(t, run); f != (core.Funnel{Sampled: 500}) {
		t.Errorf("funnel %+v, want sampled 500", f)
	}
}

// The online sample: the first 53 bits of sha256("bobr:trace-online:v1" + suite + id) below share.
func TestTraceOnlineSample(t *testing.T) {
	const id = "0af7651916cd43dd8448eb211c80319c"
	// 0.34410063505650546 is the formula worked out apart from the code.
	if a := eval.OnlineShare("sampled", id); a != 0.34410063505650546 || a == eval.OnlineShare("other", id) {
		t.Fatalf("OnlineShare: %v, %v for another suite; want 0.34410063505650546 and another value", a, eval.OnlineShare("other", id))
	}

	e := trEnv(t)
	e.Put(t, core.KindSuite, "sampled", trSuite("sample", "10s", 0.5))
	ids := trTraces(t, e, "sample", 0x300, 40, func(int) time.Time { return time.Now() })
	trSettle(t, e)
	var want []string
	for _, id := range ids {
		if eval.OnlineShare("sampled", id) < 0.5 {
			want = append(want, id)
		}
	}
	if len(want) == 0 || len(want) == len(ids) {
		t.Fatalf("share 0.5 keeps %d of %d traces: the test needs some of each", len(want), len(ids))
	}
	trRound(t, e, time.Now().Add(2*time.Minute))
	runs := trRuns(t, e, "sampled", core.RunKindTraceOnline)
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	run := e.Wait(t, runs[0].ID)
	if got := trCaseIDs(e.Results(t, run.ID)); !slices.Equal(got, want) {
		t.Errorf("the run scored %v, want %v", got, want)
	}
	if f := funnelOf(t, run); f != (core.Funnel{Sampled: len(want), SkippedSampling: len(ids) - len(want)}) {
		t.Errorf("funnel %+v, want sampled %d and skipped_sampling %d", f, len(want), len(ids)-len(want))
	}
}

// Every 400 of the trace start check, through the run route.
func TestTraceStartCheck(t *testing.T) {
	e := trEnv(t)
	trApply(t, e)
	e.Srv.MustCLI(t, "dataset", "create", "agent-gold", "--subject", "trace")
	e.Dataset(t, "support-gold", "support.reply")
	e.Suite(t, "support-quality", "support-gold", nonEmpty)
	loops := []core.ScorerSpec{{Name: "loops", Type: core.ScorerTraceLoops}}
	e.Put(t, core.KindSuite, "on-calls", core.SuiteSpec{Subject: core.SubjectTrace, Dataset: "support-gold", Scorers: loops})
	e.Put(t, core.KindSuite, "bad-where", core.SuiteSpec{Subject: core.SubjectTrace, Where: "colour:red", Scorers: loops})
	e.Put(t, core.KindRubric, "helpful", judgeRubric)
	e.Put(t, core.KindJudge, "helpful", helpfulJudge())
	e.Put(t, core.KindSuite, "helpful-on-traces", core.SuiteSpec{Subject: core.SubjectTrace,
		Scorers: []core.ScorerSpec{{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}}})

	calls := `,"candidates":["recorded"],"calls":{"since":"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"}}`
	for _, c := range []struct{ name, body, want string }{
		{"candidate stable", `{"suite":"agent-checks","candidates":["stable"]}`,
			"suite agent-checks is a trace suite: its runs take the candidate recorded, not stable"},
		{"a call dataset", `{"suite":"on-calls","candidates":["recorded"]}`, "suite on-calls is a trace suite but dataset support-gold holds call cases"},
		{"a where that does not parse", `{"kind":"backfill","suite":"bad-where"` + calls, "suite bad-where: where does not parse"},
		{"trace_backfill on a call suite", `{"kind":"trace_backfill","suite":"support-quality"` + calls,
			"suite support-quality is a call suite: trace_backfill runs need a trace or session suite"},
		{"a call judge", `{"kind":"backfill","suite":"helpful-on-traces"` + calls,
			"judge helpful answers rubric helpful of subject call: suite helpful-on-traces is a trace suite"},
		{"online", `{"kind":"online","suite":"agent-online"` + calls, "suite agent-online is a trace suite: the server starts its online runs as trace_online"},
		{"trace_online from the admin key", `{"kind":"trace_online","suite":"agent-online"` + calls, "only the server starts trace_online runs"},
	} {
		resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", c.body)
		var body struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(out, &body)
		if resp.StatusCode != http.StatusBadRequest || body.Error.Code != "invalid" || !strings.Contains(body.Error.Message, c.want) {
			t.Errorf("%s: %d %s, want 400 invalid %q", c.name, resp.StatusCode, out, c.want)
		}
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Errorf("the refused starts left %d runs", len(runs))
	}
}

// A trace judge calibrates: a calibration run's suite has no subject, so the trace start check leaves its judges
// alone. Its labelled example holds no transcript, so every criterion is a grader_error and no judge call is made.
func TestTraceJudgeCalibration(t *testing.T) {
	ctx := context.Background()
	e := trEnv(t)
	trApply(t, e)
	st, project, dataset := e.Srv.Store, e.Srv.Project, core.LabelsDataset("agent-quality")
	audit := core.Audit{Reason: "label agent-quality", Actor: "ana@example.com", ActorKind: "user"}
	if _, _, err := st.CreateDataset(ctx, project, core.Dataset{Name: dataset, Kind: core.DatasetLabels, Rubric: "agent-quality"},
		audit, false); err != nil {
		t.Fatal(err)
	}
	c := evaltest.Case("x-01", "Where is order 1234?")
	c.Recorded = &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "Order 1234 ships today."}}}
	c.Expected, _ = json.Marshal([]core.CaseLabel{{Labeler: "ana@example.com", At: time.Now().UTC(),
		Choices: map[string]string{"right_tools": "yes", "no_loops": "yes", "grounded": "yes"}}}) // labels always marshal
	if _, _, err := st.PutCases(ctx, e.Keys(), project, dataset, []core.Case{c}, audit, false); err != nil {
		t.Fatal(err)
	}

	p := core.Principal{Project: project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	started, err := e.Srv.Parts.Evals.Start(ctx, p, core.StartRun{Kind: core.RunKindCalibration, Judge: "agent-judge"})
	if err != nil {
		t.Fatalf("calibrate agent-judge: %v", err)
	}
	run := e.Wait(t, started.ID)
	results := e.Results(t, run.ID)
	if len(results) != 1 {
		t.Fatalf("run %s (%s): %d results, want 1", run.ID, run.Status, len(results))
	}
	var criteria []string
	for _, sc := range results[0].Scores {
		if sc.Criterion == "" {
			continue
		}
		criteria = append(criteria, sc.Criterion)
		if sc.State != core.StateGraderError || sc.Reason != "the item has no transcript" {
			t.Errorf("criterion %s: %s %q, want grader_error \"the item has no transcript\"", sc.Criterion, sc.State, sc.Reason)
		}
	}
	if slices.Sort(criteria); !slices.Equal(criteria, []string{"grounded", "no_loops", "right_tools"}) {
		t.Errorf("criteria %v, want the three of agent-quality", criteria)
	}
	if texts, _ := judgeRequests(t, e); len(texts) != 0 {
		t.Errorf("%d judge requests, want none", len(texts))
	}
}

// trBox is a SecretBox that seals nothing: the verdict fingerprint uses only the master key.
type trBox struct{}

func (trBox) Seal(p, _ []byte) ([]byte, error) { return p, nil }
func (trBox) Open(s, _ []byte) ([]byte, error) { return s, nil }

// The verdict fingerprint of a trace item covers its transcript: the same case and output with transcripts that
// differ in one step give two fingerprints, so neither reuses the other's verdict.
func TestTraceVerdictMAC(t *testing.T) {
	k := core.NewEvalKeys(trBox{}, bytes.Repeat([]byte{0x42}, 32))
	out := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "Order 1234 ships today."}}}
	transcript := func(status string) *core.TraceTranscript {
		return &core.TraceTranscript{TraceID: trT, Input: "Where is order 1234?", Output: "Order 1234 ships today.",
			Steps: []core.TranscriptStep{{SpanID: "00f067aa0ba90205", Depth: 1, Type: core.SpanTypeTool, Name: "execute_tool refund", Status: status}}}
	}
	c := evaltest.Case("t-"+trT, "Where is order 1234?")
	plain := eval.JudgeMAC(k, "demo", 1, c, out)
	c.Trace = transcript("error")
	failed := eval.JudgeMAC(k, "demo", 1, c, out)
	if again := eval.JudgeMAC(k, "demo", 1, c, out); again != failed {
		t.Fatalf("the same transcript gave %q and %q", failed, again)
	}
	c.Trace = transcript("ok")
	ok := eval.JudgeMAC(k, "demo", 1, c, out)
	if failed == plain || ok == plain || failed == ok {
		t.Errorf("fingerprints: no transcript %s, a failed step %s, the step ok %s; want three different", plain, failed, ok)
	}
}
