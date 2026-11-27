// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

// A candidate whose settings bind a prompt brings it itself (gen_gateway.go), and a file: candidate runs the
// stored prompts (gen_file.go).

const pinnedPrompt = "support/reply-system"

// pinV1 is a settings candidate that pins pinnedPrompt at version 1.
const pinV1 = `settings:{"prompt": {"name": "support/reply-system", "version": 1}}`

// putPrompt writes the next version of prompt name with text, with the admin key.
func putPrompt(t *testing.T, e *evaltest.Env, name, text string) {
	t.Helper()
	e.Put(t, core.KindPrompt, name, core.PromptSpec{Type: "text", Text: text})
}

// sawText counts the fake vendor's requests for model whose body holds text.
func sawText(t *testing.T, e *evaltest.Env, model, text string) int {
	t.Helper()
	n := 0
	for _, body := range requestsTo(t, e, model) {
		if strings.Contains(body, text) {
			n++
		}
	}
	return n
}

func TestSettingsCandidatePinsAnUnheldVersion(t *testing.T) {
	ctx := context.Background()
	e := judgeEnv(t, 3, core.Capabilities{JSONSchema: true}, judgeRules()...)
	putPrompt(t, e, pinnedPrompt, "PROMPT ONE")
	putPrompt(t, e, pinnedPrompt, "PROMPT TWO")
	e.Put(t, core.KindPromptLabels, pinnedPrompt, core.PromptLabelsSpec{Labels: map[string]int64{"production": 2}})
	snap, err := e.Srv.Parts.Registry.Snapshot(e.Srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Prompt(core.PromptRef{Name: pinnedPrompt, Version: 1}) != nil {
		t.Fatal("the snapshot holds v1, which no label, binding or newest marks: the test proves nothing")
	}

	run := e.Run(t, core.StartRun{Suite: "judged", Candidates: []string{pinV1}, Split: core.SplitAll})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 3 {
		t.Fatalf("%d results, want 3", len(results))
	}
	for _, r := range results {
		if r.Status != core.ResultOK || r.GenCallID == "" {
			t.Errorf("result %s: status %s %s, gen call %q; want ok", r.CaseID, r.Status, r.ErrorKind, r.GenCallID)
		}
	}
	e.Srv.Settle(t)
	rows, _, err := e.Srv.Store.ListCalls(ctx, e.Srv.Project, core.CallFilter{Run: run.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	gens, judges := 0, 0
	for _, c := range rows {
		switch c.Operation {
		case "support.reply":
			gens++
			if c.PromptName != pinnedPrompt || c.PromptVersion != 1 {
				t.Errorf("generation row %s: prompt %q v%d, want %s v1", c.ID, c.PromptName, c.PromptVersion, pinnedPrompt)
			}
		default:
			judges++
			if c.PromptName != "" {
				t.Errorf("judge row %s (%s): prompt %q v%d, want none", c.ID, c.Operation, c.PromptName, c.PromptVersion)
			}
		}
	}
	if gens != 3 || judges != 3 {
		t.Fatalf("%d generation rows and %d judge rows, want 3 and 3", gens, judges)
	}
	// The generation calls filled v1; the judge's calls, made on the run's context, filled nothing.
	if n := sawText(t, e, "small-1", "PROMPT ONE"); n != 3 {
		t.Errorf("%d of small-1's requests hold v1's text, want 3", n)
	}
	if n := sawText(t, e, "small-1", "PROMPT TWO"); n != 0 {
		t.Errorf("%d of small-1's requests hold v2's text, want none", n)
	}
	if n := sawText(t, e, "judge-1", "PROMPT"); n != 0 {
		t.Errorf("%d of the judge's requests hold a prompt version's text, want none", n)
	}

	// A version that does not exist fails every item with not_found, calling nothing.
	before := len(e.Fake.Requests())
	missing := e.Run(t, core.StartRun{Suite: "judged", Split: core.SplitAll,
		Candidates: []string{`settings:{"prompt": {"name": "support/reply-system", "version": 9}}`}})
	for _, r := range e.Results(t, missing.ID) {
		if r.Status != core.ResultError || r.ErrorKind != "not_found" {
			t.Errorf("v9 result %s: status %s %q, want error not_found", r.CaseID, r.Status, r.ErrorKind)
		}
	}
	if n := len(e.Fake.Requests()); n != before {
		t.Fatalf("the vendor saw %d more requests for a version that does not exist, want none", n-before)
	}
}

func TestSettingsCandidateHashFollowsThePromptText(t *testing.T) {
	e := smokeEnv(t, 2)
	putPrompt(t, e, "support/tone", "Be brief.")
	putPrompt(t, e, "support/tone", "Be warm.")
	e.Put(t, core.KindPromptLabels, "support/tone", core.PromptLabelsSpec{Labels: map[string]int64{"production": 1}})
	putPrompt(t, e, pinnedPrompt, "PROMPT ONE. {{> support/tone}}")
	putPrompt(t, e, pinnedPrompt, "PROMPT TWO.")
	pinned := core.StartRun{Suite: "smoke", Candidates: []string{pinV1}}

	first := doneRun(t, e, pinned)
	if cs := first.Summary.Candidates[0]; cs.Generated != 2 {
		t.Fatalf("first run: %+v, want 2 generated", cs)
	}
	if n := sawText(t, e, "small-1", "PROMPT ONE. Be brief."); n != 2 {
		t.Fatalf("%d requests hold v1 with the brief tone, want 2", n)
	}
	// The same text: the outputs are reused.
	again := doneRun(t, e, pinned)
	if cs := again.Summary.Candidates[0]; cs.Reused != 2 || cs.Generated != 0 {
		t.Fatalf("the same text again: %+v, want 2 reused", cs)
	}
	// v1 stays the same version, but the tone it includes moved: a new text, so a new config.
	e.Put(t, core.KindPromptLabels, "support/tone", core.PromptLabelsSpec{Labels: map[string]int64{"production": 2}})
	moved := doneRun(t, e, pinned)
	if cs := moved.Summary.Candidates[0]; cs.Reused != 0 || cs.Generated != 2 {
		t.Fatalf("after the include moved: %+v, want 2 generated and none reused", cs)
	}
	if n := sawText(t, e, "small-1", "PROMPT ONE. Be warm."); n != 2 {
		t.Fatalf("%d requests hold v1 with the warm tone, want 2", n)
	}
	firsts := resultsByCase(t, e, first.ID)
	for c, r := range resultsByCase(t, e, moved.ID) {
		if r.ConfigHash == "" || r.ConfigHash == firsts[c].ConfigHash {
			t.Errorf("result %s: config hash %q, want a new one (the first run's was %q)", c, r.ConfigHash, firsts[c].ConfigHash)
		}
	}
}

func TestFileCandidateRefusesPromptChange(t *testing.T) {
	e := fileEnv(t, evaltest.Cases(2))
	putPrompt(t, e, pinnedPrompt, "PROMPT ONE")
	e.Put(t, core.KindPromptLabels, pinnedPrompt, core.PromptLabelsSpec{Labels: map[string]int64{"production": 1}})
	op := doc(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	for _, tc := range []struct {
		doc  registryfile.Document
		want string
	}{
		{doc(t, core.KindPrompt, pinnedPrompt, core.PromptSpec{Type: "text", Text: "PROMPT CHANGED"}), "changes prompt " + pinnedPrompt},
		{doc(t, core.KindPrompt, "support/new", core.PromptSpec{Type: "text", Text: "PROMPT NEW"}), "changes prompt support/new"},
		{doc(t, core.KindPromptLabels, pinnedPrompt, core.PromptLabelsSpec{Labels: map[string]int64{"production": 1, "staging": 1}}),
			"changes prompt_labels " + pinnedPrompt},
	} {
		path := writeFile(t, op, tc.doc)
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "file " + path + " " + tc.want + "; a file candidate runs the stored prompts: save the version and pin it in a settings: candidate"
		status, msg := startError(t, e, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"},
			Files: map[string]string{path: string(text)}})
		if status != http.StatusBadRequest || msg != want {
			t.Errorf("start with %s %s: %d %q, want 400 %q", tc.doc.Kind, tc.doc.Name, status, msg, want)
		}
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil || len(runs) != 0 {
		t.Fatalf("%d runs written (%v), want none", len(runs), err)
	}

	// bobr export writes the stored prompts, which pass.
	docs, err := registryfile.Decode([]byte(e.Srv.MustCLI(t, "export")))
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[core.Kind]int{}
	for _, d := range docs {
		kinds[d.Kind]++
	}
	if kinds[core.KindPrompt] != 1 || kinds[core.KindPromptLabels] != 1 {
		t.Fatalf("bobr export holds %d prompt and %d prompt_labels documents, want 1 and 1", kinds[core.KindPrompt], kinds[core.KindPromptLabels])
	}
	path := writeFile(t, docs...)
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"}, Split: core.SplitAll,
		Files: map[string]string{path: string(text)}})
	if run.Status != core.RunDone || run.Summary == nil || run.Summary.Candidates[0].Passed != 2 {
		t.Fatalf("the exported file: status %s (%s), summary %+v; want done with 2 passed", run.Status, run.StopReason, run.Summary)
	}
}
