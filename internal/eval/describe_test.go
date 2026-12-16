// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestRunKeepsWhatRan: Start keeps on each candidate what it runs, resolved as its first call is, and the config hash
// it keeps is the one its results carry.
func TestRunKeepsWhatRan(t *testing.T) {
	e := smokeEnv(t, 2, fakevendor.Rule{Model: "large-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Model(t, "large-1", 1, 2, core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}})
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "model:large-1,thinking=medium"}})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	stable, large := run.Candidates[0].Ran, run.Candidates[1].Ran
	if stable == nil || stable.Source != core.RanGateway || stable.Operation != "support.reply" || stable.Variant != core.DefaultVariant ||
		stable.Model != "small-1" || stable.ModelVersion == 0 || !slices.Equal(stable.Vendors, []string{"fake-a"}) ||
		stable.ConfigHash == "" || stable.Error != "" {
		t.Fatalf("stable ran %+v", stable)
	}
	if large == nil || large.Model != "large-1" || large.Variant != core.DefaultVariant ||
		large.Thinking != core.ThinkingMedium || large.ThinkingSent != core.ThinkingHigh || large.ConfigHash == stable.ConfigHash {
		t.Fatalf("model:large-1,thinking=medium ran %+v, want large-1 on the stable variant, medium asked and high sent", large)
	}
	results := e.Results(t, run.ID)
	if len(results) != 4 {
		t.Fatalf("%d results, want 4", len(results))
	}
	for _, r := range results {
		want := stable.ConfigHash
		if r.Candidate != "stable" {
			want = large.ConfigHash
		}
		if r.ConfigHash != want {
			t.Errorf("result %s of %s: config hash %q, want the one ran keeps, %q", r.CaseID, r.Candidate, r.ConfigHash, want)
		}
	}
}

// TestRunKeepsThePinnedPrompt: a settings candidate that pins a prompt version keeps that prompt and version.
func TestRunKeepsThePinnedPrompt(t *testing.T) {
	e := smokeEnv(t, 1)
	putPrompt(t, e, pinnedPrompt, "PROMPT ONE")
	putPrompt(t, e, pinnedPrompt, "PROMPT TWO")
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{pinV1}})
	e.Wait(t, run.ID)
	ran := run.Candidates[0].Ran
	if ran == nil || ran.Prompt != pinnedPrompt || ran.PromptVersion != 1 || ran.PromptLabel != "" || ran.Error != "" {
		t.Fatalf("pinned prompt ran %+v, want %s v1", ran, pinnedPrompt)
	}
}

// TestRunKeepsWhatRanOtherKinds: a candidate that does not resolve still starts with the reason; recorded candidates
// keep where their answers come from.
func TestRunKeepsWhatRanOtherKinds(t *testing.T) {
	e := smokeEnv(t, 1)
	first := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable"}})

	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:nope", "recorded", "recorded:" + first.ID + "/stable"}})
	e.Wait(t, run.ID)
	nope, rec, recRun := run.Candidates[0].Ran, run.Candidates[1].Ran, run.Candidates[2].Ran
	if nope == nil || nope.Source != core.RanGateway || nope.Operation != "support.reply" || nope.Error == "" || nope.Model != "" {
		t.Errorf("variant:nope ran %+v, want gateway with an error and no model", nope)
	}
	if rec == nil || rec.Source != core.RanRecorded || rec.RecordedRun != "" || rec.Model != "" {
		t.Errorf("recorded ran %+v", rec)
	}
	if recRun == nil || recRun.Source != core.RanRecorded || recRun.RecordedRun != first.ID {
		t.Errorf("recorded:<run>/stable ran %+v, want recorded_run %s", recRun, first.ID)
	}
	stored, err := e.Srv.Store.GetEvalRun(t.Context(), e.Srv.Project, run.ID)
	if err != nil || stored.Candidates[0].Ran == nil || stored.Candidates[0].Ran.Error != nope.Error {
		t.Fatalf("the stored run's ran %+v %v, want the one Start answered", stored, err)
	}

	// A run started before ran was kept has none.
	var old core.Candidate
	if err := json.Unmarshal([]byte(`{"kind":"stable","raw":"stable"}`), &old); err != nil || old.Ran != nil {
		t.Errorf("a candidate with no ran decoded to %+v %v", old, err)
	}
}

