// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// goodRegex scores 1 for an output that starts with GOOD.
var goodRegex = core.ScorerSpec{Name: "non-empty", Type: core.ScorerRegex, Pattern: "^GOOD"}

// smokeRules: small-1 answers GOOD reply, and BAD reply when the request holds [q02]. Rules given
// first win.
func smokeRules(first ...fakevendor.Rule) []fakevendor.Rule {
	return append(first,
		fakevendor.Rule{Model: "small-1", Contains: "[q02]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
}

// smokeEnv is evaltest's env with the smoke rules, dataset gold of n cases and suite smoke.
func smokeEnv(t *testing.T, n int, first ...fakevendor.Rule) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Rules(smokeRules(first...)...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(n)...)
	e.Suite(t, "smoke", "gold", goodRegex)
	return e
}

// slow delays the answers to the requests that hold marker.
func slow(marker string, d time.Duration) fakevendor.Rule {
	return fakevendor.Rule{Model: "small-1", Contains: marker, Reply: fakevendor.Reply{Text: "GOOD reply", Delay: d}}
}

func outputOf(r core.EvalResult) string {
	if r.Output == nil || len(r.Output.Content) == 0 {
		return ""
	}
	return r.Output.Content[0].Text
}

func countBy[T any](items []T, key func(T) string) map[string]int {
	out := map[string]int{}
	for _, it := range items {
		out[key(it)]++
	}
	return out
}

func TestSmokeRun(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 4)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 4 {
		t.Fatalf("%d results, want 4", len(results))
	}
	if run.Summary == nil || len(run.Summary.Candidates) != 1 {
		t.Fatalf("summary %+v, want one candidate", run.Summary)
	}
	cs := run.Summary.Candidates[0]
	if cs.Score == nil || *cs.Score != 0.75 || cs.Interval != "wilson" || cs.Low == nil || cs.High == nil {
		t.Fatalf("score %v interval %q, want 0.75 by wilson", cs.Score, cs.Interval)
	}
	if cs.CodeScore == nil || *cs.CodeScore != 0.75 || cs.CodeScored != 4 || cs.CodeLow == nil || *cs.CodeLow != *cs.Low {
		t.Fatalf("code score %v of %d, want the same as the score", cs.CodeScore, cs.CodeScored)
	}
	if cs.N != 4 || cs.Scored != 4 || cs.Passed != 3 || cs.Generated != 4 || cs.GenCostPerItemUSD <= 0 || cs.LatencyP95MS < cs.LatencyP50MS {
		t.Fatalf("summary %+v", cs)
	}
	if run.SpentUSD <= 0 || math.Abs(run.SpentUSD-cs.CostUSD) > 1e-8 || run.FinishedAt == nil {
		t.Fatalf("spent %v, candidate cost %v, finished %v", run.SpentUSD, cs.CostUSD, run.FinishedAt)
	}
	for _, r := range results {
		if r.OutputMAC == "" || r.Output == nil || r.GenCallID == "" || len(r.Scores) != 1 || r.Scores[0].Reason == "" {
			t.Errorf("result %s: mac %q, output %v, gen call %q, scores %+v", r.CaseID, r.OutputMAC, r.Output, r.GenCallID, r.Scores)
		}
		want := 1.0
		if r.CaseID == "c02" {
			want = 0
		}
		if r.Score == nil || *r.Score != want || r.State != core.StateScored || r.DecidedBy != "non-empty" {
			t.Errorf("result %s: score %v state %s decided by %q, want %v", r.CaseID, r.Score, r.State, r.DecidedBy, want)
		}
	}

	e.Srv.Settle(t)
	calls, _, err := e.Srv.Store.ListCalls(ctx, e.Srv.Project, core.CallFilter{Run: run.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 4 {
		t.Fatalf("%d ledger rows of the run, want 4", len(calls))
	}
	for _, c := range calls {
		if c.Run != run.ID || c.Source != core.SourceEval || c.Operation != "support.reply" {
			t.Errorf("ledger row run %q source %q operation %q", c.Run, c.Source, c.Operation)
		}
	}
	untagged := false
	prod, _, err := e.Srv.Store.ListCalls(ctx, e.Srv.Project, core.CallFilter{Source: core.SourceGateway, Tagged: &untagged, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(prod) != 0 {
		t.Fatalf("%d production rows, want none: eval calls are not production spend", len(prod))
	}
}

func TestCandidates(t *testing.T) {
	e := smokeEnv(t, 2, fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD two"}})
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-1"},
		"variants": []map[string]any{{"name": "default", "weight": 100}, {"name": "concise", "weight": 0, "settings": map[string]any{"max_tokens": 256}}}})
	cands := []string{"variant:concise", "stable", "model:small-2", `settings:{"max_tokens": 99}`}
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: cands})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	perCand := countBy(results, func(r core.EvalResult) string { return r.Candidate })
	for _, c := range cands {
		if perCand[c] != 2 {
			t.Errorf("candidate %s has %d results, want 2 (one per case)", c, perCand[c])
		}
	}
	for _, r := range results {
		if r.Status != core.ResultOK {
			t.Errorf("result %s %s: status %s %s", r.CaseID, r.Candidate, r.Status, r.ErrorKind)
		}
		if r.Candidate == "model:small-2" && outputOf(r) != "GOOD two" {
			t.Errorf("model:small-2 answered %q, want GOOD two", outputOf(r))
		}
	}
	// The vendor saw max_tokens 256 for concise, 99 for the settings candidate, and small-2 for the model candidate.
	seen := map[string]int{}
	for _, req := range e.Fake.Requests() {
		var body struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
		}
		if err := json.Unmarshal(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		seen[body.Model+"/"+strconv.Itoa(body.MaxTokens)]++
	}
	for _, want := range []string{"small-1/256", "small-1/99", "small-2/0", "small-1/0"} {
		if seen[want] != 2 {
			t.Errorf("the vendor saw %d requests of %s, want 2: %v", seen[want], want, seen)
		}
	}

	bad := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:nope"}})
	for _, r := range e.Results(t, bad.ID) {
		if r.Status != core.ResultError || r.ErrorKind != "not_found" || r.State != "" || r.Score != nil {
			t.Errorf("unknown variant: result %s status %s kind %q state %q", r.CaseID, r.Status, r.ErrorKind, r.State)
		}
	}
	if bad.Status != core.RunDone || bad.Summary.Candidates[0].Errors != 2 {
		t.Fatalf("unknown variant: status %s, summary %+v", bad.Status, bad.Summary)
	}
}

func TestSampleIsStable(t *testing.T) {
	e := smokeEnv(t, 8)
	pick := func(seed int64) []string {
		run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Sample: 2, Seed: seed})
		var ids []string
		for _, r := range e.Results(t, run.ID) {
			ids = append(ids, r.CaseID)
		}
		return ids
	}
	first, again, other := pick(7), pick(7), pick(8)
	if len(first) != 2 || !slices.Equal(first, again) || len(other) != 2 {
		t.Fatalf("seed 7 picked %v then %v, seed 8 %v; want the same 2 twice and 2", first, again, other)
	}
	// The 2 cases with the smallest sha256 of ("7", 0x00, id), in id order.
	ids := []string{"c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08"}
	slices.SortFunc(ids, func(a, b string) int {
		ka, kb := sha256.Sum256([]byte("7\x00"+a)), sha256.Sum256([]byte("7\x00"+b))
		return bytes.Compare(ka[:], kb[:])
	})
	want := slices.Sorted(slices.Values(ids[:2]))
	if !slices.Equal(first, want) {
		t.Fatalf("seed 7 picked %v, want %v", first, want)
	}
}

