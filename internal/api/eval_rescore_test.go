// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// rescoreEnv is evaltest's env where small-1 answers GOOD reply, with dataset gold of n cases and suite
// smoke on it with the scorer starts-good.
func rescoreEnv(t *testing.T, n int) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(n)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "starts-good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	return e
}

// rescore posts the rescore of run id with body and answers the status and the new run or the error message.
func rescore(t *testing.T, e *evaltest.Env, id, body string) (int, *core.EvalRun, string) {
	t.Helper()
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+id+"/rescore", body)
	if resp.StatusCode != http.StatusCreated {
		var ans struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.Unmarshal(out, &ans)
		return resp.StatusCode, nil, ans.Error.Message
	}
	var run core.EvalRun
	if err := json.Unmarshal(out, &run); err != nil {
		t.Fatalf("rescore: %v: %s", err, out)
	}
	return resp.StatusCode, &run, ""
}

func resultsOf(t *testing.T, e *evaltest.Env, runID string) map[string]core.EvalResult {
	t.Helper()
	out := map[string]core.EvalResult{}
	for _, r := range e.Results(t, runID) {
		out[r.CaseID] = r
	}
	return out
}

func taggedRows(t *testing.T, e *evaltest.Env, runID string) int {
	t.Helper()
	e.Srv.Settle(t)
	calls, _, err := e.Srv.Store.ListCalls(context.Background(), e.Srv.Project, core.CallFilter{Run: runID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return len(calls)
}

func TestRescoreUsesParentOutputs(t *testing.T) {
	e := rescoreEnv(t, 10)
	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if parent.Status != core.RunDone {
		t.Fatalf("the parent run ended %s (%s)", parent.Status, parent.StopReason)
	}
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "ends-reply", Type: core.ScorerRegex, Pattern: "reply$"})

	code, started, msg := rescore(t, e, parent.ID, "")
	if code != http.StatusCreated {
		t.Fatalf("rescore: %d %s", code, msg)
	}
	if started.Kind != core.RunKindRescore || started.ParentRun != parent.ID || started.Dataset != "gold" ||
		!started.DatasetAsOf.Equal(*parent.DatasetAsOf) || started.Fresh || len(started.Candidates) != 1 ||
		started.Candidates[0].Raw != "variant:default" || started.Specs.Suite.Scorers[0].Name != "ends-reply" {
		t.Fatalf("the rescore run %+v, want kind rescore of %s on the parent's dataset time with the current scorer", started, parent.ID)
	}
	run := e.Wait(t, started.ID)
	if run.Status != core.RunDone {
		t.Fatalf("the rescore ended %s (%s)", run.Status, run.StopReason)
	}
	parents := resultsOf(t, e, parent.ID)
	got := resultsOf(t, e, run.ID)
	if len(got) != 10 {
		t.Fatalf("%d results, want 10", len(got))
	}
	for c, r := range got {
		p := parents[c]
		if r.Status != core.ResultReused || r.ReusedFrom != p.ID || r.GenCallID != p.GenCallID || r.CostUSD != 0 || r.Candidate != "variant:default" {
			t.Errorf("result %s: status %s from %s gen call %s cost %v; want reused from %s with %s", c, r.Status, r.ReusedFrom, r.GenCallID, r.CostUSD, p.ID, p.GenCallID)
		}
		if len(r.Scores) != 1 || r.Scores[0].Name != "ends-reply" || r.Score == nil || *r.Score != 1 {
			t.Errorf("result %s: scores %+v, want ends-reply's only", c, r.Scores)
		}
	}
	if cs := run.Summary.Candidates[0]; cs.Reused != 10 || cs.Generated != 0 || run.SpentUSD != 0 {
		t.Fatalf("summary %+v spent %v, want 10 reused, nothing generated or paid", cs, run.SpentUSD)
	}
	if n := taggedRows(t, e, run.ID); n != 0 || len(e.Fake.Requests()) != 10 {
		t.Fatalf("%d ledger rows of the rescore, %d vendor requests; want none and the parent's 10", n, len(e.Fake.Requests()))
	}

	// A rescore of the rescore names the same origins; a fresh one is kept as fresh.
	code, again, msg := rescore(t, e, run.ID, `{"fresh": false}`)
	if code != http.StatusCreated {
		t.Fatalf("rescore of the rescore: %d %s", code, msg)
	}
	if again = e.Wait(t, again.ID); again.Status != core.RunDone {
		t.Fatalf("the second rescore ended %s (%s)", again.Status, again.StopReason)
	}
	for c, r := range resultsOf(t, e, again.ID) {
		if r.Status != core.ResultReused || r.ReusedFrom != parents[c].ID {
			t.Errorf("second rescore result %s: %s from %s, want reused from the origin %s", c, r.Status, r.ReusedFrom, parents[c].ID)
		}
	}
	code, fresh, msg := rescore(t, e, parent.ID, `{"fresh": true}`)
	if code != http.StatusCreated || !fresh.Fresh {
		t.Fatalf("a fresh rescore: %d %s %+v", code, msg, fresh)
	}
	if fresh = e.Wait(t, fresh.ID); fresh.Status != core.RunDone || len(e.Results(t, fresh.ID)) != 10 || taggedRows(t, e, fresh.ID) != 0 {
		t.Fatalf("the fresh rescore ended %s with %d results", fresh.Status, len(e.Results(t, fresh.ID)))
	}
	// Fresh turns off reuse, not the parent's outputs: they are still reused from their origin.
	for c, r := range resultsOf(t, e, fresh.ID) {
		if r.Status != core.ResultReused || r.ReusedFrom != parents[c].ID || r.GenCallID != parents[c].GenCallID {
			t.Errorf("fresh rescore result %s: %s from %q, want reused from the origin %s", c, r.Status, r.ReusedFrom, parents[c].ID)
		}
	}
	if cs := fresh.Summary.Candidates[0]; cs.Reused != 10 || cs.Generated != 0 {
		t.Fatalf("the fresh rescore's summary %+v, want 10 reused", cs)
	}
}

