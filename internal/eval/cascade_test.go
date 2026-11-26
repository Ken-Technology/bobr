// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeType is the type of the cascade tests' plain code scorers.
const fakeType = "test-fake"

// fakeScorer answers a fixed state and value and counts its calls.
type fakeScorer struct {
	name  string
	state string // "" means scored
	value float64
	calls int
}

func (f *fakeScorer) Score(context.Context, *Exec, *Item, *core.Response) (Scored, error) {
	f.calls++
	state := f.state
	if state == "" {
		state = core.StateScored
	}
	sc := core.Score{Name: f.name, Source: core.ScoreSourceCode, State: state, Reason: "fixed"}
	if state == core.StateScored {
		v := f.value
		sc.Value = &v
	}
	return Scored{State: state, Value: f.value, Scores: []core.Score{sc}}, nil
}

// entry is one suite entry of a cascade test and what its fake scorer answers.
type entry struct {
	spec  core.ScorerSpec // Type "" means fakeType
	state string          // "" means scored
	value float64
}

func plain(name string, value float64) entry {
	return entry{spec: core.ScorerSpec{Name: name}, value: value}
}

func required(name string, value float64) entry {
	return entry{spec: core.ScorerSpec{Name: name, Required: true}, value: value}
}

func sufficient(name string, value float64) entry {
	return entry{spec: core.ScorerSpec{Name: name, Sufficient: true}, value: value}
}

func judge(name string, value float64) entry {
	return entry{spec: core.ScorerSpec{Name: name, Type: core.ScorerJudge, Judge: "j"}, value: value}
}

func (e entry) answers(state string) entry { e.state = state; return e }

func (e entry) weighs(w float64) entry { e.spec.Weight = w; return e }

// cascade registers the fake types, builds the entries and scores one item at item_pass pass (0 means
// 0.5). It answers the item's score and each entry's fake scorer.
func cascade(t *testing.T, pass float64, entries ...entry) (itemScore, []*fakeScorer) {
	t.Helper()
	notHere := func(*Exec, core.ScorerSpec) (Scorer, error) { return nil, errors.New("built by the test") }
	SwapScorer(t, fakeType, notHere)
	SwapScorer(t, core.ScorerJudge, notHere)
	var built []builtScorer
	var fakes []*fakeScorer
	for _, e := range entries {
		spec := e.spec
		if spec.Type == "" {
			spec.Type = fakeType
		}
		f := &fakeScorer{name: spec.Name, state: e.state, value: e.value}
		built = append(built, builtScorer{Spec: spec, Scorer: f})
		fakes = append(fakes, f)
	}
	res, err := scoreItem(context.Background(), testExec(pass), &Item{ResultID: "res-1"}, textOut("GOOD reply"), built)
	if err != nil {
		t.Fatal(err)
	}
	return res, fakes
}

// want checks the item's state, score and decided_by; score -1 means none.
func want(t *testing.T, res itemScore, state string, score float64, decidedBy string) {
	t.Helper()
	switch {
	case res.State != state || res.DecidedBy != decidedBy:
		t.Fatalf("state %s decided by %q, want %s by %q", res.State, res.DecidedBy, state, decidedBy)
	case score < 0 && res.Score != nil:
		t.Fatalf("score %v, want none", *res.Score)
	case score >= 0 && res.Score == nil:
		t.Fatalf("no score, want %v", score)
	case score >= 0 && *res.Score != score:
		t.Fatalf("score %v, want %v", *res.Score, score)
	}
}

// calls answers how many times each fake scorer ran.
func calls(fakes []*fakeScorer) []int {
	out := make([]int, len(fakes))
	for i, f := range fakes {
		out[i] = f.calls
	}
	return out
}

// recorded answers the names of the scores the item records, in order.
func recorded(res itemScore) []string {
	var out []string
	for _, s := range res.Scores {
		out = append(out, s.Name)
	}
	return out
}

func TestCascadeRequiredFailEndsAtZero(t *testing.T) {
	res, fakes := cascade(t, 0, required("gate", 0), plain("rest", 1))
	want(t, res, core.StateScored, 0, "gate")
	if got := calls(fakes); !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("calls %v, want the plain scorer never called", got)
	}
	// A pass is a value of at least item_pass.
	res, _ = cascade(t, 0.8, required("gate", 0.7), plain("rest", 1))
	want(t, res, core.StateScored, 0, "gate")
	res, _ = cascade(t, 0.8, required("gate", 0.8), plain("rest", 0.25))
	want(t, res, core.StateScored, 0.25, "rest")
}

