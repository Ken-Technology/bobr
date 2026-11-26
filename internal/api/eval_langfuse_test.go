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

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
	"github.com/Ken-Technology/bobr/internal/eval/importers/langfusetest"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// lfAnswer is LangfuseImportResult.
type lfAnswer struct {
	Runs          []core.EvalRun `json:"runs"`
	Results       int            `json:"results"`
	Scores        int            `json:"scores"`
	Datasets      int            `json:"datasets"`
	Cases         int            `json:"cases"`
	SkippedNoCall int            `json:"skipped_no_call"`
	Capped        []string       `json:"capped"`
}

// lfEnv is bobr with support.reply, the stand-in's keys stored as the secrets lf-public and lf-secret, and two
// imported call rows: tr-1's, and tr-3's, which is sensitive.
type lfEnv struct {
	*evaltest.Env
	lf         *langfusetest.Server
	tr1, tr3   string // the call ids
	goldName   string // Support Gold's bobr name
	smokeName  string
	importPath string
}

func startLangfuse(t *testing.T, tweaks ...func(*api.Parts)) *lfEnv {
	t.Helper()
	e := &lfEnv{Env: evaltest.Start(t, tweaks...), lf: langfusetest.Start(t), importPath: "/admin/v1/eval/import/langfuse",
		goldName: importers.LangfuseDatasetName("Support Gold"), smokeName: importers.LangfuseDatasetName("smoke")}
	lfSecret(t, e, "lf-public", langfusetest.PublicKey)
	lfSecret(t, e, "lf-secret", langfusetest.SecretKey)
	e.tr1 = eiInsertCall(t, e.Env, "tr-1", nil)
	e.tr3 = eiInsertCall(t, e.Env, "tr-3", func(r *core.CallRow) { r.Sensitive = true })
	return e
}

// lfSecret stores a secret.
func lfSecret(t *testing.T, e *lfEnv, name, value string) {
	t.Helper()
	resp, body := e.Srv.Do(t, "PUT", "/admin/v1/secrets/"+name, `{"value":"`+value+`"}`, core.HeaderReason, "test")
	dsWant(t, "store secret "+name, resp, body, http.StatusNoContent)
}

// lfBody is a LangfuseImportRequest for the stand-in, with set applied.
func lfBody(t *testing.T, e *lfEnv, set func(map[string]any)) string {
	t.Helper()
	req := map[string]any{"url": e.lf.URL + "/", "public_key_secret": "lf-public", "secret_key_secret": "lf-secret", "operation": "support.reply"}
	if set != nil {
		set(req)
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// lfImport imports and wants a 200.
func lfImport(t *testing.T, e *lfEnv, set func(map[string]any)) lfAnswer {
	t.Helper()
	resp, body := e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, set))
	dsWant(t, "import langfuse", resp, body, http.StatusOK)
	return dsDecode[lfAnswer](t, body)
}

