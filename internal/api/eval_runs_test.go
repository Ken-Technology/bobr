// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// rtEnv is evaltest's env whose small-1 answers GOOD reply, with dataset gold of n cases and suite smoke.
func rtEnv(t *testing.T, n int) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(n)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	return e
}

type rtRuns struct {
	Runs       []core.EvalRun `json:"runs"`
	NextCursor string         `json:"next_cursor"`
}

type rtResults struct {
	Results    []core.EvalResult `json:"results"`
	NextCursor string            `json:"next_cursor"`
}

func TestRunRoutes(t *testing.T) {
	e := rtEnv(t, 3)
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", `{"suite":"smoke","candidates":["variant:default"]}`)
	dsWant(t, "start", resp, body, http.StatusCreated, `"status":"running"`, `"candidates":[{"kind":"variant"`)
	first := dsDecode[core.EvalRun](t, body)
	e.Wait(t, first.ID)

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+first.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK, `"status":"done"`, `"interval":"wilson"`)
	if got := dsDecode[core.EvalRun](t, body); got.ID != first.ID || got.Summary == nil || *got.Summary.Candidates[0].Score != 1 {
		t.Fatalf("get answered %+v", got)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+core.NewID(), "")
	dsWant(t, "get a missing run", resp, body, http.StatusNotFound)

	second := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable"}})
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?limit=1", "")
	dsWant(t, "list", resp, body, http.StatusOK)
	page := dsDecode[rtRuns](t, body)
	if len(page.Runs) != 1 || page.Runs[0].ID != second.ID || page.NextCursor != second.ID {
		t.Fatalf("list limit 1: %+v, want the second run and a cursor", page)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?limit=1&cursor="+page.NextCursor, "")
	dsWant(t, "list with a cursor", resp, body, http.StatusOK)
	if page = dsDecode[rtRuns](t, body); len(page.Runs) != 1 || page.Runs[0].ID != first.ID || page.NextCursor != "" {
		t.Fatalf("list after the cursor: %+v, want the first run and no cursor", page)
	}
	for _, q := range []string{"limit=0", "limit=201", "kind=nope", "status=nope"} {
		resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?"+q, "")
		dsWant(t, "list "+q, resp, body, http.StatusBadRequest)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+first.ID+"/results", "")
	dsWant(t, "results", resp, body, http.StatusOK)
	all := dsDecode[rtResults](t, body)
	if len(all.Results) != 3 || all.NextCursor != "" || all.Results[0].CaseID != "c01" || all.Results[0].Output != nil {
		t.Fatalf("results: %+v, want 3 by case with no output", all)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+first.ID+"/results?limit=2", "")
	dsWant(t, "results limit 2", resp, body, http.StatusOK)
	part := dsDecode[rtResults](t, body)
	if len(part.Results) != 2 || part.NextCursor != part.Results[1].ID {
		t.Fatalf("results limit 2: %+v", part)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+first.ID+"/results?cursor="+part.NextCursor, "")
	dsWant(t, "results after the cursor", resp, body, http.StatusOK)
	if rest := dsDecode[rtResults](t, body); len(rest.Results) != 1 || rest.Results[0].CaseID != "c03" {
		t.Fatalf("results after the cursor: %+v, want c03", rest)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+core.NewID()+"/results", "")
	dsWant(t, "results of a missing run", resp, body, http.StatusNotFound)

	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+first.ID+"/stop", "")
	dsWant(t, "stop a done run", resp, body, http.StatusConflict, "is already done")
}

// TestGetRunDetail: GET /admin/v1/eval/runs/{id} answers the run's fields at the top level, as an EvalRunDetail.
func TestGetRunDetail(t *testing.T) {
	e := rtEnv(t, 2)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK, `"id":"`+run.ID+`"`, `"status":"done"`)
	d := dsDecode[core.EvalRunDetail](t, body)
	if d.ID != run.ID || d.Summary == nil || len(d.Candidates) != 1 {
		t.Fatalf("get answered %+v", d)
	}
}

// TestGetRunRan: GET /admin/v1/eval/runs/{id} answers what each side ran.
func TestGetRunRan(t *testing.T) {
	e := rtEnv(t, 1)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK,
		`"ran":{"source":"gateway","operation":"support.reply","variant":"default","model":"small-1"`)
	d := dsDecode[core.EvalRunDetail](t, body)
	if ran := d.Candidates[0].Ran; ran == nil || ran.ConfigHash == "" || !slices.Equal(ran.Vendors, []string{"fake-a"}) {
		t.Fatalf("ran %+v", ran)
	}
}

// TestGetRunVerdicts: GET /admin/v1/eval/runs/{id} answers a verdict for each candidate, the baseline first.
func TestGetRunVerdicts(t *testing.T) {
	e := rtEnv(t, 3)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK, `"verdicts":[`, `"reasons":[`,
		`"sentence":"stable is the baseline the other candidates are compared with."`)
	d := dsDecode[core.EvalRunDetail](t, body)
	if len(d.Verdicts) != 2 {
		t.Fatalf("%d verdicts, want 2: %s", len(d.Verdicts), body)
	}
	b, c := d.Verdicts[0], d.Verdicts[1]
	if b.Candidate != "stable" || b.Role != core.SideBaseline || b.Against != core.AgainstNone {
		t.Errorf("baseline verdict %+v", b)
	}
	// smoke has no gate block: the gate reads holdout with min_n 20 and no min, so a run of 3 cases on split all
	// leaves the candidate undecided.
	if c.Candidate != "variant:default" || c.Role != core.SideCandidate || c.Against != core.AgainstBaseline || c.Baseline != "stable" ||
		c.Result != core.RunResultUndecided || c.MinN != 20 {
		t.Errorf("candidate verdict %+v", c)
	}
	if b.Sentence != "stable is the baseline the other candidates are compared with." ||
		!strings.HasPrefix(c.Sentence, "variant:default is undecided: ") {
		t.Errorf("sentences %q and %q", b.Sentence, c.Sentence)
	}
}