func TestCascadeRequiredPassAddsNothing(t *testing.T) {
	res, _ := cascade(t, 0, required("gate", 1), plain("rest", 0.5))
	want(t, res, core.StateScored, 0.5, "rest")
	if got := recorded(res); !slices.Equal(got, []string{"gate", "rest"}) {
		t.Fatalf("recorded %v, want both scores", got)
	}
}

func TestCascadeSufficientPassEndsAtOne(t *testing.T) {
	res, fakes := cascade(t, 0, sufficient("enough", 1), plain("rest", 0))
	want(t, res, core.StateScored, 1, "enough")
	if got := calls(fakes); !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("calls %v, want the plain scorer never called", got)
	}
	// Required and sufficient: a pass ends at 1, a fail at 0.
	both := entry{spec: core.ScorerSpec{Name: "both", Required: true, Sufficient: true}, value: 1}
	res, _ = cascade(t, 0, both, plain("rest", 0))
	want(t, res, core.StateScored, 1, "both")
	both.value = 0
	res, _ = cascade(t, 0, both, plain("rest", 1))
	want(t, res, core.StateScored, 0, "both")
}

func TestCascadeSufficientFailFallsThrough(t *testing.T) {
	res, _ := cascade(t, 0, sufficient("enough", 0), plain("rest", 0.25))
	want(t, res, core.StateScored, 0.25, "rest")
	// decided_by is the last scorer that added to the mean, not the last that ran.
	res, _ = cascade(t, 0, plain("rest", 0.25), sufficient("enough", 0))
	want(t, res, core.StateScored, 0.25, "rest")
	if got := recorded(res); !slices.Equal(got, []string{"rest", "enough"}) {
		t.Fatalf("recorded %v, want both scores", got)
	}
}

func TestCascadeWeightedMean(t *testing.T) {
	res, _ := cascade(t, 0, plain("a", 1).weighs(3), plain("b", 0).weighs(1))
	want(t, res, core.StateScored, 0.75, "b")
	res, _ = cascade(t, 0, plain("a", 1), plain("b", 0))
	want(t, res, core.StateScored, 0.5, "b")
	res, _ = cascade(t, 0, plain("a", 1).weighs(1), plain("b", 0).weighs(3))
	want(t, res, core.StateScored, 0.25, "b")
}

func TestCascadeGraderErrorIsNeitherPassNorFail(t *testing.T) {
	for i, first := range []entry{plain("first", 0), required("first", 0), sufficient("first", 1)} {
		res, fakes := cascade(t, 0, first.answers(core.StateGraderError), plain("second", 1))
		want(t, res, core.StateGraderError, -1, "first")
		if got := calls(fakes); !slices.Equal(got, []int{1, 0}) {
			t.Fatalf("first entry %d: calls %v, want the second never called", i, got)
		}
		if got := recorded(res); !slices.Equal(got, []string{"first"}) {
			t.Fatalf("first entry %d: recorded %v, want the grader error's score", i, got)
		}
	}
	// After a passing check, a grader error still settles the item.
	res, _ := cascade(t, 0, required("gate", 1), plain("middle", 1).answers(core.StateGraderError), plain("last", 1))
	want(t, res, core.StateGraderError, -1, "middle")
}

func TestCascadeUnscored(t *testing.T) {
	for i, first := range []entry{plain("first", 0), required("first", 0), sufficient("first", 1)} {
		res, fakes := cascade(t, 0, first.answers(core.StateUnscored), plain("second", 1))
		want(t, res, core.StateUnscored, -1, "first")
		if got := calls(fakes); !slices.Equal(got, []int{1, 0}) {
			t.Fatalf("first entry %d: calls %v, want the second never called", i, got)
		}
	}
}

func TestCascadeOnlyChecks(t *testing.T) {
	res, _ := cascade(t, 0, required("gate", 1))
	want(t, res, core.StateScored, 1, "gate")
	res, _ = cascade(t, 0, sufficient("enough", 0))
	want(t, res, core.StateScored, 0, "enough")
	// decided_by is the last scorer that ran.
	res, _ = cascade(t, 0, sufficient("enough", 0), required("gate", 1))
	want(t, res, core.StateScored, 0, "gate")
	res, _ = cascade(t, 0, required("gate", 1), required("gate-2", 1))
	want(t, res, core.StateScored, 1, "gate-2")
}