func TestImportLangfuse(t *testing.T) {
	e := startLangfuse(t)
	ans := lfImport(t, e, nil)
	if ans.Datasets != 2 || ans.Cases != 5 || len(ans.Runs) != 1 || ans.Results != 3 || ans.SkippedNoCall != 2 || ans.Scores != 5 ||
		ans.Capped == nil || len(ans.Capped) != 0 {
		t.Fatalf("import answered %+v", ans)
	}
	run := ans.Runs[0]
	if run.Kind != core.RunKindImport || run.Status != core.RunDone || run.Executor != core.ExecutorClient || run.Dataset != e.goldName ||
		run.DatasetAsOf == nil || run.CreatedBy == "" || len(run.Candidates) != 1 || run.Candidates[0].Raw != "langfuse:baseline" {
		t.Fatalf("run %+v", run)
	}
	var runCtx struct {
		Format, Source string
		Cases          int
	}
	if err := json.Unmarshal(run.Context, &runCtx); err != nil || runCtx.Format != "langfuse" || runCtx.Source != "Support Gold/baseline" || runCtx.Cases != 3 {
		t.Fatalf("run context %s", run.Context)
	}

	for name, cases := range map[string]int{e.smokeName: 2, e.goldName: 3} {
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/datasets/"+name, "")
		dsWant(t, "dataset "+name, resp, body, http.StatusOK)
		if d := dsDecode[core.Dataset](t, body); d.Kind != core.DatasetCases || d.Operation != "support.reply" || d.Cases != cases ||
			d.Description != "imported from Langfuse" {
			t.Fatalf("dataset %s: %+v", name, d)
		}
	}

	// The run's page has a summary for langfuse:baseline: two results scored, one not.
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "the run", resp, body, http.StatusOK)
	got := dsDecode[core.EvalRun](t, body)
	if got.Summary == nil || len(got.Summary.Candidates) != 1 {
		t.Fatalf("the run's summary: %s", body)
	}
	if cs := got.Summary.Candidates[0]; cs.Candidate != "langfuse:baseline" || cs.N != 3 || cs.Scored != 2 || cs.Unscored != 1 || cs.Score == nil || *cs.Score != 0.5 {
		t.Fatalf("the run's summary: %+v", cs)
	}
	results := e.Results(t, run.ID)
	if len(results) != 3 {
		t.Fatalf("%d results", len(results))
	}
	scores, err := e.Srv.Store.ListScores(context.Background(), e.Keys(), e.Srv.Project, core.ScoreFilter{RunID: run.ID})
	if err != nil || len(scores) != 3 {
		t.Fatalf("the run's scores: %v %+v", err, scores)
	}
	for _, sc := range scores {
		if sc.Source != core.ScoreSourceImported || sc.ExternalID != "" || sc.CallID != "" || !strings.HasPrefix(sc.Judge, "imported:langfuse:") {
			t.Fatalf("a result's score: %+v", sc)
		}
	}

	// tr-1's call holds helpful with its reason; tr-3's, a sensitive call, holds tone with no reason.
	s1, s3 := eiCallScores(t, e.Env, e.tr1), eiCallScores(t, e.Env, e.tr3)
	if len(s1) != 1 || s1[0].Name != "helpful" || s1[0].Source != core.ScoreSourceImported || s1[0].ExternalID != "langfuse:sc-1" ||
		s1[0].Reason != "Clear and correct." || s1[0].Comment != "" || s1[0].Judge != "imported:langfuse:annotation" || s1[0].Value == nil || *s1[0].Value != 1 {
		t.Fatalf("tr-1's call scores: %+v", s1)
	}
	if len(s3) != 1 || s3[0].Name != "tone" || s3[0].ExternalID != "langfuse:sc-3" || s3[0].Reason != "" || s3[0].Comment != "" ||
		s3[0].Choice != "formal" || s3[0].State != core.StateUnscored {
		t.Fatalf("tr-3's call scores: %+v", s3)
	}
}

func TestImportLangfuseTwice(t *testing.T) {
	e := startLangfuse(t)
	first := lfImport(t, e, nil)
	before := eiChanges(t, e.Env)
	second := lfImport(t, e, nil)
	if second.Cases != 0 || second.Datasets != 2 || len(second.Runs) != 1 || second.Runs[0].ID == first.Runs[0].ID ||
		second.Scores != 3 || second.SkippedNoCall != 2 {
		t.Fatalf("the second import answered %+v", second)
	}
	if after := eiChanges(t, e.Env); after != before {
		t.Fatalf("the second import wrote %d change rows", after-before)
	}
	if s1, s3 := eiCallScores(t, e.Env, e.tr1), eiCallScores(t, e.Env, e.tr3); len(s1) != 1 || len(s3) != 1 {
		t.Fatalf("after two imports the calls hold %d and %d scores, want 1 and 1", len(s1), len(s3))
	}
}

