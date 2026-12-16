// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/registryfile"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// doneRun runs in to its end and fails the test unless it is done.
func doneRun(t *testing.T, e *evaltest.Env, in core.StartRun) *core.EvalRun {
	t.Helper()
	run := e.Run(t, in)
	if run.Status != core.RunDone || run.Summary == nil || len(run.Summary.Candidates) == 0 {
		t.Fatalf("run %s: status %s (%s), summary %+v; want done", run.ID, run.Status, run.StopReason, run.Summary)
	}
	return run
}

// ledgerRows counts the ledger rows tagged with the run, through GET /admin/v1/calls?run=.
func ledgerRows(t *testing.T, e *evaltest.Env, runID string) int {
	t.Helper()
	e.Srv.Settle(t)
	resp, out := e.Srv.Do(t, "GET", "/admin/v1/calls?limit=500&run="+runID, "")
	var ans struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("calls of run %s: %d %s", runID, resp.StatusCode, out)
	}
	return len(ans.Calls)
}

// resultsByCase answers a run's results by case id; each run here has one candidate and one repeat.
func resultsByCase(t *testing.T, e *evaltest.Env, runID string) map[string]core.EvalResult {
	t.Helper()
	out := map[string]core.EvalResult{}
	for _, r := range e.Results(t, runID) {
		out[r.CaseID] = r
	}
	return out
}

// defaultRun runs every case of smoke: the tests count all ten.
var defaultRun = core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll}

func TestReuseSecondRun(t *testing.T) {
	e := smokeEnv(t, 10)
	first := doneRun(t, e, defaultRun)
	second := doneRun(t, e, defaultRun)
	one, two := first.Summary.Candidates[0], second.Summary.Candidates[0]
	if two.N != 10 || two.Reused != 10 || two.Generated != 0 || second.SpentUSD != 0 || two.CostUSD != 0 {
		t.Fatalf("the second run: %+v spent %v; want 10 reused, none generated, nothing spent", two, second.SpentUSD)
	}
	if one.Score == nil || two.Score == nil || *one.Score != *two.Score || *two.Score != 0.9 {
		t.Fatalf("scores %v and %v, want the same 0.9", one.Score, two.Score)
	}
	if n := ledgerRows(t, e, second.ID); n != 0 {
		t.Fatalf("%d ledger rows of the second run, want none", n)
	}
	if n := ledgerRows(t, e, first.ID); n != 10 {
		t.Fatalf("%d ledger rows of the first run, want 10", n)
	}
	firsts := resultsByCase(t, e, first.ID)
	for c, r := range resultsByCase(t, e, second.ID) {
		f := firsts[c]
		if r.Status != core.ResultReused || r.ReusedFrom != f.ID || r.GenCallID != f.GenCallID || r.CostUSD != 0 || r.LatencyMS != 0 {
			t.Errorf("result %s: status %s from %s, gen call %s, cost %v, latency %d; want reused from %s with its gen call %s",
				c, r.Status, r.ReusedFrom, r.GenCallID, r.CostUSD, r.LatencyMS, f.ID, f.GenCallID)
		}
		if r.ConfigHash == "" || r.ConfigHash != f.ConfigHash || r.OutputMAC != f.OutputMAC || outputOf(r) != outputOf(f) || len(r.Scores) != 1 {
			t.Errorf("result %s: config %q output %q, want the first run's %q and %q, scored again", c, r.ConfigHash, outputOf(r), f.ConfigHash, outputOf(f))
		}
	}
	if n := len(e.Fake.Requests()); n != 10 {
		t.Fatalf("the vendor saw %d requests, want 10", n)
	}
}

