// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"encoding/json"
	"os"
	"slices"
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