func TestImportLangfuseRefusals(t *testing.T) {
	e := startLangfuse(t)
	change := eiKey(t, e.Env, "change")
	resp, body := e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, nil), change...)
	dsWant(t, "a change key", resp, body, http.StatusForbidden, `"forbidden"`)

	fifty1 := make([]string, 51)
	for i := range fifty1 {
		fifty1[i] = "d"
	}
	for _, c := range []struct {
		what string
		set  func(map[string]any)
		want string
	}{
		{"a missing secret", func(m map[string]any) { m["public_key_secret"] = "nope" }, `"secret nope does not exist"`},
		{"a secret name that is not a name", func(m map[string]any) { m["secret_key_secret"] = "Not A Name" }, "secret_key_secret must be a secret name"},
		{"user info", func(m map[string]any) { m["url"] = "https://user:pw@langfuse.example.com" }, "url must be the Langfuse base URL"},
		{"a query", func(m map[string]any) { m["url"] = e.lf.URL + "?a=1" }, "url must be the Langfuse base URL"},
		{"a fragment", func(m map[string]any) { m["url"] = e.lf.URL + "#top" }, "url must be the Langfuse base URL"},
		{"another scheme", func(m map[string]any) { m["url"] = "ftp://langfuse.example.com" }, "url must be the Langfuse base URL"},
		{"no host", func(m map[string]any) { m["url"] = "https:///api" }, "url must be the Langfuse base URL"},
		{"an unknown operation", func(m map[string]any) { m["operation"] = "nope.op" }, `"operation nope.op does not exist"`},
		{"no operation", func(m map[string]any) { delete(m, "operation") }, "operation is required"},
		{"51 datasets", func(m map[string]any) { m["datasets"] = fifty1 }, "at most 50 datasets"},
		{"an empty dataset name", func(m map[string]any) { m["datasets"] = []string{"smoke", ""} }, "must not be empty"},
		{"a since that does not parse", func(m map[string]any) { m["since"] = "yesterday" }, "since must be an RFC 3339 time"},
		{"an unknown field", func(m map[string]any) { m["project"] = "other" }, "project"},
	} {
		resp, body := e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, c.set))
		dsWant(t, c.what, resp, body, http.StatusBadRequest, `"invalid"`, c.want)
	}
	if paths := e.lf.Paths(); len(paths) != 0 {
		t.Fatalf("the refusals called the stand-in: %v", paths)
	}

	lfSecret(t, e, "lf-wrong", "sk-wrong-value")
	resp, body = e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, func(m map[string]any) { m["secret_key_secret"] = "lf-wrong" }))
	dsWant(t, "wrong keys", resp, body, http.StatusBadRequest, `"invalid"`, `"langfuse refused the keys (401)"`)
	if strings.Contains(string(body), "sk-wrong-value") || strings.Contains(string(body), langfusetest.FailBody) {
		t.Fatalf("wrong keys answered %s", body)
	}
	resp, body = e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, func(m map[string]any) { m["datasets"] = []string{"smoke", "nope"} }))
	dsWant(t, "an unknown dataset", resp, body, http.StatusBadRequest, `"langfuse has no dataset nope"`)
	e.lf.FailNext(http.StatusInternalServerError)
	resp, body = e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, nil))
	dsWant(t, "a 500", resp, body, http.StatusServiceUnavailable, `"unavailable"`, `"langfuse: GET /api/public/v2/datasets: 500"`)
	e.lf.Close()
	resp, body = e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, nil))
	dsWant(t, "a closed stand-in", resp, body, http.StatusServiceUnavailable, `"unavailable"`, "unreachable")

	// Nothing was written.
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/datasets/"+e.smokeName, "")
	dsWant(t, "after the refusals", resp, body, http.StatusNotFound)
	if s := eiCallScores(t, e.Env, e.tr1); len(s) != 0 {
		t.Fatalf("after the refusals tr-1's call holds %+v", s)
	}
}

func TestImportLangfuseOperationConflict(t *testing.T) {
	e := startLangfuse(t)
	e.Srv.MustCLI(t, "op", "add", "support.draft", "--group", "support", "--model", "small-1")
	e.Dataset(t, e.smokeName, "support.draft")
	resp, body := e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, nil))
	dsWant(t, "smoke for another operation", resp, body, http.StatusConflict, `"conflict"`)
	// Support Gold, read before smoke, stays; nothing after smoke was written.
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/datasets/"+e.goldName, "")
	dsWant(t, "Support Gold", resp, body, http.StatusOK)
	if s := eiCallScores(t, e.Env, e.tr1); len(s) != 0 {
		t.Fatalf("tr-1's call holds %+v", s)
	}
}

func TestImportLangfuseScoreWithNoIDs(t *testing.T) {
	e := startLangfuse(t)
	e.lf.AddScore(langfusetest.Score{ID: "sc-5", Name: "helpful", DataType: "NUMERIC", Value: 1.0, Source: "API",
		Subject: &langfusetest.Subject{Kind: "trace", ID: ""}})
	e.lf.AddScore(langfusetest.Score{ID: "sc-6", Name: "helpful", DataType: "NUMERIC", Value: 1.0, Source: "API",
		Subject: &langfusetest.Subject{Kind: "session", ID: "session-1"}})
	blank := eiInsertCall(t, e.Env, "", nil) // the newest row: what a lookup by an empty external id would find
	ans := lfImport(t, e, nil)
	if ans.SkippedNoCall != 4 || ans.Scores != 5 {
		t.Fatalf("import answered %+v", ans)
	}
	if s := eiCallScores(t, e.Env, blank); len(s) != 0 {
		t.Fatalf("the call with no external id holds %+v", s)
	}
}

