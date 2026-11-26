// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// smRun is the run id of the summary tests.
const smRun = "00000000-0000-0000-0000-000000000009"

func smf(v float64) *float64 { return &v }

// smScored is one scored dev result of a case, candidate and repeat.
func smScored(caseID, cand string, rep int, score float64) core.EvalResult {
	return core.EvalResult{ID: core.ResultID(smRun, caseID, cand, rep), RunID: smRun, CaseID: caseID, Candidate: cand,
		Repeat: rep, Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored, Score: smf(score)}
}

// smExec is a finished run of the candidates (item_pass 0.5) holding the results.
func smExec(cands []string, baseline string, repeats int, results ...core.EvalResult) *Exec {
	run := &core.EvalRun{ID: smRun, Repeats: repeats, Baseline: baseline,
		Specs: core.RunSpecs{Suite: &core.SuiteSpec{ItemPass: 0.5}}}
	for _, c := range cands {
		run.Candidates = append(run.Candidates, core.Candidate{Raw: c})
	}
	x := &Exec{Run: run}
	for _, r := range results {
		x.finished = append(x.finished, Outcome{Result: r})
	}
	return x
}

// smSeed is the run seed by its rule: the first 8 bytes of sha256 of the run id, big-endian.
func smSeed() uint64 {
	sum := sha256.Sum256([]byte(smRun))
	return binary.BigEndian.Uint64(sum[:8])
}

func smNear(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-4 }

func smEq(got *float64, want float64) bool { return got != nil && *got == want }

func TestRunSeed(t *testing.T) {
	if got := runSeed(smRun); got != smSeed() {
		t.Fatalf("runSeed = %d, want %d", got, smSeed())
	}
}

func TestSummaryWilsonWhenBinary(t *testing.T) {
	var results []core.EvalResult
	for i, id := range []string{"c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10"} {
		score := 1.0
		if i >= 7 {
			score = 0
		}
		results = append(results, smScored(id, "stable", 0, score))
	}
	cs := summarize(smExec([]string{"stable"}, "", 1, results...)).Candidates[0]
	lo, hi := stats.Wilson(7, 10)
	if !smNear(cs.Score, 0.7) || cs.Interval != "wilson" || !smEq(cs.Low, lo) || !smEq(cs.High, hi) {
		t.Fatalf("score %v [%v, %v] by %q, want 0.7 [%v, %v] by wilson", cs.Score, cs.Low, cs.High, cs.Interval, lo, hi)
	}
	if !smEq(cs.Noise, 0) {
		t.Fatalf("noise %v with one repeat, want 0", cs.Noise)
	}
}

func TestSummaryBootstrapWhenFractional(t *testing.T) {
	scores := []float64{0.5, 0.75, 1, 0.25}
	var results []core.EvalResult
	for i, s := range scores {
		results = append(results, smScored("c0"+string(rune('1'+i)), "stable", 0, s))
	}
	cs := summarize(smExec([]string{"stable"}, "", 1, results...)).Candidates[0]
	lo, hi := stats.Bootstrap(scores, 2000, smSeed())
	if !smNear(cs.Score, 0.625) || cs.Interval != "bootstrap" || !smEq(cs.Low, lo) || !smEq(cs.High, hi) {
		t.Fatalf("score %v [%v, %v] by %q, want 0.625 [%v, %v] by bootstrap", cs.Score, cs.Low, cs.High, cs.Interval, lo, hi)
	}
}

func TestSummaryRepeatsAndNoise(t *testing.T) {
	x := smExec([]string{"stable"}, "", 3,
		smScored("a", "stable", 0, 1), smScored("a", "stable", 1, 1), smScored("a", "stable", 2, 0),
		smScored("b", "stable", 0, 1), smScored("b", "stable", 1, 1), smScored("b", "stable", 2, 1))
	cs := summarize(x).Candidates[0]
	if !smNear(cs.Score, (2.0/3+1)/2) || !smNear(cs.Noise, 0.2357) {
		t.Fatalf("score %v noise %v, want 0.8333 and 0.2357", cs.Score, cs.Noise)
	}
	lo, hi := stats.Bootstrap([]float64{2.0 / 3, 1}, 2000, smSeed())
	if cs.Interval != "bootstrap" || !smEq(cs.Low, lo) || !smEq(cs.High, hi) {
		t.Fatalf("interval [%v, %v] by %q, want [%v, %v] by bootstrap over the case scores", cs.Low, cs.High, cs.Interval, lo, hi)
	}
	if cs.Scored != 6 || cs.Passed != 5 || cs.N != 6 {
		t.Fatalf("counts %+v, want 6 scored items of which 5 pass", cs)
	}
}