func TestRescoreKinds(t *testing.T) {
	ctx := context.Background()
	e := rescoreEnv(t, 2)
	now := time.Now().UTC()
	imported := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindImport, Suite: "smoke", Split: core.SplitAll,
		Repeats: 1, Executor: core.ExecutorClient, Status: core.RunDone, FinishedAt: &now, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, imported); err != nil {
		t.Fatal(err)
	}
	if code, _, msg := rescore(t, e, imported.ID, ""); code != http.StatusBadRequest || msg != "only runs of kind run or rescore can be re-scored" {
		t.Errorf("rescore of an import: %d %q", code, msg)
	}
	// A rescore started on the runs route gets the same checks.
	unknown := core.NewID()
	for parent, want := range map[string]string{
		imported.ID: "only runs of kind run or rescore can be re-scored",
		"":          "a rescore run needs a parent run",
		unknown:     "run " + unknown + " does not exist",
	} {
		body, _ := json.Marshal(core.StartRun{Kind: core.RunKindRescore, Suite: "smoke", Candidates: []string{"variant:default"}, Parent: parent})
		resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(body))
		var ans struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.Unmarshal(out, &ans)
		if resp.StatusCode != http.StatusBadRequest || ans.Error.Message != want {
			t.Errorf("start a rescore of %q: %d %s, want 400 %q", parent, resp.StatusCode, out, want)
		}
	}

	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	// An output past its expiry counts as gone before the expire loop clears it, and is not opened.
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET output_expires_at = now() - interval '1 minute' WHERE run_id = $1`, parent.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, msg := rescore(t, e, parent.ID, ""); code != http.StatusBadRequest || msg != "run "+parent.ID+" has no kept outputs to re-score" {
		t.Errorf("rescore of a run whose outputs are past their expiry: %d %q", code, msg)
	}
	if n, err := e.Srv.Store.ExpireOutputs(ctx, time.Now().AddDate(1, 0, 0)); err != nil || n != 2 {
		t.Fatalf("ExpireOutputs: %d, %v; want 2", n, err)
	}
	if code, _, msg := rescore(t, e, parent.ID, ""); code != http.StatusBadRequest || msg != "run "+parent.ID+" has no kept outputs to re-score" {
		t.Errorf("rescore of a run with no kept output: %d %q", code, msg)
	}

	admin := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := e.Srv.Store.CreateProject(ctx, "other", admin, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	theirs := *parent
	theirs.ID, theirs.Project = core.NewID(), "other"
	if err := e.Srv.Store.CreateRun(ctx, &theirs); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{theirs.ID, core.NewID(), "not-a-run"} {
		if code, _, msg := rescore(t, e, id, ""); code != http.StatusNotFound {
			t.Errorf("rescore of run %s: %d %q, want 404", id, code, msg)
		}
	}
	if code, _, msg := rescore(t, e, parent.ID, `{"fresh": true, "colour": "red"}`); code != http.StatusBadRequest {
		t.Errorf("a body with an unknown field: %d %q, want 400", code, msg)
	}
}

// TestRescoreDryRun: POST /admin/v1/eval/runs/{id}/rescore?dry_run=true answers the rescore as it would start and
// starts nothing, and refuses what the rescore refuses.
func TestRescoreDryRun(t *testing.T) {
	e := rescoreEnv(t, 10)
	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if parent.Status != core.RunDone {
		t.Fatalf("the parent run ended %s (%s)", parent.Status, parent.StopReason)
	}
	path := "/admin/v1/eval/runs/" + parent.ID + "/rescore"

	resp, body := e.Srv.Do(t, "POST", path+"?dry_run=true", `{"cap_usd":2,"fresh":true}`)
	dsWant(t, "preview", resp, body, http.StatusOK, `"items":10`, `"run":{"id":""`)
	pv := dsDecode[core.EvalRunPreview](t, body)
	if pv.Run.Kind != core.RunKindRescore || pv.Run.ParentRun != parent.ID || pv.Run.CapUSD != 2 || !pv.Run.Fresh ||
		pv.Run.Dataset != "gold" || pv.Tested.Cases != 10 || len(pv.Run.Candidates) != 1 {
		t.Fatalf("preview run %+v, %d cases; want a fresh rescore of %s on gold's 10 cases, cap 2, one candidate",
			pv.Run, pv.Tested.Cases, parent.ID)
	}
	// The suite's gate reads holdout and the parent ran on all: the preview says the rescore will read undecided.
	if !strings.Contains(strings.Join(pv.Notes, "\n"), "the run will read undecided") {
		t.Errorf("preview notes %q, want the undecided line", pv.Notes)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs", "")
	dsWant(t, "list", resp, body, http.StatusOK)
	if runs := dsDecode[rtRuns](t, body).Runs; len(runs) != 1 {
		t.Fatalf("after a preview the project has %d runs, want only the parent", len(runs))
	}

	resp, body = e.Srv.Do(t, "POST", path+"?dry_run=maybe", "")
	dsWant(t, "a bad dry_run", resp, body, http.StatusBadRequest, "dry_run must be true or false")
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+core.NewID()+"/rescore?dry_run=true", "")
	dsWant(t, "a missing run", resp, body, http.StatusNotFound)
	resp, body = e.Srv.Do(t, "POST", path+"?dry_run=true", `{"colour":"red"}`)
	dsWant(t, "an unknown field", resp, body, http.StatusBadRequest)

	// Without dry_run, or with false, the route starts the rescore as before.
	code, started, msg := rescore(t, e, parent.ID, "")
	if code != http.StatusCreated || started.Kind != core.RunKindRescore {
		t.Fatalf("rescore: %d %s", code, msg)
	}
	e.Wait(t, started.ID)
	resp, body = e.Srv.Do(t, "POST", path+"?dry_run=false", "")
	dsWant(t, "dry_run=false", resp, body, http.StatusCreated, `"kind":"rescore"`)
	e.Wait(t, dsDecode[core.EvalRun](t, body).ID)

	// A run whose outputs are gone has nothing to rescore, and its preview says so.
	if _, err := e.Srv.Store.Pool().Exec(context.Background(),
		`UPDATE eval_results SET output_expires_at = now() - interval '1 minute' WHERE run_id = $1`, parent.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = e.Srv.Do(t, "POST", path+"?dry_run=true", "")
	dsWant(t, "no kept outputs", resp, body, http.StatusBadRequest, "run "+parent.ID+" has no kept outputs to re-score")
}

// TestRescoreDryRunRefusesAsTheRescore: a rescore's preview refuses an import and another project's run as the
// rescore does, opens no test spend counter where the rescore opens one, takes the default cap when the body names
// none, and previews a rescore of a rescore on the rescore.
func TestRescoreDryRunRefusesAsTheRescore(t *testing.T) {
	ctx := context.Background()
	e := rescoreEnv(t, 3)
	counters := func() int {
		t.Helper()
		var n int
		if err := e.Srv.Store.Pool().QueryRow(ctx, `SELECT count(*) FROM test_spend_runs WHERE project = $1`, e.Srv.Project).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	now := time.Now().UTC()
	imported := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindImport, Suite: "smoke", Split: core.SplitAll,
		Repeats: 1, Executor: core.ExecutorClient, Status: core.RunDone, FinishedAt: &now, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, imported); err != nil {
		t.Fatal(err)
	}
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+imported.ID+"/rescore?dry_run=true", "")
	dsWant(t, "an import's preview", resp, body, http.StatusBadRequest, "only runs of kind run or rescore can be re-scored")

	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if parent.Status != core.RunDone {
		t.Fatalf("the parent run ended %s (%s)", parent.Status, parent.StopReason)
	}
	before := counters()
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+parent.ID+"/rescore?dry_run=true", "")
	dsWant(t, "a preview with no cap", resp, body, http.StatusOK, `"items":3`)
	if pv := dsDecode[core.EvalRunPreview](t, body); pv.Run.CapUSD <= 0 || pv.Run.Fresh {
		t.Fatalf("a preview with no cap: cap %v, fresh %v; want the default cap and not fresh", pv.Run.CapUSD, pv.Run.Fresh)
	}
	if n := counters(); n != before {
		t.Fatalf("a rescore's preview opened %d test spend counters", n-before)
	}

	admin := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := e.Srv.Store.CreateProject(ctx, "other", admin, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	theirs := *parent
	theirs.ID, theirs.Project = core.NewID(), "other"
	if err := e.Srv.Store.CreateRun(ctx, &theirs); err != nil {
		t.Fatal(err)
	}
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+theirs.ID+"/rescore?dry_run=true", "")
	dsWant(t, "another project's run", resp, body, http.StatusNotFound)

	// The rescore itself still opens its counter, and its own rescore previews on it.
	code, started, msg := rescore(t, e, parent.ID, "")
	if code != http.StatusCreated {
		t.Fatalf("rescore: %d %s", code, msg)
	}
	if n := counters(); n != before+1 {
		t.Fatalf("a rescore opened %d test spend counters, want 1", n-before)
	}
	e.Wait(t, started.ID)
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+started.ID+"/rescore?dry_run=true", `{"fresh":true}`)
	dsWant(t, "a rescore's rescore", resp, body, http.StatusOK, `"items":3`)
	if pv := dsDecode[core.EvalRunPreview](t, body); pv.Run.Kind != core.RunKindRescore || pv.Run.ParentRun != started.ID || !pv.Run.Fresh {
		t.Fatalf("a rescore's rescore preview %+v, want a fresh rescore of %s", pv.Run, started.ID)
	}
}