func TestRepeats(t *testing.T) {
	e := smokeEnv(t, 2)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Repeats: 3})
	results := e.Results(t, run.ID)
	if run.Status != core.RunDone || len(results) != 6 {
		t.Fatalf("status %s, %d results; want done and 6", run.Status, len(results))
	}
	ids := map[string]bool{}
	repeats := map[string][]int{}
	for _, r := range results {
		ids[r.ID] = true
		repeats[r.CaseID] = append(repeats[r.CaseID], r.Repeat)
		if r.ID != core.ResultID(run.ID, r.CaseID, r.Candidate, r.Repeat) {
			t.Errorf("result %s is not ResultID of its run, case, candidate and repeat", r.ID)
		}
	}
	if len(ids) != 6 {
		t.Fatalf("%d distinct ids, want 6", len(ids))
	}
	for c, reps := range repeats {
		if !slices.Equal(reps, []int{0, 1, 2}) {
			t.Errorf("case %s has repeats %v, want 0, 1, 2", c, reps)
		}
	}
}

func TestStartRefuses(t *testing.T) {
	e := smokeEnv(t, 2)
	e.Put(t, core.KindSuite, "no-dataset", core.SuiteSpec{Operation: "support.reply", Dataset: "missing", Scorers: []core.ScorerSpec{goodRegex}})
	// evals: the reference rule refuses a suite on a missing judge on every write path, so this one goes straight
	// into the table, as a registry an older binary left.
	if _, err := e.Srv.Store.Pool().Exec(context.Background(), `INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
		VALUES ($1, 'suite', 'no-judge', 1, $2, 'test')`, e.Srv.Project,
		`{"operation":"support.reply","dataset":"gold","scorers":[{"name":"helpful","type":"judge","judge":"nojudge"}]}`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in   core.StartRun
		want string
	}{
		{core.StartRun{Suite: "nope", Candidates: []string{"variant:default"}}, "suite nope does not exist"},
		{core.StartRun{Suite: "no-dataset", Candidates: []string{"variant:default"}}, "dataset missing does not exist"},
		{core.StartRun{Suite: "no-judge", Candidates: []string{"variant:default"}}, "judge nojudge does not exist"},
		{core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Repeats: 11}, "repeats must be 1 to 10"},
		{core.StartRun{Suite: "smoke", Candidates: []string{"runner:claude/haiku"}}, "candidate runner:claude/haiku runs on a subscription runner: run it with bobr eval run, which starts it on your machine"},
		{core.StartRun{Suite: "smoke"}, "at least one candidate is required"},
		{core.StartRun{Candidates: []string{"variant:default"}}, "suite is required"},
		{core.StartRun{Suite: "smoke", Candidates: []string{"stable", "stable"}}, "candidate stable appears twice"},
		{core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: "train"}, "split must be dev, holdout or all"},
	} {
		body, _ := json.Marshal(tc.in)
		resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(body))
		var ans struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(out, &ans)
		if resp.StatusCode != http.StatusBadRequest || ans.Error.Message != tc.want {
			t.Errorf("start %s: %d %s, want 400 %q", body, resp.StatusCode, out, tc.want)
		}
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil || len(runs) != 0 {
		t.Fatalf("%d runs written (%v), want none", len(runs), err)
	}
}