func TestSummaryErrorsExcluded(t *testing.T) {
	graderError := core.EvalResult{ID: core.ResultID(smRun, "c05", "stable", 0), CaseID: "c05", Candidate: "stable",
		Split: core.SplitDev, Status: core.ResultOK, State: core.StateGraderError}
	genError := core.EvalResult{ID: core.ResultID(smRun, "c06", "stable", 0), CaseID: "c06", Candidate: "stable",
		Split: core.SplitDev, Status: core.ResultError, ErrorKind: "timeout"}
	x := smExec([]string{"stable"}, "", 1, smScored("c01", "stable", 0, 1), smScored("c02", "stable", 0, 1),
		smScored("c03", "stable", 0, 0), smScored("c04", "stable", 0, 1), graderError, genError)
	cs := summarize(x).Candidates[0]
	lo, hi := stats.Wilson(3, 4)
	if !smEq(cs.Score, 0.75) || !smEq(cs.Low, lo) || !smEq(cs.High, hi) || cs.Interval != "wilson" {
		t.Fatalf("score %v [%v, %v], want 0.75 by wilson over the 4 scored items", cs.Score, cs.Low, cs.High)
	}
	if cs.N != 6 || cs.Scored != 4 || cs.GraderErrors != 1 || cs.Errors != 1 || cs.Passed != 3 {
		t.Fatalf("counts %+v, want 6 items, 4 scored, 1 grader error, 1 error", cs)
	}

	cs = summarize(smExec([]string{"stable"}, "", 1, graderError, genError)).Candidates[0]
	if cs.Score != nil || cs.Low != nil || cs.High != nil || cs.Interval != "" {
		t.Fatalf("no scored item: score %v [%v, %v] by %q, want none", cs.Score, cs.Low, cs.High, cs.Interval)
	}
	b, err := json.Marshal(cs)
	if err != nil || !strings.Contains(string(b), `"score":null,"low":null,"high":null`) {
		t.Fatalf("no scored item answers %s, want score, low and high null", b)
	}
}

// pdResults: the baseline passes c1 to c6, the candidate fails c2 to c5 (c4 held out), and both score c7 0.5.
func pdResults(base, cand string) []core.EvalResult {
	var out []core.EvalResult
	for _, id := range []string{"c1", "c2", "c3", "c4", "c5", "c6", "c7"} {
		b, c := 1.0, 1.0
		switch id {
		case "c2", "c3", "c4", "c5":
			c = 0
		case "c7":
			b, c = 0.5, 0.5
		}
		rb, rc := smScored(id, base, 0, b), smScored(id, cand, 0, c)
		if id == "c4" {
			rb.Split, rc.Split = core.SplitHoldout, core.SplitHoldout
		}
		out = append(out, rb, rc)
	}
	return out
}