// A score that landed on a call by its observation id, before a call with its trace id came in, is already
// imported: the next import skips it instead of failing on the project's unique score external id, and still
// writes the new scores in the same batch.
func TestImportLangfuseScoreOnANewerCall(t *testing.T) {
	e := startLangfuse(t)
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	e.lf.AddScore(langfusetest.Score{ID: "sc-7", Name: "helpful", DataType: "NUMERIC", Value: 1.0, Source: "API", Timestamp: at,
		Subject: &langfusetest.Subject{Kind: "observation", ID: "obs-7", TraceID: "tr-7"}})
	byObservation := eiInsertCall(t, e.Env, "obs-7", nil)
	if ans := lfImport(t, e, nil); ans.Scores != 6 || ans.SkippedNoCall != 2 {
		t.Fatalf("the first import answered %+v", ans)
	}

	byTrace := eiInsertCall(t, e.Env, "tr-7", nil) // now tr-7's call matches sc-7 first
	tr8 := eiInsertCall(t, e.Env, "tr-8", nil)
	e.lf.AddScore(langfusetest.Score{ID: "sc-8", Name: "helpful", DataType: "NUMERIC", Value: 0.0, Source: "API", Timestamp: at,
		Subject: &langfusetest.Subject{Kind: "trace", ID: "tr-8"}})
	for i := range 2 {
		ans := lfImport(t, e, nil)
		if want := 3 + 1 - i; ans.Scores != want || len(ans.Runs) != 1 { // the run's 3, and sc-8 the first time
			t.Fatalf("import %d after tr-7's call came in answered %+v, want %d scores", i+2, ans, want)
		}
	}
	if s := eiCallScores(t, e.Env, byObservation); len(s) != 1 || s[0].ExternalID != "langfuse:sc-7" {
		t.Fatalf("obs-7's call holds %+v", s)
	}
	if s := eiCallScores(t, e.Env, byTrace); len(s) != 0 {
		t.Fatalf("tr-7's call holds %+v", s)
	}
	if s := eiCallScores(t, e.Env, tr8); len(s) != 1 || s[0].ExternalID != "langfuse:sc-8" {
		t.Fatalf("tr-8's call holds %+v", s)
	}
}

// A call with a zero-retention row, or whose operation is sensitive now, keeps no reason on its score; a plain
// call keeps it.
func TestImportLangfuseNoTextCalls(t *testing.T) {
	e := startLangfuse(t)
	e.Srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	for _, trace := range []string{"tr-zdr", "tr-secret", "tr-plain"} {
		e.lf.AddScore(langfusetest.Score{ID: "sc-" + trace, Name: "helpful", DataType: "NUMERIC", Value: 1.0, Source: "ANNOTATION",
			Comment: "A reason.", Timestamp: at, Subject: &langfusetest.Subject{Kind: "trace", ID: trace}})
	}
	calls := map[string]struct{ id, reason string }{
		"zero-retention": {eiInsertCall(t, e.Env, "tr-zdr", func(r *core.CallRow) { r.Privacy = "zdr" }), ""},
		"sensitive now":  {eiInsertCall(t, e.Env, "tr-secret", func(r *core.CallRow) { r.Operation = "support.secret" }), ""},
		"plain":          {eiInsertCall(t, e.Env, "tr-plain", nil), "A reason."},
	}
	lfImport(t, e, nil)
	for name, c := range calls {
		if s := eiCallScores(t, e.Env, c.id); len(s) != 1 || s[0].Reason != c.reason || s[0].Comment != "" {
			t.Errorf("the %s call holds %+v, want one score with reason %q", name, s, c.reason)
		}
	}
}

// A run none of whose items is a case writes no run.
func TestImportLangfuseRunWithNoResults(t *testing.T) {
	e := startLangfuse(t)
	at := time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC)
	e.lf.Experiments = append(e.lf.Experiments, langfusetest.Experiment{ID: "exp-2", Name: "empty", DatasetID: "ds-2", StartTime: at, EndTime: at})
	e.lf.RunItems = append(e.lf.RunItems, langfusetest.ExperimentItem{ID: "obs-x", TraceID: "tr-x", StartTime: at, ExperimentID: "exp-2",
		ExperimentName: "empty", ExperimentItemID: "not-an-item"})
	ans := lfImport(t, e, nil)
	if len(ans.Runs) != 1 || ans.Results != 3 || !strings.Contains(string(ans.Runs[0].Context), "Support Gold/baseline") {
		t.Fatalf("import answered %+v", ans)
	}
}

// With EvalHTTP refusing private addresses, as BOBR_OUTBOUND_PRIVATE=deny makes it, the stand-in on 127.0.0.1
// is never reached; with no EvalHTTP the handler refuses them too.
func TestImportLangfuseOutboundRule(t *testing.T) {
	for name, client := range map[string]*http.Client{"deny": outbound.NewClient(true), "nil": nil} {
		e := startLangfuse(t, func(p *api.Parts) { p.EvalHTTP = client })
		resp, body := e.Srv.Do(t, "POST", e.importPath, lfBody(t, e, nil))
		dsWant(t, name, resp, body, http.StatusServiceUnavailable, `"langfuse: GET /api/public/v2/datasets: unreachable"`)
		if paths := e.lf.Paths(); len(paths) != 0 {
			t.Fatalf("%s: the stand-in served %v", name, paths)
		}
	}
}