func TestCascadeSkipsPairwise(t *testing.T) {
	pair := entry{spec: core.ScorerSpec{Name: "cmp", Type: core.ScorerPairwise, Judge: "j"}, value: 0}
	res, fakes := cascade(t, 0, plain("a", 1), pair, plain("b", 0))
	want(t, res, core.StateScored, 0.5, "b")
	if got := calls(fakes); !slices.Equal(got, []int{1, 0, 1}) {
		t.Fatalf("calls %v, want the pairwise entry never called", got)
	}
	if got := recorded(res); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("recorded %v, want a and b", got)
	}
	// A pairwise entry is not there: it never decides an item, nor the item with no scorer.
	res, _ = cascade(t, 0, pair.answers(core.StateGraderError), plain("a", 1))
	want(t, res, core.StateScored, 1, "a")
	res, fakes = cascade(t, 0, pair)
	want(t, res, core.StateUnscored, -1, "")
	if res.CodeScore != nil || len(res.Scores) != 0 || fakes[0].calls != 0 {
		t.Fatalf("code score %v, scores %+v, calls %d; want none", res.CodeScore, res.Scores, fakes[0].calls)
	}
	res, _ = cascade(t, 0)
	want(t, res, core.StateUnscored, -1, "")
}

func TestCascadeCodeScore(t *testing.T) {
	code := func(res itemScore, want float64) {
		t.Helper()
		if res.CodeScore == nil || *res.CodeScore != want {
			t.Fatalf("code score %v, want %v", res.CodeScore, want)
		}
	}
	res, fakes := cascade(t, 0, required("gate", 1), judge("helpful", 0))
	want(t, res, core.StateScored, 0, "helpful")
	code(res, 1)
	if got := calls(fakes); !slices.Equal(got, []int{1, 1}) {
		t.Fatalf("calls %v, want each scorer once", got)
	}

	res, _ = cascade(t, 0, required("gate", 1), judge("helpful", 0).answers(core.StateGraderError))
	want(t, res, core.StateGraderError, -1, "helpful")
	code(res, 1)

	res, fakes = cascade(t, 0, required("gate", 0), judge("helpful", 1))
	want(t, res, core.StateScored, 0, "gate")
	code(res, 0)
	if got := calls(fakes); !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("calls %v, want the judge never called", got)
	}

	res, _ = cascade(t, 0, judge("helpful", 1))
	want(t, res, core.StateScored, 1, "helpful")
	if res.CodeScore != nil {
		t.Fatalf("code score %v, want none: the suite has no code scorer", *res.CodeScore)
	}

	// Code scorers run first, and the full cascade reuses their answers: a judge before them that
	// settles the item does not stop them, and none runs twice.
	res, fakes = cascade(t, 0, judge("helpful", 0).answers(core.StateGraderError), plain("a", 1), sufficient("enough", 1), plain("b", 0))
	want(t, res, core.StateGraderError, -1, "helpful")
	code(res, 1)
	if got := calls(fakes); !slices.Equal(got, []int{1, 1, 1, 0}) {
		t.Fatalf("calls %v, want the code cascade up to its sufficient scorer and the judge, once each", got)
	}
	if got := recorded(res); !slices.Equal(got, []string{"helpful", "a", "enough"}) {
		t.Fatalf("recorded %v, want every score given, in suite order", got)
	}

	// The code score is nil when the code cascade settles unscored or as a grader error.
	res, _ = cascade(t, 0, plain("a", 1).answers(core.StateUnscored), judge("helpful", 1))
	want(t, res, core.StateUnscored, -1, "a")
	if res.CodeScore != nil {
		t.Fatalf("code score %v, want none", *res.CodeScore)
	}
	// A judge's answer never changes the code score.
	res, _ = cascade(t, 0, plain("a", 0.5), judge("helpful", 1).weighs(3))
	want(t, res, core.StateScored, 0.875, "helpful")
	code(res, 0.5)
}

func TestCascadeScorerError(t *testing.T) {
	SwapScorer(t, fakeType, func(*Exec, core.ScorerSpec) (Scorer, error) { return nil, nil })
	built := []builtScorer{{Spec: core.ScorerSpec{Name: "broken", Type: fakeType}, Scorer: failing{}}}
	_, err := scoreItem(context.Background(), testExec(0), &Item{ResultID: "res-1"}, textOut("x"), built)
	if err == nil || !strings.Contains(err.Error(), "result res-1: scorer broken") {
		t.Fatalf("error %v, want it to name the result and the scorer", err)
	}
	built[0].Scorer = &fakeScorer{name: "odd", state: "maybe"}
	_, err = scoreItem(context.Background(), testExec(0), &Item{ResultID: "res-1"}, textOut("x"), built)
	if err == nil || !strings.Contains(err.Error(), `answered the state "maybe"`) {
		t.Fatalf("error %v, want it to refuse the state", err)
	}
}

type failing struct{}

func (failing) Score(context.Context, *Exec, *Item, *core.Response) (Scored, error) {
	return Scored{}, errors.New("scorer down")
}