func TestReuseChain(t *testing.T) {
	e := smokeEnv(t, 3)
	first := doneRun(t, e, defaultRun)
	second := doneRun(t, e, defaultRun)
	third := doneRun(t, e, defaultRun)
	firsts := resultsByCase(t, e, first.ID)
	for _, id := range []string{second.ID, third.ID} {
		for c, r := range resultsByCase(t, e, id) {
			if r.Status != core.ResultReused || r.ReusedFrom != firsts[c].ID {
				t.Errorf("run %s result %s: %s from %s, want reused from the origin %s", id, c, r.Status, r.ReusedFrom, firsts[c].ID)
			}
		}
	}
}

// TestReuseKeepsOriginExpiry: a reused output expires when its origin's does, not output_days after
// the run that reused it, so reusing an output does not keep it longer.
func TestReuseKeepsOriginExpiry(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 3)
	first := doneRun(t, e, defaultRun)
	soon := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET output_expires_at = $2 WHERE run_id = $1`, first.ID, soon); err != nil {
		t.Fatal(err)
	}
	second := doneRun(t, e, defaultRun)
	third := doneRun(t, e, defaultRun)
	for _, id := range []string{second.ID, third.ID} {
		for c, r := range resultsByCase(t, e, id) {
			if r.Status != core.ResultReused || r.OutputExpiresAt == nil || !r.OutputExpiresAt.Equal(soon) {
				t.Errorf("run %s result %s: %s expiring %v, want reused expiring with its origin at %s", id, c, r.Status, r.OutputExpiresAt, soon)
			}
		}
	}
}

// TestReuseOutputNotOpening: an earlier output that does not open is not reused, and the item is
// generated again instead of failing the run.
func TestReuseOutputNotOpening(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 3)
	first := doneRun(t, e, defaultRun)
	bad := resultsByCase(t, e, first.ID)["c01"]
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET output = '\x00'::bytea WHERE id = $1`, bad.ID); err != nil {
		t.Fatal(err)
	}
	second := doneRun(t, e, defaultRun)
	if cs := second.Summary.Candidates[0]; cs.Reused != 2 || cs.Generated != 1 {
		t.Fatalf("the second run: %+v; want c01 generated again and the other 2 reused", cs)
	}
	if r := resultsByCase(t, e, second.ID)["c01"]; r.Status != core.ResultOK || r.ReusedFrom != "" {
		t.Fatalf("c01: %s from %q, want generated again", r.Status, r.ReusedFrom)
	}
}

func TestReuseFresh(t *testing.T) {
	e := smokeEnv(t, 10)
	doneRun(t, e, defaultRun)
	in := defaultRun
	in.Fresh = true
	fresh := doneRun(t, e, in)
	cs := fresh.Summary.Candidates[0]
	if !fresh.Fresh || cs.Reused != 0 || cs.Generated != 10 || fresh.SpentUSD <= 0 {
		t.Fatalf("the fresh run: fresh %v, %+v spent %v; want 10 generated and paid", fresh.Fresh, cs, fresh.SpentUSD)
	}
	if n := ledgerRows(t, e, fresh.ID); n != 10 {
		t.Fatalf("%d ledger rows of the fresh run, want 10", n)
	}
}

func TestReuseCaseChanged(t *testing.T) {
	e := smokeEnv(t, 10)
	first := doneRun(t, e, defaultRun)
	body, _ := json.Marshal([]core.Case{evaltest.Case("c05", "[q05] question 05, asked again")})
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/datasets/gold/cases", string(body), core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("change c05: %d %s", resp.StatusCode, out)
	}
	second := doneRun(t, e, defaultRun)
	if cs := second.Summary.Candidates[0]; cs.Reused != 9 || cs.Generated != 1 {
		t.Fatalf("after c05 changed: %+v, want 9 reused and 1 generated", cs)
	}
	firsts := resultsByCase(t, e, first.ID)
	for c, r := range resultsByCase(t, e, second.ID) {
		want := core.ResultReused
		if c == "c05" {
			want = core.ResultOK
			if r.ReusedFrom != "" || r.CaseValidFrom.Equal(*firsts[c].CaseValidFrom) {
				t.Errorf("c05: reused from %q, version %s; want generated for its new version", r.ReusedFrom, r.CaseValidFrom)
			}
		}
		if r.Status != want {
			t.Errorf("result %s: status %s, want %s", c, r.Status, want)
		}
	}
	if n := ledgerRows(t, e, second.ID); n != 1 {
		t.Fatalf("%d ledger rows of the second run, want 1", n)
	}
}