// TestRunKeepsWhatRanFileAndRunner: a file: candidate keeps what its file's settings run, with the config hash its
// results carry, and a runner: candidate keeps its runner and model.
func TestRunKeepsWhatRanFileAndRunner(t *testing.T) {
	e := fileEnv(t, evaltest.Cases(2))
	path := writeFile(t, doc(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-2", "max_tokens": 300, "temperature": 0.2}}))
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := "file:" + path + "#support.reply"
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{raw}, Files: map[string]string{path: string(text)}})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	ran := run.Candidates[0].Ran
	if ran == nil || ran.Source != core.RanGateway || ran.Operation != "support.reply" || ran.Variant != core.DefaultVariant ||
		ran.Model != "small-2" || ran.MaxTokens != 300 || ran.Temperature == nil || *ran.Temperature != 0.2 ||
		!slices.Equal(ran.Vendors, []string{"fake-a"}) || ran.ConfigHash == "" || ran.Error != "" {
		t.Fatalf("%s ran %+v, want small-2 with the file's max tokens and temperature", raw, ran)
	}
	results := e.Results(t, run.ID)
	if len(results) != 2 {
		t.Fatalf("%d results, want 2", len(results))
	}
	for _, r := range results {
		if r.ConfigHash != ran.ConfigHash {
			t.Errorf("result %s: config hash %q, want the one ran keeps, %q", r.CaseID, r.ConfigHash, ran.ConfigHash)
		}
	}

	client := e.StartRun(t, core.StartRun{Suite: "support-quality", Candidates: []string{"runner:claude/haiku"}, Executor: core.ExecutorClient})
	if r := client.Candidates[0].Ran; r == nil || r.Source != core.RanRunner || r.Runner != "claude" || r.Model != "haiku" || r.ConfigHash != "" {
		t.Errorf("runner:claude/haiku ran %+v, want runner claude and model haiku", r)
	}
}

// TestRunKeepsTheVariantThatRan: on an operation with variants, a variant: candidate keeps its own variant and
// settings, and a model: candidate keeps the live stable variant it runs on with its own max tokens winning. A
// pinned prompt and a settings file keep what they bind, and each side's results carry the config hash ran keeps.
func TestRunKeepsTheVariantThatRan(t *testing.T) {
	e := smokeEnv(t, 2)
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-1"},
		"variants": []map[string]any{
			{"name": "control", "weight": 90, "settings": map[string]any{"max_tokens": 200}},
			{"name": "concise", "weight": 10, "settings": map[string]any{"max_tokens": 100, "temperature": 0.3}},
		}})
	putPrompt(t, e, pinnedPrompt, "PROMPT ONE")
	path := filepath.Join(t.TempDir(), "settings.json")
	run := e.Run(t, core.StartRun{Suite: "smoke",
		Candidates: []string{"variant:concise", "model:small-1,max_tokens=50", pinV1, "settings:" + path},
		Files:      map[string]string{path: `{"max_tokens": 123}`}})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	concise, model, pinned, file := run.Candidates[0].Ran, run.Candidates[1].Ran, run.Candidates[2].Ran, run.Candidates[3].Ran
	if concise == nil || concise.Variant != "concise" || concise.MaxTokens != 100 || concise.Temperature == nil || *concise.Temperature != 0.3 {
		t.Errorf("variant:concise ran %+v, want variant concise with its max tokens and temperature", concise)
	}
	if model == nil || model.Variant != "control" || model.MaxTokens != 50 || model.Temperature != nil {
		t.Errorf("model:small-1,max_tokens=50 ran %+v, want the stable variant control with max tokens 50", model)
	}
	if pinned == nil || pinned.Variant != "control" || pinned.Prompt != pinnedPrompt || pinned.PromptVersion != 1 {
		t.Errorf("%s ran %+v, want the stable variant with %s v1", pinV1, pinned, pinnedPrompt)
	}
	if file == nil || file.Variant != "control" || file.MaxTokens != 123 || file.Error != "" {
		t.Errorf("settings:<file> ran %+v, want the file's max tokens 123 on the stable variant", file)
	}
	byRaw := map[string]string{}
	for _, c := range run.Candidates {
		if c.Ran == nil || c.Ran.ConfigHash == "" {
			t.Fatalf("candidate %s ran %+v, want a config hash", c.Raw, c.Ran)
		}
		byRaw[c.Raw] = c.Ran.ConfigHash
	}
	if len(slices.Compact(slices.Sorted(maps.Values(byRaw)))) != len(byRaw) {
		t.Errorf("config hashes %v, want one per side", byRaw)
	}
	results := e.Results(t, run.ID)
	if len(results) != 8 {
		t.Fatalf("%d results, want 8", len(results))
	}
	for _, r := range results {
		if r.ConfigHash != byRaw[r.Candidate] {
			t.Errorf("result %s of %s: config hash %q, want the one ran keeps, %q", r.CaseID, r.Candidate, r.ConfigHash, byRaw[r.Candidate])
		}
	}
}