// TestListRunsEveryContractKind lists runs by each kind the contract's listRuns offers, the trace kinds
// included: each answers 200, and only kind run finds the one run started here.
func TestListRunsEveryContractKind(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []any
	for _, p := range doc.Paths.Value("/admin/v1/eval/runs").Get.Parameters {
		if p.Value.In == "query" && p.Value.Name == "kind" {
			kinds = p.Value.Schema.Value.Enum
		}
	}
	if len(kinds) == 0 {
		t.Fatal("api/openapi.yaml: listRuns has no kind enum")
	}
	e := rtEnv(t, 1)
	e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	for _, k := range kinds {
		kind := fmt.Sprint(k)
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs?kind="+kind, "")
		dsWant(t, "list kind="+kind, resp, body, http.StatusOK)
		want := 0
		if kind == core.RunKindRun {
			want = 1
		}
		if n := len(dsDecode[rtRuns](t, body).Runs); n != want {
			t.Errorf("list kind=%s: %d runs, want %d", kind, n, want)
		}
	}
}

func TestListResultsHoldout(t *testing.T) {
	e := rtEnv(t, 20)
	var created struct {
		Key string `json:"key"`
	}
	out := e.Srv.MustCLI(t, "key", "create", "rt-change", "--role", "change", "--json")
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v: %s", err, out)
	}
	holdout := 0
	for _, c := range evaltest.Cases(20) {
		if core.CaseSplit(c.ID) == core.SplitHoldout {
			holdout++
		}
	}
	if holdout == 0 {
		t.Fatal("no held-out case among c01..c20")
	}
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	path := "/admin/v1/eval/runs/" + run.ID + "/results"
	change := []string{"Authorization", "Bearer " + created.Key}

	resp, body := e.Srv.Do(t, "GET", path+"?split=holdout", "", change...)
	dsWant(t, "a change key asking for held-out results", resp, body, http.StatusForbidden, `"code":"forbidden"`, `"message":"held-out case"`)
	resp, body = e.Srv.Do(t, "GET", path, "", change...)
	dsWant(t, "a change key's results", resp, body, http.StatusOK)
	for _, r := range dsDecode[rtResults](t, body).Results {
		if r.Split == core.SplitHoldout {
			t.Fatalf("a change key sees held-out result %s", r.CaseID)
		}
	}
	if n := len(dsDecode[rtResults](t, body).Results); n != 20-holdout {
		t.Fatalf("a change key sees %d results, want the %d dev ones", n, 20-holdout)
	}

	resp, body = e.Srv.Do(t, "GET", path+"?split=holdout", "")
	dsWant(t, "an admin key's held-out results", resp, body, http.StatusOK)
	if n := len(dsDecode[rtResults](t, body).Results); n != holdout {
		t.Fatalf("an admin key sees %d held-out results, want %d", n, holdout)
	}
}

// With no limit, a run's results come a page of 1,000 at a time, never the whole run at once.
func TestListResultsDefaultPage(t *testing.T) {
	e := rtEnv(t, 1)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	more := make([]core.EvalResult, 1000)
	for i := range more {
		id := fmt.Sprintf("x%04d", i)
		more[i] = core.EvalResult{ID: core.ResultID(run.ID, id, "variant:default", 0), RunID: run.ID, Project: e.Srv.Project,
			CaseID: id, Candidate: "variant:default", Split: core.CaseSplit(id), Status: core.ResultOK, State: core.StateUnscored}
	}
	if n, err := e.Srv.Store.PutResults(context.Background(), e.Keys(), more); err != nil || n != 1000 {
		t.Fatalf("put 1000 results: %d %v", n, err)
	}
	path := "/admin/v1/eval/runs/" + run.ID + "/results"
	resp, body := e.Srv.Do(t, "GET", path, "")
	dsWant(t, "results with no limit", resp, body, http.StatusOK)
	page := dsDecode[rtResults](t, body)
	if len(page.Results) != 1000 || page.NextCursor == "" {
		t.Fatalf("no limit answered %d results and cursor %q, want 1000 and a cursor", len(page.Results), page.NextCursor)
	}
	resp, body = e.Srv.Do(t, "GET", path+"?cursor="+page.NextCursor, "")
	dsWant(t, "the next page", resp, body, http.StatusOK)
	if rest := dsDecode[rtResults](t, body); len(rest.Results) != 1 || rest.NextCursor != "" {
		t.Fatalf("the next page: %d results, cursor %q, want 1 and none", len(rest.Results), rest.NextCursor)
	}
	resp, body = e.Srv.Do(t, "GET", path+"?limit=1001", "")
	dsWant(t, "limit 1001", resp, body, http.StatusBadRequest, "limit must be 1 to 1000")
}

// A run's cap is at most 1,000,000 USD: a larger one is refused before the run is created.
func TestStartRunCapBound(t *testing.T) {
	e := rtEnv(t, 1)
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", `{"suite":"smoke","candidates":["variant:default"],"cap_usd":1000001}`)
	dsWant(t, "a cap above 1000000", resp, body, http.StatusBadRequest, "cap_usd must be between 0 and 1000000")
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs", "")
	dsWant(t, "list", resp, body, http.StatusOK)
	if runs := dsDecode[rtRuns](t, body).Runs; len(runs) != 0 {
		t.Fatalf("the refused start made runs: %+v", runs)
	}
}
