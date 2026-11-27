// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

// fileRules: small-1 answers GOOD reply; small-2 the same, except BAD reply on [q09], [q25], [q27] and [q28].
// Rules given first win.
func fileRules(first ...fakevendor.Rule) []fakevendor.Rule {
	rules := first
	for _, q := range []string{"[q09]", "[q25]", "[q27]", "[q28]"} {
		rules = append(rules, fakevendor.Rule{Model: "small-2", Contains: q, Reply: fakevendor.Reply{Text: "BAD reply"}})
	}
	return append(rules,
		fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
}

// fileEnv is evaltest's env with small-2, the file rules, dataset gold of the cases (c01..c40 when none
// are given) and suite support-quality with a required regex scorer ^GOOD.
func fileEnv(t *testing.T, cases []core.Case, first ...fakevendor.Rule) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	e.Rules(fileRules(first...)...)
	if cases == nil {
		cases = evaltest.Cases(40)
	}
	e.Dataset(t, "gold", "support.reply", cases...)
	e.Suite(t, "support-quality", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD", Required: true})
	return e
}

// writeFile writes docs as a registry file in a new temporary directory and answers its path.
func writeFile(t *testing.T, docs ...registryfile.Document) string {
	t.Helper()
	data, err := registryfile.Encode(docs)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// doc is a registry file document with spec as JSON.
func doc(t *testing.T, kind core.Kind, name string, spec any) registryfile.Document {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	return registryfile.Document{Kind: kind, Name: name, Spec: raw}
}

// movedToSmall2 is the registry as bobr export writes it, with operation support.reply on small-2.
func movedToSmall2(t *testing.T, e *evaltest.Env) []registryfile.Document {
	t.Helper()
	docs, err := registryfile.Decode([]byte(e.Srv.MustCLI(t, "export")))
	if err != nil {
		t.Fatal(err)
	}
	moved := false
	for i, d := range docs {
		if d.Kind != core.KindOperation || d.Name != "support.reply" {
			continue
		}
		var spec map[string]any
		if err := json.Unmarshal(d.Spec, &spec); err != nil {
			t.Fatal(err)
		}
		spec["settings"].(map[string]any)["model"] = "small-2"
		docs[i] = doc(t, d.Kind, d.Name, spec)
		moved = true
	}
	if !moved {
		t.Fatalf("bobr export holds no operation support.reply: %+v", docs)
	}
	return docs
}

// startError posts a start and answers its status and error message.
func startError(t *testing.T, e *evaltest.Env, in core.StartRun) (int, string) {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(body))
	var ans struct {
		Error struct{ Message string } `json:"error"`
	}
	_ = json.Unmarshal(out, &ans)
	return resp.StatusCode, ans.Error.Message
}

// vendorSaw counts the fake vendor's requests by "model/max_tokens".
func vendorSaw(t *testing.T, e *evaltest.Env) map[string]int {
	t.Helper()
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
	return seen
}

// liveUnchanged answers a check that the live snapshot, as it is now, is not changed later: neither
// the snapshot read now nor the one the registry holds then.
func liveUnchanged(t *testing.T, e *evaltest.Env) func() {
	t.Helper()
	snapJSON := func(snap *core.Snapshot) string {
		b, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	snapshot := func() *core.Snapshot {
		snap, err := e.Srv.Parts.Registry.Snapshot(e.Srv.Project)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	live := snapshot()
	before := snapJSON(live)
	return func() {
		t.Helper()
		if after, now := snapJSON(live), snapJSON(snapshot()); after != before || now != before {
			t.Fatalf("the live snapshot changed:\nbefore %s\nafter  %s\nnow    %s", before, after, now)
		}
	}
}

func TestFileCandidateScoresAsFile(t *testing.T) {
	e := fileEnv(t, nil)
	path := writeFile(t, movedToSmall2(t, e)...)
	checkLive := liveUnchanged(t, e)
	file := "file:" + path + "#support.reply"
	out := e.Srv.MustCLI(t, "eval", "run", "--suite", "support-quality", "--candidate", file, "--candidate", "model:small-2",
		"--split", "holdout", "--fresh", "--json")
	var run core.EvalRun
	if err := json.Unmarshal([]byte(out), &run); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	scores := map[string]map[string]float64{} // candidate -> case -> score
	for _, r := range e.Results(t, run.ID) {
		if r.Status != core.ResultOK || r.Score == nil {
			t.Fatalf("result %s %s: status %s %s, score %v", r.CaseID, r.Candidate, r.Status, r.ErrorKind, r.Score)
		}
		if scores[r.Candidate] == nil {
			scores[r.Candidate] = map[string]float64{}
		}
		scores[r.Candidate][r.CaseID] = *r.Score
	}
	want := map[string]float64{"c09": 0, "c25": 0, "c27": 0, "c28": 0, "c32": 1, "c40": 1}
	for _, cand := range []string{file, "model:small-2"} {
		if len(scores[cand]) != len(want) {
			t.Fatalf("candidate %s scored %v, want %v", cand, scores[cand], want)
		}
		for c, s := range want {
			if got, ok := scores[cand][c]; !ok || got != s {
				t.Errorf("candidate %s case %s scored %v, want %v", cand, c, got, s)
			}
		}
	}
	if seen := vendorSaw(t, e); seen["small-2/0"] != 12 || len(seen) != 1 {
		t.Fatalf("the vendor saw %v, want 12 requests of small-2 and nothing else", seen)
	}
	checkLive()
	// The kept documents are on the run, under the file's key.
	stored, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var kept map[string][]registryfile.Document
	if err := json.Unmarshal(stored.Context, &kept); err != nil {
		t.Fatalf("context %s: %v", stored.Context, err)
	}
	for _, d := range kept["file:"+path] {
		if d.Kind == core.KindModel || d.Kind == core.KindVendor || d.Kind == core.KindSuite {
			t.Errorf("the run keeps %s %s, want only operations, groups, overrides and settings", d.Kind, d.Name)
		}
	}
	if len(kept["file:"+path]) == 0 {
		t.Fatalf("context %s keeps nothing under file:%s", stored.Context, path)
	}
}

// A file that makes the operation sensitive keeps its candidate's outputs out of storage and its calls'
// captures off, as the live operation would; the same file without it keeps both.
func TestFileCandidateSensitive(t *testing.T) {
	ctx := context.Background()
	e := fileEnv(t, evaltest.Cases(2))
	for _, sensitive := range []bool{false, true} {
		path := writeFile(t, doc(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
			"sensitive": sensitive, "settings": map[string]any{"model": "small-2"}}))
		text, _ := os.ReadFile(path)
		run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"},
			Files: map[string]string{path: string(text)}, Fresh: true})
		if run.Status != core.RunDone {
			t.Fatalf("sensitive %v: status %s (%s), want done", sensitive, run.Status, run.StopReason)
		}
		e.Srv.Settle(t)
		results := e.Results(t, run.ID)
		if len(results) != 2 {
			t.Fatalf("sensitive %v: %d results, want 2", sensitive, len(results))
		}
		for _, r := range results {
			_, _, err := e.Srv.Store.GetCapture(ctx, e.Srv.Project, r.GenCallID)
			captured := err == nil
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				t.Fatal(err)
			}
			if r.Status != core.ResultOK || (r.Output != nil) == sensitive || captured == sensitive {
				t.Errorf("sensitive %v: result %s %s, output %v, captured %v; want output and capture only when not sensitive",
					sensitive, r.CaseID, r.Status, r.Output != nil, captured)
			}
		}
	}
}