// TestDescribeLeavesTheCandidatesAsTheyRun: keeping what ran changes nothing else on a candidate: a file: candidate
// stays a file candidate with no override, a stable one gets none, and a start check still refuses a request.
func TestDescribeLeavesTheCandidatesAsTheyRun(t *testing.T) {
	e := fileEnv(t, evaltest.Cases(1))
	path := writeFile(t, doc(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-2"}}))
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := "file:" + path + "#support.reply"
	run := e.StartRun(t, core.StartRun{Suite: "support-quality", Candidates: []string{"stable", raw}, Files: map[string]string{path: string(text)}})
	e.Wait(t, run.ID)
	stored, err := e.Srv.Store.GetEvalRun(t.Context(), e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, cands := range [][]core.Candidate{run.Candidates, stored.Candidates} {
		st, fc := cands[0], cands[1]
		if st.Kind != core.CandidateStable || st.Override != nil {
			t.Errorf("stable candidate %+v, want kind stable with no override", st)
		}
		if fc.Kind != core.CandidateFile || fc.File != path || fc.Operation != "support.reply" || fc.Override != nil || fc.Raw != raw {
			t.Errorf("file candidate %+v, want kind file with its file and operation and no override", fc)
		}
	}

	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs",
		`{"suite": "support-quality", "candidates": ["settings:missing.json"]}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "did not send") {
		t.Fatalf("a settings file the request did not send: %d %s, want 400", resp.StatusCode, body)
	}
}

// TestRescoreKeepsWhatTheParentRan: a rescore scores its parent's answers, so each candidate keeps what the parent
// ran, even after the variant moved to another model and prompt version, and with no error once the variant is gone.
// A parent that recorded nothing gives the answers recorded in it, with no model.
func TestRescoreKeepsWhatTheParentRan(t *testing.T) {
	e := smokeEnv(t, 2, fakevendor.Rule{Model: "large-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Model(t, "large-1", 1, 2, core.Capabilities{})
	putPrompt(t, e, pinnedPrompt, "PROMPT ONE")
	putPrompt(t, e, pinnedPrompt, "PROMPT TWO")
	variant := func(settings map[string]any) {
		op := map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}}
		if settings != nil {
			op["variants"] = []map[string]any{{"name": "control", "weight": 90}, {"name": "concise", "weight": 10, "settings": settings}}
		}
		e.Put(t, core.KindOperation, "support.reply", op)
	}
	variant(map[string]any{"model": "small-1", "prompt": map[string]any{"name": pinnedPrompt, "version": 1}})
	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:concise"}})
	was := parent.Candidates[0].Ran
	if was == nil || was.Model != "small-1" || was.PromptVersion != 1 || was.ConfigHash == "" || was.Error != "" {
		t.Fatalf("the parent's ran %+v, want small-1 with prompt v1", was)
	}
	rescore := func(id string) *core.EvalRun {
		t.Helper()
		resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+id+"/rescore", "")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("rescore %s: %d %s", id, resp.StatusCode, body)
		}
		var run core.EvalRun
		if err := json.Unmarshal(body, &run); err != nil {
			t.Fatal(err)
		}
		e.Wait(t, run.ID)
		return &run
	}

	variant(map[string]any{"model": "large-1", "prompt": map[string]any{"name": pinnedPrompt, "version": 2}})
	moved := rescore(parent.ID)
	variant(nil)
	gone := rescore(parent.ID)
	for name, run := range map[string]*core.EvalRun{"variant moved": moved, "variant gone": gone} {
		ran := run.Candidates[0].Ran
		if ran == nil || ran.Model != "small-1" || ran.ModelVersion != was.ModelVersion || ran.Prompt != pinnedPrompt ||
			ran.PromptVersion != 1 || ran.ConfigHash != was.ConfigHash || ran.Error != "" || ran.Source != core.RanGateway {
			t.Errorf("%s: the rescore's ran %+v, want the parent's %+v", name, ran, was)
		}
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: get %d %s", name, resp.StatusCode, body)
		}
		var d core.EvalRunDetail
		if err := json.Unmarshal(body, &d); err != nil {
			t.Fatal(err)
		}
		if d.Tested == nil || len(d.Tested.Sides) != 1 || d.Tested.Sides[0].Ran == nil || d.Tested.Sides[0].Ran.ConfigHash != was.ConfigHash ||
			d.Tested.Sides[0].Ran.Model != "small-1" {
			t.Errorf("%s: tested %+v, want the side to say the parent's small-1", name, d.Tested)
		}
	}

	// A parent from before runs kept what ran: the rescore says its answers are the ones recorded in it.
	if _, err := e.Srv.Store.Pool().Exec(t.Context(), `UPDATE eval_runs SET candidates =
		(SELECT jsonb_agg(c - 'ran' ORDER BY n) FROM jsonb_array_elements(candidates) WITH ORDINALITY AS x(c, n)) WHERE id = $1`,
		parent.ID); err != nil {
		t.Fatal(err)
	}
	old := rescore(parent.ID).Candidates[0].Ran
	if old == nil || old.Source != core.RanRecorded || old.RecordedRun != parent.ID || old.Model != "" || old.ConfigHash != "" || old.Error != "" {
		t.Errorf("a rescore of a parent that recorded nothing: ran %+v, want the answers recorded in %s and no model", old, parent.ID)
	}
}
