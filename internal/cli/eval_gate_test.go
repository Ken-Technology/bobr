// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// heldOut matches the ids of the held-out cases of gateEnv's dataset: c09, c25, c27, c28, c32 and c40.
var heldOut = regexp.MustCompile(`\bc(09|25|27|28|32|40)\b`)

// gateEnv is evaltest's env with model small-2, which answers BAD reply on [q09], [q25], [q27] and [q28]
// and GOOD reply otherwise, as small-1 always does; dataset gold of 40 cases (6 held out); variant
// concise of support.reply on the same model; and suite support-quality, a required regex ^GOOD with
// the gate {min_n: 6, min: 0.5}.
func gateEnv(t *testing.T) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	var rules []fakevendor.Rule
	for _, q := range []string{"[q09]", "[q25]", "[q27]", "[q28]"} {
		rules = append(rules, fakevendor.Rule{Model: "small-2", Contains: q, Reply: fakevendor.Reply{Text: "BAD reply"}})
	}
	rules = append(rules, fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Rules(rules...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(40)...)
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"},
		"variants": []map[string]any{{"name": "default", "weight": 100}, {"name": "concise", "weight": 0}}})
	gateSuite(t, e, "support-quality", 6)
	return e
}

// gateSuite writes a suite on gold with a required regex ^GOOD and the gate {min_n, min: 0.5}.
func gateSuite(t *testing.T, e *evaltest.Env, name string, minN int) {
	t.Helper()
	e.Put(t, core.KindSuite, name, core.SuiteSpec{Operation: "support.reply", Dataset: "gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: minN, Min: new(0.5)}})
}

// gateCLI runs bobr eval gate with args and fails when the exit code is not want or the output names a
// held-out case.
func gateCLI(t *testing.T, e *evaltest.Env, want int, args ...string) string {
	t.Helper()
	out, errOut, code := e.Srv.CLI(t, append([]string{"eval", "gate"}, args...)...)
	if code != want {
		t.Fatalf("bobr eval gate %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, want, out, errOut)
	}
	if heldOut.MatchString(out + errOut) {
		t.Errorf("the output names a held-out case:\n%s%s", out, errOut)
	}
	return out
}

func TestEvalGateRegression(t *testing.T) {
	e := gateEnv(t)
	out := gateCLI(t, e, cli.ExitCheckFailed, "--suite", "support-quality", "--candidate", "model:small-2", "--baseline", "variant:default")
	for _, want := range []string{"regression", "suite support-quality", "split holdout", "n 6", "-0.667", "model:small-2", "variant:default",
		"next: bobr eval diff "} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want it to hold %q", out, want)
		}
	}
	if strings.Contains(out, "more cases would settle it") {
		t.Errorf("a regression needs no more cases: %q", out)
	}
}

func TestEvalGatePass(t *testing.T) {
	e := gateEnv(t)
	out := gateCLI(t, e, cli.ExitOK, "--suite", "support-quality", "--candidate", "variant:concise")
	for _, want := range []string{"pass", "stable", "variant:concise", "diff 0.000 [0.000, 0.000]"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want it to hold %q", out, want)
		}
	}
}

func TestEvalGateUndecided(t *testing.T) {
	e := gateEnv(t)
	gateSuite(t, e, "support-quality-20", 20)
	out := gateCLI(t, e, cli.ExitUndecided, "--suite", "support-quality-20", "--candidate", "variant:concise")
	for _, want := range []string{"undecided", "6 cases scored by both sides, fewer than min_n 20", "about 14 more cases would settle it"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want it to hold %q", out, want)
		}
	}
}