func TestReuseConfigChanged(t *testing.T) {
	e := smokeEnv(t, 4)
	first := doneRun(t, e, defaultRun)
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-1"},
		"variants": []map[string]any{{"name": "default", "weight": 100, "settings": map[string]any{"max_tokens": 300}}}})
	second := doneRun(t, e, defaultRun)
	if cs := second.Summary.Candidates[0]; cs.Reused != 0 || cs.Generated != 4 {
		t.Fatalf("after the default variant changed: %+v, want 4 generated and none reused", cs)
	}
	firsts, seconds := resultsByCase(t, e, first.ID), resultsByCase(t, e, second.ID)
	for c, r := range seconds {
		if r.ConfigHash == "" || r.ConfigHash == firsts[c].ConfigHash {
			t.Errorf("result %s: config hash %q, want a new one (the first run's was %q)", c, r.ConfigHash, firsts[c].ConfigHash)
		}
	}
	// stable resolves to the default variant: the same config, so every output is reused.
	stable := doneRun(t, e, core.StartRun{Suite: "smoke", Candidates: []string{"stable"}})
	if cs := stable.Summary.Candidates[0]; cs.Reused != 4 || cs.Generated != 0 {
		t.Fatalf("stable after variant:default: %+v, want 4 reused", cs)
	}
	for c, r := range resultsByCase(t, e, stable.ID) {
		if r.ReusedFrom != seconds[c].ID || r.ConfigHash != seconds[c].ConfigHash {
			t.Errorf("stable result %s: reused from %s with config %q, want %s with %q", c, r.ReusedFrom, r.ConfigHash, seconds[c].ID, seconds[c].ConfigHash)
		}
	}
}

// verdictStore answers FindVerdict with its scores and records the keys it was asked.
type verdictStore struct {
	core.Store
	project string
	keys    []core.VerdictKey
	scores  []core.Score
}

func (s *verdictStore) FindVerdict(_ context.Context, _ core.EvalKeys, project string, key core.VerdictKey) ([]core.Score, error) {
	s.project = project
	s.keys = append(s.keys, key)
	return s.scores, nil
}