func TestSensitiveKeepsNoOutput(t *testing.T) {
	e := smokeEnv(t, 2)
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "sensitive": true,
		"settings": map[string]any{"model": "small-1"}})
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 2 {
		t.Fatalf("%d results, want 2", len(results))
	}
	for _, r := range results {
		if r.Output != nil || len(r.Scores) != 1 || r.Scores[0].Reason != "" || r.Scores[0].Value == nil || r.Score == nil {
			t.Errorf("result %s: output %v, scores %+v; want no output, a score with no reason", r.CaseID, r.Output, r.Scores)
		}
	}
}

// stopAfter is a stop rule that answers stop after the nth finished item it sees.
func stopAfter(n int32, stop eval.Stop) eval.StopRule {
	var seen atomic.Int32
	return func(*eval.Exec, *eval.Outcome) *eval.Stop {
		if seen.Add(1) == n {
			return &stop
		}
		return nil
	}
}

func TestPauseAndResume(t *testing.T) {
	ctx := context.Background()
	eval.SwapStopRules(t, stopAfter(2, eval.Stop{Status: core.RunPaused, Reason: core.StopPrecision}))
	// The 3rd and 4th cases answer late, so the pause comes after the 1st and 2nd.
	e := smokeEnv(t, 4, slow("[q03]", 5*time.Second), slow("[q04]", 5*time.Second))
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if run.Status != core.RunPaused || run.StopReason != core.StopPrecision || run.FinishedAt != nil {
		t.Fatalf("status %s (%s), want paused by precision", run.Status, run.StopReason)
	}
	if got := e.Results(t, run.ID); len(got) != 2 || got[0].CaseID != "c01" || got[1].CaseID != "c02" {
		t.Fatalf("%d results at the pause, want c01 and c02", len(got))
	}
	if run.Summary == nil || run.Summary.Candidates[0].N != 2 {
		t.Fatalf("the paused run's summary %+v, want the 2 items so far", run.Summary)
	}

	e.Rules(smokeRules()...) // the resumed items answer at once
	svc := e.Srv.Parts.Evals.(*eval.Service)
	if err := svc.Resume(ctx, e.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	run = e.Wait(t, run.ID)
	if run.Status != core.RunDone || len(e.Results(t, run.ID)) != 4 || run.Summary.Candidates[0].N != 4 {
		t.Fatalf("after the resume: status %s, summary %+v; want done with 4", run.Status, run.Summary)
	}
	// The 1st and 2nd items were not made again. (The 3rd and 4th were in flight at the pause, so their
	// first requests reached the vendor and were cancelled.)
	byCase := countBy(e.Fake.Requests(), func(r fakevendor.Request) string {
		if i := bytes.Index(r.Body, []byte("[q")); i >= 0 && i+5 <= len(r.Body) {
			return string(r.Body[i : i+5])
		}
		return ""
	})
	if byCase["[q01]"] != 1 || byCase["[q02]"] != 1 || byCase["[q03]"] < 1 || byCase["[q04]"] < 1 {
		t.Fatalf("requests by case %v, want [q01] and [q02] once each", byCase)
	}
}

func TestStopRuleStops(t *testing.T) {
	eval.SwapStopRules(t, stopAfter(2, eval.Stop{Status: core.RunStopped, Reason: core.StopBudget}))
	e := smokeEnv(t, 4, slow("[q03]", 5*time.Second), slow("[q04]", 5*time.Second))
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if run.Status != core.RunStopped || run.StopReason != core.StopBudget || run.FinishedAt == nil {
		t.Fatalf("status %s (%s), want stopped by budget", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	byStatus := countBy(results, func(r core.EvalResult) string { return r.Status })
	if len(results) != 4 || byStatus[core.ResultSkipped] != 2 || byStatus[core.ResultOK] != 2 {
		t.Fatalf("results by status %v, want 2 ok and 2 skipped", byStatus)
	}
	if cs := run.Summary.Candidates[0]; cs.Skipped != 2 || cs.N != 4 {
		t.Fatalf("summary %+v, want 2 skipped of 4", cs)
	}
}

func TestStopRequested(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 4, fakevendor.Rule{Reply: fakevendor.Reply{Text: "GOOD reply", Delay: 2 * time.Second}})
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	deadline := time.Now().Add(10 * time.Second)
	for len(e.Fake.Requests()) == 0 { // the items are in flight
		if time.Now().After(deadline) {
			t.Fatal("the run made no request")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+run.ID+"/stop", "")
	var stopped core.EvalRun
	if err := json.Unmarshal(out, &stopped); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", resp.StatusCode, out)
	}
	if stopped.Status != core.RunStopped || stopped.StopReason != core.StopRequested {
		t.Fatalf("stop answered status %s (%s), want stopped by request", stopped.Status, stopped.StopReason)
	}
	// The executor writes the skipped items and the summary as the run ends.
	for {
		got, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Summary != nil {
			if got.Status != core.RunStopped || got.StopReason != core.StopRequested || got.Summary.Candidates[0].Skipped != 4 {
				t.Fatalf("the stopped run: %s (%s), summary %+v", got.Status, got.StopReason, got.Summary)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stopped run has no summary")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, r := range e.Results(t, run.ID) {
		if r.Status != core.ResultSkipped || r.State != "" || r.Score != nil {
			t.Errorf("result %s: status %s state %q, want skipped", r.CaseID, r.Status, r.State)
		}
	}
}

// pairCall is one call of the recording pair scorer.
type pairCall struct {
	caseID     string
	a, b       string // the candidates
	outA, outB string
}

type recordingPairs struct {
	mu    sync.Mutex
	calls []pairCall
}

func (p *recordingPairs) ScorePair(_ context.Context, _ *eval.Exec, a, b *eval.Item, outA, outB *core.Response) (eval.PairScored, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, pairCall{a.Case.ID, a.Candidate.Raw, b.Candidate.Raw, outA.Content[0].Text, outB.Content[0].Text})
	one := 1.0
	return eval.PairScored{CostUSD: 0.001, Scores: []core.Score{{Name: "cmp", Source: core.ScoreSourceJudge, Judge: "j",
		State: core.StateScored, Choice: "a", Value: &one, Reason: "a is better"}}}, nil
}

func TestPairScorer(t *testing.T) {
	rec := &recordingPairs{}
	eval.SwapPairScorer(t, core.ScorerPairwise, func(*eval.Exec, core.ScorerSpec) (eval.PairScorer, error) { return rec, nil })
	e := smokeEnv(t, 3, fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD two"}})
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	e.Put(t, core.KindRubric, "r", core.RubricSpec{Criteria: []core.Criterion{{Name: "ok", Question: "Is it ok?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "j", core.JudgeSpec{Rubric: "r", Kind: core.JudgePairwise, Model: "small-1"})
	e.Suite(t, "pairs", "gold", goodRegex, core.ScorerSpec{Name: "cmp", Type: core.ScorerPairwise, Judge: "j"})
	run := e.Run(t, core.StartRun{Suite: "pairs", Candidates: []string{"model:small-2"}, Baseline: "variant:default"})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	if j, ok := run.Specs.Judges["j"]; !ok || j.Spec.Rubric != "r" || j.ModelVersions["small-1"] == 0 {
		t.Fatalf("the run copied judges %+v, want j with its rubric and model version", run.Specs.Judges)
	}
	rec.mu.Lock()
	calls := slices.Clone(rec.calls)
	rec.mu.Unlock()
	if len(calls) != 3 {
		t.Fatalf("the pair scorer ran %d times, want 3", len(calls))
	}
	slices.SortFunc(calls, func(a, b pairCall) int { return strings.Compare(a.caseID, b.caseID) })
	for i, c := range calls {
		want := pairCall{evaltest.Cases(3)[i].ID, "model:small-2", "variant:default", "GOOD two", "GOOD reply"}
		if want.caseID == "c02" {
			want.outB = "BAD reply"
		}
		if c != want {
			t.Errorf("pair call %+v, want %+v", c, want)
		}
	}
	for _, r := range e.Results(t, run.ID) {
		hasCmp := slices.ContainsFunc(r.Scores, func(s core.Score) bool { return s.Name == "cmp" && s.Reason == "a is better" })
		if hasCmp != (r.Candidate == "model:small-2") {
			t.Errorf("result %s %s: scores %+v; want cmp only on the candidate's results", r.CaseID, r.Candidate, r.Scores)
		}
	}
	// The pair costs count on the candidate's cost. The run's spend is its ledger rows' (the test spend
	// end hook), and the fake pair scorer's 3 costs of 0.001 made no call.
	base, cand := run.Summary.Candidates[0], run.Summary.Candidates[1]
	if base.Candidate != "variant:default" || cand.CostUSD < 0.003 || math.Abs(run.SpentUSD-(base.CostUSD+cand.CostUSD-0.003)) > 1e-8 {
		t.Fatalf("summary %+v spent %v, want the 3 pair costs on the candidate", run.Summary.Candidates, run.SpentUSD)
	}
}

func TestServerStopLeavesRunRunning(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 4, slow("[q03]", time.Second), slow("[q04]", time.Second))
	obj, err := e.Srv.Store.GetObject(ctx, e.Srv.Project, core.KindSuite, "smoke")
	if err != nil {
		t.Fatal(err)
	}
	var suite core.SuiteSpec
	if err := json.Unmarshal(obj.Spec, &suite); err != nil {
		t.Fatal(err)
	}
	cand, err := core.ParseCandidate("variant:default")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// Written straight to the store, so the server's own executor never takes it.
	run := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindRun, Suite: "smoke", SuiteVersion: obj.Version,
		Specs: core.RunSpecs{Suite: &suite}, Dataset: "gold", DatasetAsOf: &now, Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{cand}, Executor: core.ExecutorServer, Status: core.RunRunning, CapUSD: 5,
		CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	svc := e.Srv.Parts.Evals.(*eval.Service)
	stopping, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	eval.ExecuteForTest(stopping, svc, e.Srv.Project, run.ID)
	got, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	results := e.Results(t, run.ID)
	if got.Status != core.RunRunning || got.Summary != nil || len(results) != 2 || results[0].CaseID != "c01" || results[1].CaseID != "c02" {
		t.Fatalf("after the stop: status %s, %d results; want running with c01 and c02", got.Status, len(results))
	}
	if err := svc.Resume(ctx, e.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	if got = e.Wait(t, run.ID); got.Status != core.RunDone || len(e.Results(t, run.ID)) != 4 {
		t.Fatalf("after the resume: status %s (%s); want done with 4 results", got.Status, got.StopReason)
	}
}