func TestEvalGateMarkdown(t *testing.T) {
	e := gateEnv(t)
	out := gateCLI(t, e, cli.ExitCheckFailed, "--suite", "support-quality", "--candidate", "model:small-2", "--baseline", "variant:default",
		"--format", "markdown")
	if !strings.Contains(out, "bobr eval gate: regression") {
		t.Errorf("markdown %q, want the heading with the answer", out)
	}
	row := false
	for _, line := range strings.Split(out, "\n") {
		row = row || (strings.HasPrefix(line, "| ") && strings.Contains(line, "model:small-2"))
	}
	if !row {
		t.Errorf("markdown %q, want a table row of model:small-2", out)
	}

	// A bad format, or no --suite, is a usage error before anything runs.
	_, _, code := e.Srv.CLI(t, "eval", "gate", "--suite", "support-quality", "--candidate", "stable", "--format", "html")
	if code != cli.ExitUsage {
		t.Errorf("--format html: exit %d, want %d", code, cli.ExitUsage)
	}
	if _, _, code = e.Srv.CLI(t, "eval", "gate", "--candidate", "stable"); code != cli.ExitUsage {
		t.Errorf("no --suite: exit %d, want %d", code, cli.ExitUsage)
	}
	if _, _, code = e.Srv.CLI(t, "eval", "gate", "--suite", "missing", "--candidate", "stable"); code != cli.ExitAPI {
		t.Errorf("a missing suite: exit %d, want %d", code, cli.ExitAPI)
	}
}

// gateAnswer is what bobr eval gate --json prints.
type gateAnswer struct {
	RunID    string   `json:"run_id"`
	Answer   string   `json:"answer"`
	Reasons  []string `json:"reasons"`
	NeedMore *int     `json:"need_more"`
	Split    string   `json:"split"`
	N        int      `json:"n"`
	Cand     struct {
		Name             string
		Score, Low, High *float64
	} `json:"candidate"`
	Base struct {
		Name             string
		Score, Low, High *float64
	} `json:"baseline"`
	Diff struct {
		Value, Low, High *float64
	} `json:"diff"`
}

func TestEvalGateJSON(t *testing.T) {
	e := gateEnv(t)
	out := gateCLI(t, e, cli.ExitCheckFailed, "--suite", "support-quality", "--candidate", "model:small-2", "--baseline", "variant:default", "--json")
	var a gateAnswer
	mustJSON(t, out, &a)
	switch {
	case a.Answer != core.GateRegression, a.NeedMore == nil || *a.NeedMore != 0, a.RunID == "", a.Split != core.SplitHoldout, a.N != 6, len(a.Reasons) == 0:
		t.Fatalf("--json printed %s", out)
	case a.Cand.Name != "model:small-2" || a.Cand.Score == nil || a.Base.Name != "variant:default" || a.Base.Score == nil || *a.Base.Score != 1:
		t.Fatalf("--json sides: %s", out)
	case a.Diff.Value == nil || *a.Diff.Value > -0.66 || *a.Diff.Value < -0.67 || a.Diff.Low == nil || a.Diff.High == nil:
		t.Fatalf("--json diff: %s", out)
	}
}

func TestEvalGateSampleFlag(t *testing.T) {
	e := gateEnv(t)
	out := gateCLI(t, e, cli.ExitUndecided, "--suite", "support-quality", "--candidate", "variant:concise", "--sample", "3", "--seed", "7", "--json")
	var a gateAnswer
	mustJSON(t, out, &a)
	run, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, a.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.SampleN != 3 || run.SampleSeed != 7 || run.Split != core.SplitHoldout || run.Baseline != "stable" {
		t.Fatalf("the run: sample %d seed %d split %s baseline %s, want 3, 7, holdout and stable", run.SampleN, run.SampleSeed, run.Split, run.Baseline)
	}
	if a.NeedMore == nil || *a.NeedMore != 3 {
		t.Errorf("3 cases against min_n 6: %s, want need_more 3", out)
	}

	// With no flag the suite's own sample and seed are used; --sample 0 runs the whole split.
	e.Put(t, core.KindSuite, "support-sampled", core.SuiteSpec{Operation: "support.reply", Dataset: "gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: 6, Min: new(0.5), Sample: 4, Seed: 9}})
	for _, tc := range []struct {
		flags  []string
		code   int
		sample int
		seed   int64
		name   string
	}{
		{nil, cli.ExitUndecided, 4, 9, "no flag"},
		{[]string{"--sample", "0"}, cli.ExitOK, 0, 9, "--sample 0"},
	} {
		args := append([]string{"--suite", "support-sampled", "--candidate", "variant:concise", "--json"}, tc.flags...)
		var a gateAnswer
		mustJSON(t, gateCLI(t, e, tc.code, args...), &a)
		run, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, a.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if run.SampleN != tc.sample || run.SampleSeed != tc.seed {
			t.Errorf("%s: the run's sample %d seed %d, want %d and %d", tc.name, run.SampleN, run.SampleSeed, tc.sample, tc.seed)
		}
	}
}