func TestVerdictReuser(t *testing.T) {
	ctx := context.Background()
	master := bytes.Repeat([]byte{0x42}, 32)
	box, err := secretbox.New(master, "evals")
	if err != nil {
		t.Fatal(err)
	}
	half := 0.5
	judge := func(state string, value *float64) core.Score {
		return core.Score{ID: core.NewID(), Project: "demo", ResultID: core.NewID(), RunID: core.NewID(), Name: "helpful",
			Criterion: "helpful", Source: core.ScoreSourceJudge, Rubric: "helpful", RubricVersion: 2, Judge: "helpful", JudgeVersion: 1,
			JudgeModelVersion: 3, State: state, Choice: "yes", Codes: []string{"panel_split"}, Value: value, Reason: "kind and right",
			OutputMAC: "m1", ExternalID: "ext-1", CreatedAt: time.Now()}
	}
	st := &verdictStore{scores: []core.Score{judge(core.StateScored, &half), judge(core.StateGraderError, nil)}}
	svc := eval.New(eval.Options{Store: st, Box: box, MasterKey: master})
	x := &eval.Exec{Run: &core.EvalRun{ID: core.NewID(), Project: "demo"}, Svc: svc}
	r := x.Reuser()
	if r == nil {
		t.Fatal("no reuser is set")
	}
	key := core.VerdictKey{Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 3, CaseID: "c01", OutputMAC: "m1", Repeat: 2}
	got, err := r.Verdict(ctx, x, key)
	if err != nil {
		t.Fatal(err)
	}
	if st.project != "demo" || len(st.keys) != 1 || st.keys[0] != key {
		t.Fatalf("the store was asked %v in project %q, want %v in demo", st.keys, st.project, key)
	}
	if len(got) != 2 || got[1].State != core.StateGraderError || got[1].Value != nil {
		t.Fatalf("Verdict answered %+v, want copies of both scores, the grader error included", got)
	}
	want := st.scores[0]
	want.ID, want.ResultID, want.RunID, want.ExternalID, want.CreatedAt = "", "", "", "", time.Time{}
	if !reflect.DeepEqual(got[0], want) {
		t.Fatalf("the copy %+v, want %+v", got[0], want)
	}
	*got[0].Value, got[0].Codes[0] = 0.9, "changed"
	if *st.scores[0].Value != 0.5 || st.scores[0].Codes[0] != "panel_split" {
		t.Fatal("the copy shares its value or codes with the store's score")
	}

	fresh := &eval.Exec{Run: &core.EvalRun{ID: core.NewID(), Project: "demo", Fresh: true}, Svc: svc}
	if fresh.Reuser() != nil {
		t.Fatal("a fresh run has a reuser")
	}
	if got, err := r.Verdict(ctx, fresh, key); err != nil || got != nil || len(st.keys) != 1 {
		t.Fatalf("Verdict for a fresh run: %+v, %v after %d lookups; want none and no lookup", got, err, len(st.keys))
	}
	if got, err := r.Output(ctx, fresh, &eval.Item{Case: core.Case{ID: "c01"}}, "abc"); err != nil || got != nil {
		t.Fatalf("Output for a fresh run: %+v, %v; want none", got, err)
	}
	st.scores = []core.Score{}
	if got, err := r.Verdict(ctx, x, key); err != nil || got != nil {
		t.Fatalf("Verdict with nothing found: %+v, %v; want none", got, err)
	}
}

// decodeExample reads a registry file of examples/evals.
func decodeExample(t *testing.T, name string) []registryfile.Document {
	t.Helper()
	data, err := os.ReadFile("../../examples/evals/" + name)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := registryfile.Decode(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return docs
}

func TestJudgeHelpfulV2Example(t *testing.T) {
	v2 := decodeExample(t, "judge-helpful-v2.yaml")
	if len(v2) != 1 || v2[0].Kind != core.KindJudge || v2[0].Name != "helpful" {
		t.Fatalf("judge-helpful-v2.yaml holds %+v, want one judge named helpful", v2)
	}
	var demo json.RawMessage
	for _, d := range decodeExample(t, "demo.yaml") {
		if d.Kind == core.KindJudge && d.Name == "helpful" {
			demo = d.Spec
		}
	}
	var was, now map[string]any
	if err := json.Unmarshal(demo, &was); err != nil {
		t.Fatalf("demo.yaml's judge helpful: %v", err)
	}
	if err := json.Unmarshal(v2[0].Spec, &now); err != nil {
		t.Fatal(err)
	}
	before, _ := was["max_tokens"].(float64)
	if after, _ := now["max_tokens"].(float64); before == 0 || after != before+100 {
		t.Fatalf("max_tokens %v then %v, want it raised by 100", was["max_tokens"], now["max_tokens"])
	}
	delete(was, "max_tokens")
	delete(now, "max_tokens")
	if !reflect.DeepEqual(was, now) {
		t.Fatalf("the spec changed beyond max_tokens:\n%v\nwas\n%v", now, was)
	}
	var spec core.JudgeSpec
	dec := json.NewDecoder(bytes.NewReader(v2[0].Spec))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil || spec.MaxTokens != 500 {
		t.Fatalf("the judge spec %s does not decode to a judge with max_tokens 500: %v", v2[0].Spec, err)
	}
}