// A failed build of a file's snapshot is not kept: the next item of the execution builds it again.
func TestFileSnapshotRetriesFailedBuild(t *testing.T) {
	ctx := context.Background()
	e := fileEnv(t, evaltest.Cases(1))
	x := &eval.Exec{Run: &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project}, Svc: e.Srv.Parts.Evals.(*eval.Service)}
	if _, err := eval.FileSnapshotForTest(ctx, x, "f.yaml"); err == nil {
		t.Fatal("a run that keeps no documents of the file built its snapshot")
	}
	docs := []registryfile.Document{doc(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-2"}})}
	kept, err := json.Marshal(map[string]any{"file:f.yaml": docs})
	if err != nil {
		t.Fatal(err)
	}
	x.Run.Context = kept
	snap, err := eval.FileSnapshotForTest(ctx, x, "f.yaml")
	if err != nil || snap.Operations["support.reply"].Settings.Model != "small-2" {
		t.Fatalf("after the documents are kept: %v; want the file's operation on small-2", err)
	}
}

func TestFileCandidateRefusesRouteChange(t *testing.T) {
	e := fileEnv(t, evaltest.Cases(2))
	op := doc(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-2"}})
	pricier := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 5, Output: 2},
		Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}}}
	for _, tc := range []struct {
		doc  registryfile.Document
		want string
	}{
		{doc(t, core.KindModel, "small-1", pricier), "changes model small-1"},
		{doc(t, core.KindModel, "small-9", pricier), "changes model small-9"},
		{doc(t, core.KindVendor, "fake-a", core.VendorSpec{Adapter: "openai", BaseURL: "http://127.0.0.1:1/v1"}), "changes vendor fake-a"},
	} {
		path := writeFile(t, op, tc.doc)
		raw := "file:" + path + "#support.reply"
		stdout, stderr, code := e.Srv.CLI(t, "eval", "run", "--suite", "support-quality", "--candidate", raw)
		want := "file " + path + " " + tc.want + "; an override cannot change a route"
		if code == 0 || !strings.Contains(stderr+stdout, want) {
			t.Errorf("start with %s %s: exit %d, %s%s; want a refusal %q", tc.doc.Kind, tc.doc.Name, code, stdout, stderr, want)
		}
		text, _ := os.ReadFile(path)
		status, msg := startError(t, e, core.StartRun{Suite: "support-quality", Candidates: []string{raw}, Files: map[string]string{path: string(text)}})
		if status != http.StatusBadRequest || msg != want {
			t.Errorf("start with %s %s: %d %q, want 400 %q", tc.doc.Kind, tc.doc.Name, status, msg, want)
		}
	}
	// The live model, unchanged, passes.
	live := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 2},
		Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}}}
	path := writeFile(t, op, doc(t, core.KindModel, "small-1", live))
	text, _ := os.ReadFile(path)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"}, Files: map[string]string{path: string(text)}})
	if run.Status != core.RunDone {
		t.Fatalf("a file with the live model: status %s (%s), want done", run.Status, run.StopReason)
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("%d runs written (%v), want only the one that passed", len(runs), err)
	}
}