func TestPairedDiff(t *testing.T) {
	x := smExec([]string{"variant:default", "model:small-2"}, "variant:default", 1, pdResults("variant:default", "model:small-2")...)
	sum := summarize(x)
	if len(sum.Diffs) != 1 {
		t.Fatalf("%d diffs, want 1", len(sum.Diffs))
	}
	d := sum.Diffs[0]
	diffs := []float64{0, -1, -1, -1, -1, 0, 0}
	lo, hi := stats.Bootstrap(diffs, 2000, smSeed())
	if d.Candidate != "model:small-2" || d.Baseline != "variant:default" || d.N != 7 || !smNear(d.Diff, -4.0/7) {
		t.Fatalf("diff %+v, want model:small-2 vs variant:default, -4/7 on 7 cases", d)
	}
	if !smEq(d.Low, lo) || !smEq(d.High, hi) || *d.High >= 0 {
		t.Fatalf("interval [%v, %v], want [%v, %v] with high below 0", *d.Low, *d.High, lo, hi)
	}
	want := []core.Flip{{CaseID: "c2", Split: core.SplitDev, Passes: "variant:default"},
		{CaseID: "c3", Split: core.SplitDev, Passes: "variant:default"}, {CaseID: "c5", Split: core.SplitDev, Passes: "variant:default"}}
	if len(d.Flips) != len(want) || d.HoldoutFlips != 1 {
		t.Fatalf("flips %+v and %d held out, want %+v and 1", d.Flips, d.HoldoutFlips, want)
	}
	for i := range want {
		if d.Flips[i] != want[i] {
			t.Fatalf("flip %d is %+v, want %+v", i, d.Flips[i], want[i])
		}
	}
	b, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"c4"`) {
		t.Fatalf("the summary names held-out case c4: %s", b)
	}
}

func TestPairedDiffBaseline(t *testing.T) {
	// A baseline set: each other candidate against it, in run order.
	var results []core.EvalResult
	for _, c := range []string{"a", "b", "c"} {
		results = append(results, smScored("c1", c, 0, 1), smScored("c2", c, 0, 0))
	}
	sum := summarize(smExec([]string{"a", "b", "c"}, "b", 1, results...))
	if len(sum.Diffs) != 2 || sum.Diffs[0].Candidate != "a" || sum.Diffs[0].Baseline != "b" ||
		sum.Diffs[1].Candidate != "c" || sum.Diffs[1].Baseline != "b" {
		t.Fatalf("diffs %+v, want a vs b and c vs b", sum.Diffs)
	}
	if d := sum.Diffs[0]; d.N != 2 || !smEq(d.Diff, 0) || !smEq(d.Low, 0) || !smEq(d.High, 0) || len(d.Flips) != 0 {
		t.Fatalf("a vs b: %+v, want 0 [0, 0] on 2 cases and no flip", d)
	}

	// No baseline: against the first candidate. A case only one side scored is not paired.
	graderError := core.EvalResult{CaseID: "c2", Candidate: "b", Split: core.SplitDev, Status: core.ResultOK, State: core.StateGraderError}
	sum = summarize(smExec([]string{"a", "b"}, "", 1, smScored("c1", "a", 0, 1), smScored("c2", "a", 0, 0),
		smScored("c1", "b", 0, 0), graderError))
	if len(sum.Diffs) != 1 || sum.Diffs[0].Candidate != "b" || sum.Diffs[0].Baseline != "a" {
		t.Fatalf("diffs %+v, want b vs a", sum.Diffs)
	}
	if d := sum.Diffs[0]; d.N != 1 || !smEq(d.Diff, -1) || len(d.Flips) != 1 || d.Flips[0].CaseID != "c1" || d.Flips[0].Passes != "a" {
		t.Fatalf("b vs a: %+v, want -1 on c1 only, a passing", d)
	}

	// One candidate: no diff.
	if sum := summarize(smExec([]string{"a"}, "", 1, smScored("c1", "a", 0, 1))); sum.Diffs != nil || sum.CodeDiffs != nil {
		t.Fatalf("one candidate has diffs %+v and code diffs %+v", sum.Diffs, sum.CodeDiffs)
	}
}

func TestSummaryCodeScore(t *testing.T) {
	results := pdResults("variant:default", "model:small-2")
	for i := range results {
		results[i].CodeScore = smf(1)
	}
	sum := summarize(smExec([]string{"variant:default", "model:small-2"}, "variant:default", 1, results...))
	lo, hi := stats.Wilson(7, 7)
	for _, cs := range sum.Candidates {
		if cs.CodeScored != 7 || !smEq(cs.CodeScore, 1) || !smEq(cs.CodeLow, lo) || !smEq(cs.CodeHigh, hi) {
			t.Fatalf("%s: code score %v [%v, %v] of %d, want 1 [%v, %v] of 7", cs.Candidate, cs.CodeScore, cs.CodeLow, cs.CodeHigh, cs.CodeScored, lo, hi)
		}
	}
	if len(sum.CodeDiffs) != 1 {
		t.Fatalf("%d code diffs, want 1", len(sum.CodeDiffs))
	}
	if d := sum.CodeDiffs[0]; d.Candidate != "model:small-2" || d.N != 7 || !smEq(d.Diff, 0) || !smEq(d.Low, 0) || !smEq(d.High, 0) ||
		len(d.Flips) != 0 || d.HoldoutFlips != 0 {
		t.Fatalf("code diff %+v, want 0 [0, 0] on 7 cases and no flip", d)
	}
	if len(sum.Diffs) != 1 || !smNear(sum.Diffs[0].Diff, -4.0/7) {
		t.Fatalf("diffs %+v, want the item scores' regression", sum.Diffs)
	}

	sum = summarize(smExec([]string{"variant:default", "model:small-2"}, "variant:default", 1, pdResults("variant:default", "model:small-2")...))
	for _, cs := range sum.Candidates {
		if cs.CodeScore != nil || cs.CodeLow != nil || cs.CodeHigh != nil || cs.CodeScored != 0 {
			t.Fatalf("%s: code score %v with no code scorer", cs.Candidate, cs.CodeScore)
		}
	}
	if sum.CodeDiffs != nil {
		t.Fatalf("code diffs %+v with no code scorer", sum.CodeDiffs)
	}
}

// candidateInterval answers Wilson's interval for binary case scores, else the bootstrap's, and nothing for none.
func TestCandidateInterval(t *testing.T) {
	lo, hi, ok := candidateInterval([]float64{1, 1, 0, 1}, 5)
	if wl, wh := stats.Wilson(3, 4); !ok || lo != wl || hi != wh {
		t.Fatalf("binary: [%v, %v] %v, want Wilson's [%v, %v]", lo, hi, ok, wl, wh)
	}
	lo, hi, ok = candidateInterval([]float64{0.5, 1}, 5)
	if bl, bh := stats.Bootstrap([]float64{0.5, 1}, 2000, 5); !ok || lo != bl || hi != bh {
		t.Fatalf("fractional: [%v, %v] %v, want the bootstrap's [%v, %v]", lo, hi, ok, bl, bh)
	}
	if _, _, ok := candidateInterval(nil, 5); ok {
		t.Fatal("no case scores answered an interval")
	}
}
