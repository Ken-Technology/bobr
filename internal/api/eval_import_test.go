// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
)

// eiAnswer is ImportResult.
type eiAnswer struct {
	Runs     []core.EvalRun `json:"runs"`
	Results  int            `json:"results"`
	Scores   int            `json:"scores"`
	Labels   int            `json:"labels"`
	Examples int            `json:"examples"`
}

// eiLine is one line of a run's export.
type eiLine struct {
	Type   string           `json:"type"`
	Run    *core.EvalRun    `json:"run"`
	Case   *core.Case       `json:"case"`
	Result *core.EvalResult `json:"result"`
}

// eiKey creates a key of the role in project demo and answers its Authorization header pair.
func eiKey(t *testing.T, e *evaltest.Env, role string) []string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	out := e.Srv.MustCLI(t, "key", "create", "ei-"+role, "--role", role, "--json")
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v: %s", err, out)
	}
	return []string{"Authorization", "Bearer " + created.Key}
}

// eiExample reads an example file of examples/evals.
func eiExample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../examples/evals/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// eiBody is an ImportRequest: the file in base64, and the mapping when it is not "".
func eiBody(t *testing.T, file, mapping string) string {
	t.Helper()
	req := map[string]string{"file": base64.StdEncoding.EncodeToString([]byte(file)), "encoding": "base64"}
	if mapping != "" {
		req["map"] = mapping
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// eiLines decodes an NDJSON export.
func eiLines(t *testing.T, body []byte) []eiLine {
	t.Helper()
	var lines []eiLine
	for raw := range bytes.SplitSeq(bytes.TrimSpace(body), []byte("\n")) {
		lines = append(lines, dsDecode[eiLine](t, raw))
	}
	return lines
}

func TestImportJSONMapped(t *testing.T) {
	e := evaltest.Start(t)
	change := eiKey(t, e, "change")
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json",
		eiBody(t, eiExample(t, "kit-results.json"), eiExample(t, "kit-map.yaml")), change...)
	dsWant(t, "import", resp, body, http.StatusOK)
	ans := dsDecode[eiAnswer](t, body)
	if len(ans.Runs) != 1 || ans.Results != 8 || ans.Scores != 16 || ans.Labels != 0 || ans.Examples != 0 {
		t.Fatalf("import answered %s", body)
	}
	run := ans.Runs[0]
	if run.Kind != core.RunKindImport || run.Status != core.RunDone || run.Executor != core.ExecutorClient || run.Suite != "" ||
		run.Dataset != "" || run.Split != core.SplitAll || run.Repeats != 1 || run.FinishedAt == nil || run.CreatedBy != "ei-change" ||
		len(run.Candidates) != 1 || run.Candidates[0] != (core.Candidate{Kind: core.CandidateRecorded, Raw: "small-1"}) {
		t.Fatalf("run %+v", run)
	}
	var runCtx map[string]any
	if err := json.Unmarshal(run.Context, &runCtx); err != nil || runCtx["format"] != "json" || runCtx["source"] != "reply-check" || runCtx["cases"] != 8.0 {
		t.Fatalf("run context %s: %v", run.Context, err)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/results", "")
	dsWant(t, "results", resp, body, http.StatusOK)
	results := dsDecode[rtResults](t, body).Results
	if len(results) != 8 || results[0].CaseID != "k01" || results[0].Split != core.CaseSplit("k01") || results[0].DecidedBy != "imported" {
		t.Fatalf("results %+v", results)
	}
	full, err := e.Srv.Store.GetResult(context.Background(), e.Keys(), e.Srv.Project, results[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	// With tests.imported_output_days absent, an imported output never expires.
	if full.Output == nil || full.Output.Content[0].Text != "GOOD reply" || full.OutputExpiresAt != nil || len(full.Scores) != 2 {
		t.Fatalf("result k01 %+v", full)
	}
	for _, sc := range full.Scores {
		if sc.Source != core.ScoreSourceImported || sc.Judge != "imported:json:"+sc.Name || sc.Value == nil || *sc.Value != 1 {
			t.Fatalf("score %+v", sc)
		}
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get the run", resp, body, http.StatusOK)
	got := dsDecode[core.EvalRun](t, body)
	if got.Summary == nil || len(got.Summary.Candidates) != 1 {
		t.Fatalf("summary %+v", got.Summary)
	}
	cs := got.Summary.Candidates[0]
	if cs.Candidate != "small-1" || cs.N != 8 || cs.Scored != 8 || cs.Passed != 6 || cs.Score == nil || *cs.Score != 0.75 ||
		cs.Interval != "wilson" || cs.Low == nil || *cs.Low >= 0.75 || *cs.High <= 0.75 || cs.CostUSD <= 0 ||
		cs.LatencyP50MS != 460 || cs.LatencyP95MS != 620 {
		t.Fatalf("summary of small-1 %+v", cs)
	}
}

func TestImportRefusals(t *testing.T) {
	e := evaltest.Start(t)
	kit, kitMap := eiExample(t, "kit-results.json"), eiExample(t, "kit-map.yaml")
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=csv", eiBody(t, kit, ""))
	dsWant(t, "an unknown format", resp, body, http.StatusBadRequest,
		`unknown format \"csv\"; this server reads: `+strings.Join(importers.Formats(), ", "))
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json", eiBody(t, kit, ""))
	dsWant(t, "json without a map", resp, body, http.StatusBadRequest, "needs a mapping")
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", eiBody(t, kit, kitMap))
	dsWant(t, "bobr with a map", resp, body, http.StatusBadRequest, "map is for the json format only")
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json", `{"file":"{}","encoding":"hex","map":"case_id: id"}`)
	dsWant(t, "encoding hex", resp, body, http.StatusBadRequest, "encoding must be")
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", `{"file":"{\"type\":\"case\"}"}`)
	dsWant(t, "an importer's error", resp, body, http.StatusBadRequest, `"code":"invalid"`, "line 1")
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json", eiBody(t, kit, kitMap), eiKey(t, e, "read")...)
	dsWant(t, "a read key", resp, body, http.StatusForbidden)
	// Text the store would refuse, or a terminal would run, is refused before the run is created.
	codes := `"c"` + strings.Repeat(`,"c"`, 128)
	for _, c := range []struct{ name, result, want string }{
		{"a NUL in a score name", `{"case_id":"c01","candidate":"stable","scores":[{"name":"n\u0000x","state":"scored","value":1}]}`,
			"result 0: score 0: its name must be at most 256 bytes of text with no control characters"},
		{"an escape in a criterion", `{"case_id":"c01","candidate":"stable","scores":[{"name":"n","criterion":"\u001b[2J","state":"scored","value":1}]}`,
			"result 0: score 0: its criterion"},
		{"a NUL in a choice", `{"case_id":"c01","candidate":"stable","scores":[{"name":"n","choice":"\u0000","state":"scored"}]}`,
			"result 0: score 0: its choice"},
		{"a NUL in a judge", `{"case_id":"c01","candidate":"stable","scores":[{"name":"n","judge":"j\u0000","state":"scored"}]}`,
			"result 0: score 0: its judge"},
		{"a NUL in a code", `{"case_id":"c01","candidate":"stable","scores":[{"name":"n","codes":["ok","\u0000"],"state":"scored"}]}`,
			"result 0: score 0: a code"},
		{"129 codes", `{"case_id":"c01","candidate":"stable","scores":[{"name":"n","codes":[` + codes + `],"state":"scored"}]}`,
			"result 0: score 0: at most 128 codes"},
		{"a NUL in an error kind", `{"case_id":"c01","candidate":"stable","status":"error","error_kind":"t\u0000"}`,
			"result 0: its error_kind"},
		{"a NUL in decided_by", `{"case_id":"c01","candidate":"stable","decided_by":"d\u0000"}`,
			"result 0: its decided_by"},
	} {
		resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", eiBody(t, eiBobr(c.result), ""))
		dsWant(t, c.name, resp, body, http.StatusBadRequest, `"code":"invalid"`, c.want)
	}
	if runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{}); err != nil || len(runs) != 0 {
		t.Fatalf("the refusals made runs: %+v %v", runs, err)
	}
}

// eiBobr is a bobr export of one run with no case lines and a result line for each result object.
func eiBobr(results ...string) string {
	lines := []string{`{"type":"run","run":{"id":"r1"}}`}
	for _, r := range results {
		lines = append(lines, `{"type":"result","result":`+r+`}`)
	}
	return strings.Join(lines, "\n")
}

// Scores that are not all 0 or 1 get a bootstrap interval, as a server run's do, so the score sits inside it.
func TestImportBootstrapInterval(t *testing.T) {
	e := evaltest.Start(t)
	var results []string
	for _, id := range []string{"c01", "c02", "c03"} {
		results = append(results, `{"case_id":"`+id+`","candidate":"stable","status":"ok","state":"scored","score":0.6}`)
	}
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", eiBody(t, eiBobr(results...), ""))
	dsWant(t, "import", resp, body, http.StatusOK)
	ans := dsDecode[eiAnswer](t, body)
	if len(ans.Runs) != 1 || ans.Runs[0].Summary == nil || len(ans.Runs[0].Summary.Candidates) != 1 {
		t.Fatalf("import answered %s", body)
	}
	cs := ans.Runs[0].Summary.Candidates[0]
	near := func(v *float64) bool { return v != nil && *v > 0.6-1e-9 && *v < 0.6+1e-9 }
	if cs.Interval != "bootstrap" || !near(cs.Score) || !near(cs.Low) || !near(cs.High) || *cs.Low > *cs.Score+1e-12 || *cs.High < *cs.Score-1e-12 {
		t.Fatalf("summary %+v, want score 0.6 with a bootstrap interval around it", cs)
	}
}

func TestExportRoundTrip(t *testing.T) {
	e := rtEnv(t, 3)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/export", "")
	dsWant(t, "export", resp, body, http.StatusOK)
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("content type %q", ct)
	}
	lines := eiLines(t, body)
	if len(lines) != 1+3+3 || lines[0].Type != "run" || lines[0].Run == nil || lines[0].Run.ID != run.ID {
		t.Fatalf("export: %s", body)
	}
	for i, l := range lines[1:4] {
		if l.Type != "case" || l.Case == nil || l.Case.ID != fmt.Sprintf("c%02d", i+1) || len(l.Case.Input.Messages) == 0 {
			t.Fatalf("line %d: %+v", i+2, l)
		}
	}
	old := map[string]core.EvalResult{}
	for i, l := range lines[4:] {
		if l.Type != "result" || l.Result == nil || l.Result.CaseID != fmt.Sprintf("c%02d", i+1) || l.Result.Output == nil || len(l.Result.Scores) != 1 {
			t.Fatalf("line %d: %+v", i+5, l)
		}
		old[l.Result.CaseID] = *l.Result
	}

	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", eiBody(t, string(body), ""))
	dsWant(t, "import the export", resp, body, http.StatusOK)
	ans := dsDecode[eiAnswer](t, body)
	if len(ans.Runs) != 1 || ans.Results != 3 || ans.Scores != 3 {
		t.Fatalf("import answered %s", body)
	}
	imported := ans.Runs[0]
	if imported.Candidates[0].Raw != "variant:default" || imported.Kind != core.RunKindImport {
		t.Fatalf("imported run %+v", imported)
	}
	if runCtx := dsDecode[map[string]any](t, imported.Context); runCtx["source"] != run.ID || runCtx["format"] != "bobr" || runCtx["cases"] != 3.0 {
		t.Fatalf("imported run context %s, want source %s", imported.Context, run.ID)
	}
	results := e.Results(t, imported.ID)
	if len(results) != len(old) {
		t.Fatalf("%d results, want %d", len(results), len(old))
	}
	for _, r := range results {
		was := old[r.CaseID]
		if r.Candidate != was.Candidate || r.Repeat != was.Repeat || *r.Score != *was.Score || r.State != was.State || r.GenCallID != "" ||
			r.Output == nil || r.Output.Content[0].Text != was.Output.Content[0].Text {
			t.Fatalf("case %s: %+v, was %+v", r.CaseID, r, was)
		}
		if len(r.Scores) != 1 || *r.Scores[0].Value != *was.Scores[0].Value || r.Scores[0].Source != core.ScoreSourceImported ||
			r.Scores[0].Judge != "imported:bobr:good" || r.Scores[0].Name != "good" {
			t.Fatalf("case %s: scores %+v, were %+v", r.CaseID, r.Scores, was.Scores)
		}
	}
}

func TestExportHoldoutHidden(t *testing.T) {
	e := rtEnv(t, 20)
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
	count := func(lines []eiLine) (cases, results, heldOut int) {
		for _, l := range lines {
			switch {
			case l.Case != nil:
				cases++
				if l.Case.Split == core.SplitHoldout {
					heldOut++
				}
			case l.Result != nil:
				results++
				if l.Result.Split == core.SplitHoldout {
					heldOut++
				}
			}
		}
		return
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/export", "", eiKey(t, e, "change")...)
	dsWant(t, "a change key's export", resp, body, http.StatusOK)
	lines := eiLines(t, body)
	if cases, results, heldOut := count(lines); cases != 20-holdout || results != 20-holdout || heldOut != 0 || lines[0].Run == nil {
		t.Fatalf("a change key's export: %d cases, %d results, %d held out", cases, results, heldOut)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/export", "")
	dsWant(t, "the admin key's export", resp, body, http.StatusOK)
	if cases, results, heldOut := count(eiLines(t, body)); cases != 20 || results != 20 || heldOut != 2*holdout {
		t.Fatalf("the admin key's export: %d cases, %d results, %d held out", cases, results, heldOut)
	}
}

func TestExportJSONForm(t *testing.T) {
	e := rtEnv(t, 2)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	path := "/admin/v1/eval/runs/" + run.ID + "/export"
	_, ndjson := e.Srv.Do(t, "GET", path, "")
	resp, body := e.Srv.Do(t, "GET", path, "", "Accept", "application/json")
	dsWant(t, "export as JSON", resp, body, http.StatusOK)
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
	elems := dsDecode[[]json.RawMessage](t, body)
	lines := strings.Split(strings.TrimSpace(string(ndjson)), "\n")
	if len(elems) != len(lines) || len(elems) != 5 {
		t.Fatalf("%d elements and %d lines, want 5 of each", len(elems), len(lines))
	}
	for i := range elems {
		if string(elems[i]) != lines[i] {
			t.Fatalf("element %d is %s, line %d is %s", i, elems[i], i+1, lines[i])
		}
	}
}

func TestExportOtherProject(t *testing.T) {
	e := evaltest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json",
		eiBody(t, eiExample(t, "kit-results.json"), eiExample(t, "kit-map.yaml")))
	dsWant(t, "import", resp, body, http.StatusOK)
	run := dsDecode[eiAnswer](t, body).Runs[0]
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	dsWant(t, "create project other", resp, body, http.StatusCreated)
	other := dsDecode[struct {
		Key string `json:"key"`
	}](t, body)
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/export", "", "Authorization", "Bearer "+other.Key)
	dsWant(t, "another project's export", resp, body, http.StatusNotFound)
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+core.NewID()+"/export", "")
	dsWant(t, "a missing run's export", resp, body, http.StatusNotFound)
}

// The label import's tests: rubric helpful (criterion helpful, choices yes 1 and no 0, code invented_fact)
// and dataset support-gold with cases c01 to c12.

func eiLabelsEnv(t *testing.T) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{
		Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply help?", Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}},
		Codes:    []core.Code{{Key: "invented_fact"}},
	})
	ctx, audit := context.Background(), core.Audit{Reason: "test", Actor: "test", ActorKind: "system"}
	if _, _, err := e.Srv.Store.CreateDataset(ctx, e.Srv.Project, core.Dataset{Name: "support-gold", Kind: core.DatasetCases, Operation: "support.reply"}, audit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Srv.Store.PutCases(ctx, e.Keys(), e.Srv.Project, "support-gold", evaltest.Cases(12), audit, false); err != nil {
		t.Fatal(err)
	}
	return e
}

// eiImportLabels posts a labels file and answers the status and body.
func eiImportLabels(t *testing.T, e *evaltest.Env, query, file string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return e.Srv.Do(t, "POST", "/admin/v1/eval/labels/import"+query, eiBody(t, file, ""), header...)
}

// eiExamples answers labels.helpful's cases by id.
func eiExamples(t *testing.T, e *evaltest.Env) map[string]core.Case {
	t.Helper()
	cases, _, err := e.Srv.Store.ListCases(context.Background(), e.Keys(), e.Srv.Project, core.LabelsDataset("helpful"), core.CaseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.Case{}
	for _, c := range cases {
		out[c.ID] = c
	}
	return out
}

// eiCaseLabels decodes an example's labels.
func eiCaseLabels(t *testing.T, c core.Case) []core.CaseLabel {
	t.Helper()
	var labels []core.CaseLabel
	if err := json.Unmarshal(c.Expected, &labels); err != nil {
		t.Fatalf("example %s: %v: %s", c.ID, err, c.Expected)
	}
	return labels
}

// eiChanges counts the project's change rows.
func eiChanges(t *testing.T, e *evaltest.Env) int {
	t.Helper()
	changes, err := e.Srv.Store.ListChanges(context.Background(), e.Srv.Project, "", "", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return len(changes)
}

func TestImportLabelsExample(t *testing.T) {
	e := eiLabelsEnv(t)
	file := eiExample(t, "labels-old.csv")
	resp, body := eiImportLabels(t, e, "", file)
	dsWant(t, "import", resp, body, http.StatusOK)
	if ans := dsDecode[eiAnswer](t, body); ans.Labels != 12 || ans.Examples != 12 || ans.Scores != 0 || ans.Results != 0 || ans.Runs == nil {
		t.Fatalf("import answered %s", body)
	}
	examples := eiExamples(t, e)
	if len(examples) != 12 {
		t.Fatalf("labels.helpful holds %d cases, want 12", len(examples))
	}
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	for _, c := range examples {
		choice, output := "yes", "GOOD reply"
		if c.Meta.SourceCase == "c12" {
			choice, output = "no", "BAD reply"
		}
		labels := eiCaseLabels(t, c)
		if !strings.HasPrefix(c.ID, c.Meta.SourceCase+".") || c.Meta.CallID != "" || c.Recorded == nil || c.Recorded.Content[0].Text != output ||
			len(c.Input.Messages) == 0 || len(labels) != 1 || labels[0].Labeler != "reviewer-a" || labels[0].Choices["helpful"] != choice ||
			!labels[0].At.Equal(at) {
			t.Fatalf("example %+v with labels %+v", c, labels)
		}
	}

	before := eiChanges(t, e)
	resp, body = eiImportLabels(t, e, "?format=csv", file)
	dsWant(t, "import again", resp, body, http.StatusOK)
	if ans := dsDecode[eiAnswer](t, body); ans.Labels != 12 || ans.Examples != 0 {
		t.Fatalf("import again answered %s", body)
	}
	if after := eiChanges(t, e); after != before {
		t.Fatalf("importing again wrote %d change rows", after-before)
	}
}

// eiCall makes one native call on support.reply and answers its call id.
func eiCall(t *testing.T, e *evaltest.Env) string {
	t.Helper()
	resp, body := e.Srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}}`)
	dsWant(t, "a native call", resp, body, http.StatusOK)
	id := resp.Header.Get(core.HeaderCallID)
	if id == "" {
		t.Fatal("the call answered no call id")
	}
	e.Srv.Settle(t)
	return id
}

// eiInsertCall inserts one imported ledger row with an external id, and set applied, and answers its call id.
func eiInsertCall(t *testing.T, e *evaltest.Env, externalID string, set func(*core.CallRow)) string {
	t.Helper()
	id := core.NewID()
	row := core.CallRow{ID: id, CallID: id, Attempt: 1, Project: e.Srv.Project, StartedAt: time.Now().UTC().Add(-time.Hour),
		Operation: "support.reply", Group: "support", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: "ok",
		CostSource: core.CostPriceTable, CacheStatus: "off", Source: core.SourceImport, ExternalID: externalID}
	if set != nil {
		set(&row)
	}
	if n, err := e.Srv.Store.InsertCalls(context.Background(), []core.CallRow{row}); err != nil || n != 1 {
		t.Fatalf("insert call: %d %v", n, err)
	}
	return id
}

// eiCallScores answers the scores on a call.
func eiCallScores(t *testing.T, e *evaltest.Env, callID string) []core.Score {
	t.Helper()
	scores, err := e.Srv.Store.ListScores(context.Background(), e.Keys(), e.Srv.Project, core.ScoreFilter{CallID: callID})
	if err != nil {
		t.Fatal(err)
	}
	return scores
}

func TestImportLabelsOnCalls(t *testing.T) {
	e := eiLabelsEnv(t)
	native := eiCall(t, e)
	old := eiInsertCall(t, e, "old-1", nil)
	file := "subject,rubric,labeler,at,codes,helpful,input,output\n" +
		native + ",helpful,ann,2026-10-02T10:00:00.123456789Z,invented_fact,no,the question,BAD reply\n" +
		"old-1,helpful,ann,2026-10-02T10:01:00Z,,yes,another question,GOOD reply\n"
	resp, body := eiImportLabels(t, e, "?format=csv", file)
	dsWant(t, "import", resp, body, http.StatusOK)
	if ans := dsDecode[eiAnswer](t, body); ans.Labels != 2 || ans.Scores != 2 || ans.Examples != 2 {
		t.Fatalf("import answered %s", body)
	}
	for _, c := range []struct {
		call, choice string
		value        float64
		codes        int
	}{{native, "no", 0, 1}, {old, "yes", 1, 0}} {
		scores := eiCallScores(t, e, c.call)
		if len(scores) != 1 {
			t.Fatalf("call %s holds %d scores, want 1", c.call, len(scores))
		}
		sc := scores[0]
		if sc.Source != core.ScoreSourceImported || sc.Name != "helpful" || sc.Criterion != "helpful" || sc.Rubric != "helpful" ||
			sc.RubricVersion == 0 || sc.Labeler != "ann" || sc.Choice != c.choice || *sc.Value != c.value || len(sc.Codes) != c.codes ||
			sc.Judge != "imported:labels:csv" || sc.State != core.StateScored || sc.CreatedAt.Year() != 2026 || sc.CreatedAt.Month() != 10 {
			t.Fatalf("call %s: score %+v", c.call, sc)
		}
	}
	examples := eiExamples(t, e)
	if len(examples) != 2 {
		t.Fatalf("%d examples, want 2", len(examples))
	}
	for _, ex := range examples {
		if ex.Meta.CallID == "" || ex.Meta.SourceCase != ex.Meta.CallID || ex.Input.Messages[0].Content[0].Text == "" {
			t.Fatalf("example %+v", ex)
		}
	}

	resp, body = eiImportLabels(t, e, "?format=csv", file)
	dsWant(t, "import again", resp, body, http.StatusOK)
	if ans := dsDecode[eiAnswer](t, body); ans.Scores != 0 || ans.Examples != 0 {
		t.Fatalf("import again answered %s", body)
	}
	if n := len(eiCallScores(t, e, native)) + len(eiCallScores(t, e, old)); n != 2 {
		t.Fatalf("the calls hold %d scores after importing again, want 2", n)
	}
}

func TestImportLabelsSensitiveCall(t *testing.T) {
	e := eiLabelsEnv(t)
	sensitive := eiInsertCall(t, e, "", func(r *core.CallRow) { r.Sensitive = true })
	zdr := eiInsertCall(t, e, "", func(r *core.CallRow) { r.Privacy = "zdr" })
	file := `{"subject": "` + sensitive + `", "rubric": "helpful", "labeler": "ann", "choices": {"helpful": "yes"}, "input": "q", "output": "a"}
{"subject": "` + zdr + `", "rubric": "helpful", "labeler": "ann", "choices": {"helpful": "no"}, "input": "q", "output": "a"}
`
	resp, body := eiImportLabels(t, e, "?format=ndjson", file)
	dsWant(t, "import", resp, body, http.StatusOK)
	if ans := dsDecode[eiAnswer](t, body); ans.Labels != 2 || ans.Scores != 2 || ans.Examples != 0 {
		t.Fatalf("import answered %s", body)
	}
	if len(eiCallScores(t, e, sensitive)) != 1 || len(eiCallScores(t, e, zdr)) != 1 {
		t.Fatal("the scores are not stored")
	}
	if _, err := e.Srv.Store.GetDataset(context.Background(), e.Srv.Project, core.LabelsDataset("helpful")); err == nil {
		t.Fatal("labels.helpful was made for labels on calls whose text is never stored")
	}
}

func TestImportLabelsMergesLabelers(t *testing.T) {
	e := eiLabelsEnv(t)
	const header = "subject,dataset,rubric,labeler,at,helpful,output\n"
	resp, body := eiImportLabels(t, e, "", header+"c01,support-gold,helpful,reviewer-a,2026-10-01T09:00:00Z,yes,GOOD reply\n")
	dsWant(t, "reviewer-a", resp, body, http.StatusOK)
	resp, body = eiImportLabels(t, e, "", header+"c01,support-gold,helpful,reviewer-b,2026-10-01T10:00:00Z,no,GOOD reply\n")
	dsWant(t, "reviewer-b", resp, body, http.StatusOK)
	examples := eiExamples(t, e)
	if len(examples) != 1 {
		t.Fatalf("%d examples, want 1", len(examples))
	}
	for _, ex := range examples {
		labels := eiCaseLabels(t, ex)
		if len(labels) != 2 || labels[0].Labeler != "reviewer-a" || labels[1].Labeler != "reviewer-b" || labels[1].Choices["helpful"] != "no" {
			t.Fatalf("labels %+v", labels)
		}
	}
	resp, body = eiImportLabels(t, e, "", header+"c01,support-gold,helpful,reviewer-a,2026-10-03T09:00:00Z,no,GOOD reply\n")
	dsWant(t, "reviewer-a again", resp, body, http.StatusOK)
	if ans := dsDecode[eiAnswer](t, body); ans.Examples != 1 {
		t.Fatalf("reviewer-a again answered %s", body)
	}
	for _, ex := range eiExamples(t, e) {
		labels := eiCaseLabels(t, ex)
		if len(labels) != 2 || labels[0].Labeler != "reviewer-a" || labels[0].Choices["helpful"] != "no" || labels[1].Labeler != "reviewer-b" {
			t.Fatalf("labels %+v", labels)
		}
	}
}

func TestImportLabelsRefusals(t *testing.T) {
	e := eiLabelsEnv(t)
	call := eiCall(t, e)
	before := eiChanges(t, e)
	const header = "subject,dataset,rubric,labeler,helpful,codes,output\n"
	good := call + ",,helpful,ann,yes,,GOOD reply\n"
	for _, c := range []struct{ name, rows, want string }{
		{"an unknown rubric", "c01,support-gold,nope,ann,yes,,GOOD reply\n", "label 2: unknown rubric nope"},
		{"a choice the criterion lacks", "c01,support-gold,helpful,ann,maybe,,GOOD reply\n", "label 2: criterion helpful of rubric helpful has no choice maybe"},
		{"a code the rubric lacks", "c01,support-gold,helpful,ann,yes,rude,GOOD reply\n", "label 2: rubric helpful has no code rude"},
		{"no choice", "c01,support-gold,helpful,ann,,,GOOD reply\n", "label 2: no choice"},
		{"no labeler", "c01,support-gold,helpful,,yes,,GOOD reply\n", "label 2: labeler is empty"},
		{"a subject that is nothing", "nothing-1,,helpful,ann,yes,,GOOD reply\n", "label 2: subject nothing-1 is not a call id or an external id"},
		{"a case the dataset lacks", "c99,support-gold,helpful,ann,yes,,GOOD reply\n", "label 2: dataset support-gold has no case c99"},
		{"a case with no output", "c01,support-gold,helpful,ann,yes,,\n", "label 2: case c01 has no output to label: add an output column"},
	} {
		resp, body := eiImportLabels(t, e, "", header+good+c.rows)
		dsWant(t, c.name, resp, body, http.StatusBadRequest, `"code":"invalid"`, c.want)
	}
	resp, body := eiImportLabels(t, e, "", "subject,rubric,labeler,tone\n"+call+",helpful,ann,warm\n")
	dsWant(t, "a criterion the rubric lacks", resp, body, http.StatusBadRequest, "label 1: rubric helpful has no criterion tone")
	resp, body = eiImportLabels(t, e, "", header+good, eiKey(t, e, "change")...)
	dsWant(t, "a change key", resp, body, http.StatusForbidden)
	resp, body = eiImportLabels(t, e, "?format=xlsx", header+good)
	dsWant(t, "an unknown format", resp, body, http.StatusBadRequest, "format must be csv or ndjson")

	if n := len(eiCallScores(t, e, call)); n != 0 {
		t.Fatalf("the refusals stored %d scores", n)
	}
	if _, err := e.Srv.Store.GetDataset(context.Background(), e.Srv.Project, core.LabelsDataset("helpful")); err == nil {
		t.Fatal("the refusals made labels.helpful")
	}
	// The change key made one change row (its key); nothing else wrote one.
	if after := eiChanges(t, e); after != before+1 {
		t.Fatalf("the refusals wrote %d change rows", after-before-1)
	}
}