func TestFileCandidateWrongOperation(t *testing.T) {
	e := fileEnv(t, evaltest.Cases(2))
	path := writeFile(t, doc(t, core.KindOperation, "other.op", map[string]any{"group": "support", "settings": map[string]any{"model": "small-2"}}))
	text, _ := os.ReadFile(path)
	files := map[string]string{path: string(text)}
	badYAML, badSpec := "kind: operation\nname: [\n", "kind: operation\nname: support.reply\nspec:\n  model: small-2\n"
	// A typo in a model document is its decode error, not a route change.
	typoModel := "kind: model\nname: small-1\nspec:\n  types: [chat]\n  prices: {input: 1, output: 2}\n"
	for _, tc := range []struct {
		raw   string
		files map[string]string
		want  string
	}{
		{"file:" + path + "#other.op", files, "candidate file:" + path + "#other.op names operation other.op, the suite runs support.reply"},
		{"file:" + path + "#support.reply", nil, "candidate file:" + path + "#support.reply names file " + path + ", which the request did not send"},
		{"file:bad.yaml#support.reply", map[string]string{"bad.yaml": badYAML}, "document 1"},
		{"file:bad.yaml#support.reply", map[string]string{"bad.yaml": badSpec}, `invalid operation spec: json: unknown field "model"`},
		{"file:typo.yaml#support.reply", map[string]string{"typo.yaml": typoModel}, `invalid model spec: json: unknown field "prices"`},
	} {
		status, msg := startError(t, e, core.StartRun{Suite: "support-quality", Candidates: []string{tc.raw}, Files: tc.files})
		if status != http.StatusBadRequest || !strings.HasPrefix(msg, tc.want) {
			t.Errorf("start %s: %d %q, want 400 %q", tc.raw, status, msg, tc.want)
		}
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil || len(runs) != 0 {
		t.Fatalf("%d runs written (%v), want none", len(runs), err)
	}
}

func TestFileCandidateKeepsLive(t *testing.T) {
	cases := evaltest.Cases(3)
	cases[0].Meta.Tenant, cases[1].Meta.Tenant = "t1", "t2"
	e := fileEnv(t, cases)
	e.Put(t, core.KindOverride, "t2-short", core.OverrideSpec{Tenant: "t2", Operation: "support.reply", Settings: core.Settings{MaxTokens: 32}})
	path := writeFile(t, doc(t, core.KindOverride, "t1-tight", core.OverrideSpec{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{MaxTokens: 64}}))
	text, _ := os.ReadFile(path)

	checkLive := liveUnchanged(t, e)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"}, Files: map[string]string{path: string(text)}})
	if run.Status != core.RunDone || run.Summary == nil || run.Summary.Candidates[0].Passed != 3 {
		t.Fatalf("status %s (%s), summary %+v; want done with 3 passed", run.Status, run.StopReason, run.Summary)
	}
	// c01 (t1) gets the file's override, c02 (t2) keeps the live one, c03 neither; all on the live model.
	if seen := vendorSaw(t, e); seen["small-1/64"] != 1 || seen["small-1/32"] != 1 || seen["small-1/0"] != 1 || len(seen) != 3 {
		t.Fatalf("the vendor saw %v, want small-1 with max tokens 64, 32 and none", seen)
	}
	checkLive()
}

func TestFileCandidateResumes(t *testing.T) {
	ctx := context.Background()
	eval.SwapStopRules(t, stopAfter(2, eval.Stop{Status: core.RunPaused, Reason: core.StopPrecision}))
	// The 3rd and 4th cases answer late, so the pause comes after the 1st and 2nd.
	late := func(q string) fakevendor.Rule {
		return fakevendor.Rule{Model: "small-2", Contains: q, Reply: fakevendor.Reply{Text: "GOOD reply", Delay: 5 * time.Second}}
	}
	e := fileEnv(t, evaltest.Cases(4), late("[q03]"), late("[q04]"))
	path := writeFile(t, movedToSmall2(t, e)...)
	text, _ := os.ReadFile(path)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"}, Files: map[string]string{path: string(text)}})
	if run.Status != core.RunPaused {
		t.Fatalf("status %s (%s), want paused", run.Status, run.StopReason)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	e.Rules(fileRules()...) // the resumed items answer at once
	svc := e.Srv.Parts.Evals.(*eval.Service)
	if err := svc.Resume(ctx, e.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	run = e.Wait(t, run.ID)
	results := e.Results(t, run.ID)
	if run.Status != core.RunDone || len(results) != 4 {
		t.Fatalf("after the resume: status %s (%s), %d results; want done with 4", run.Status, run.StopReason, len(results))
	}
	for _, r := range results {
		if r.Status != core.ResultOK {
			t.Errorf("result %s: status %s %s", r.CaseID, r.Status, r.ErrorKind)
		}
	}
	if seen := vendorSaw(t, e); seen["small-1/0"] != 0 || seen["small-2/0"] < 4 {
		t.Fatalf("the vendor saw %v, want every request on small-2, as the file says", seen)
	}
}
