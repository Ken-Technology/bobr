// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keepRegistries puts every package registry back as it was when the test ends.
func keepRegistries(t *testing.T) {
	t.Helper()
	gens, scs, pairs, plans := maps.Clone(generators), maps.Clone(scorers), maps.Clone(pairScorers), maps.Clone(planners)
	rules, checks, hooks := slices.Clone(stopRules), slices.Clone(startChecks), slices.Clone(endHooks)
	ls, names, r := slices.Clone(loops), maps.Clone(loopNames), reuser
	t.Cleanup(func() {
		generators, scorers, pairScorers, planners = gens, scs, pairs, plans
		stopRules, startChecks, endHooks = rules, checks, hooks
		loops, loopNames, reuser = ls, names, r
	})
}

// panics answers the message f panicked with, or "" when it did not panic.
func panics(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

type fakeGenerator struct{}

func (fakeGenerator) ConfigHash(context.Context, *Exec, *Item) (string, error) { return "", nil }
func (fakeGenerator) Generate(context.Context, *Exec, *Item) (Generation, error) {
	return Generation{}, nil
}

type fakeReuser struct{}

func (fakeReuser) Output(context.Context, *Exec, *Item, string) (*core.EvalResult, error) {
	return nil, nil
}
func (fakeReuser) Verdict(context.Context, *Exec, core.VerdictKey) ([]core.Score, error) {
	return nil, nil
}

func TestJobsNameLoops(t *testing.T) {
	keepRegistries(t)
	var ran *Service
	RegisterLoop(Loop{Name: "test-sweep", Every: 3 * time.Second, PerProcess: true,
		Run: func(ctx context.Context, s *Service) error { ran = s; return nil }})
	s := New(Options{Owner: "test/1"})
	var found int
	for _, j := range s.Jobs() {
		if j.Name != "eval.test-sweep" {
			continue
		}
		found++
		if j.Every != 3*time.Second || !j.PerProcess {
			t.Errorf("job %s: Every %s, PerProcess %t; want 3s, true", j.Name, j.Every, j.PerProcess)
		}
		if err := j.Run(context.Background(), nil); err != nil {
			t.Fatalf("job %s: %v", j.Name, err)
		}
	}
	if found != 1 {
		t.Fatalf("Jobs has %d jobs named eval.test-sweep, want 1", found)
	}
	if ran != s {
		t.Fatal("the job did not call the loop with the service")
	}
}

func TestRegisterTwicePanics(t *testing.T) {
	keepRegistries(t)
	scorer := func(*Exec, core.ScorerSpec) (Scorer, error) { return nil, nil }
	loop := Loop{Name: "test-twice", Every: time.Second, Run: func(context.Context, *Service) error { return nil }}
	for _, tc := range []struct {
		name     string
		register func()
		want     string
	}{
		{"scorer type", func() { RegisterScorer("test-regex", scorer) }, `eval: scorer type "test-regex" registered twice`},
		{"generator kind", func() { RegisterGenerator("test-variant", fakeGenerator{}) }, `eval: candidate kind "test-variant" registered twice`},
		{"loop name", func() { RegisterLoop(loop) }, `eval: loop "test-twice" registered twice`},
	} {
		if msg := panics(tc.register); msg != "" {
			t.Fatalf("%s: the first registration panicked: %s", tc.name, msg)
		}
		if msg := panics(tc.register); msg != tc.want {
			t.Errorf("%s registered twice: panic %q, want %q", tc.name, msg, tc.want)
		}
	}
	for name, f := range map[string]func(){
		"an empty scorer type":       func() { RegisterScorer("", scorer) },
		"a nil generator":            func() { RegisterGenerator("test-nil", nil) },
		"a loop under one second":    func() { RegisterLoop(Loop{Name: "test-fast", Every: time.Millisecond, Run: loop.Run}) },
		"a loop with an empty name":  func() { RegisterLoop(Loop{Every: time.Second, Run: loop.Run}) },
		"a nil stop rule":            func() { RegisterStopRule(nil) },
		"an empty planner run kind":  func() { RegisterPlanner("", nil) },
		"an empty pair scorer type":  func() { RegisterPairScorer("", nil) },
		"a nil start check":          func() { RegisterStartCheck(nil) },
		"a nil end hook":             func() { RegisterEndHook(nil) },
		"a nil reuser":               func() { SetReuser(nil) },
		"a loop whose Run is nil":    func() { RegisterLoop(Loop{Name: "test-norun", Every: time.Second}) },
		"a scorer type with no name": func() { RegisterScorer("", nil) },
	} {
		if !strings.HasPrefix(panics(f), "eval: ") {
			t.Errorf("%s did not panic with an eval: message", name)
		}
	}
}

func TestStartNotBound(t *testing.T) {
	s := New(Options{})
	if _, err := s.Start(context.Background(), core.Principal{}, core.StartRun{}); !errors.Is(err, errNotBound) {
		t.Errorf("Start before Bind: %v, want %v", err, errNotBound)
	}
	if !strings.Contains(s.owner, "/") {
		t.Errorf("the default owner is %q, want <hostname>/<pid>", s.owner)
	}
	if s.API() != nil {
		t.Error("API is not nil before Bind")
	}
}

func TestExecReuser(t *testing.T) {
	keepRegistries(t)
	reuser = nil
	x := &Exec{Run: &core.EvalRun{}}
	if x.Reuser() != nil {
		t.Fatal("Reuser is not nil with none set")
	}
	SetReuser(fakeReuser{})
	if x.Reuser() != (fakeReuser{}) {
		t.Fatal("Reuser does not answer the set reuser")
	}
	x.Run.Fresh = true
	if x.Reuser() != nil {
		t.Fatal("Reuser is not nil for a fresh run")
	}
}

// TestRunJudgeOnFamily: a judge whose model is a family's name, which the start checks accept, is
// copied into the run with the family's version; a name that is neither is refused.
func TestRunJudgeOnFamily(t *testing.T) {
	st := refRegistry()
	st.objs[core.KindJudge]["on-family"] = `{"rubric":"helpful","kind":"classify","model":"swift"}`
	st.objs[core.KindJudge]["on-nothing"] = `{"rubric":"helpful","kind":"classify","model":"nope"}`
	s := New(Options{Store: st})
	rj, err := s.runJudge(context.Background(), "demo", "on-family")
	if err != nil {
		t.Fatalf("a judge on family swift: %v", err)
	}
	if v, ok := rj.ModelVersions["swift"]; !ok || v != 1 {
		t.Fatalf("model versions %v, want swift at the family's version 1", rj.ModelVersions)
	}
	_, err = s.runJudge(context.Background(), "demo", "on-nothing")
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "model nope does not exist") {
		t.Fatalf("a judge on nope: %v, want invalid: model nope does not exist", err)
	}
}

// TestPairStateKeepsOutputsOnlyToPair: an output is held in memory for the pairs only when the run has
// a baseline and its suite a pair scorer.
func TestPairStateKeepsOutputsOnlyToPair(t *testing.T) {
	regex := core.ScorerSpec{Name: "non-empty", Type: core.ScorerRegex, Pattern: `\S`}
	pairwise := core.ScorerSpec{Name: "cmp", Type: core.ScorerPairwise, Judge: "j"}
	for _, c := range []struct {
		name     string
		baseline string
		suite    *core.SuiteSpec
		want     bool
	}{
		{"a baseline and a pair scorer", "stable", &core.SuiteSpec{Scorers: []core.ScorerSpec{regex, pairwise}}, true},
		{"no baseline", "", &core.SuiteSpec{Scorers: []core.ScorerSpec{regex, pairwise}}, false},
		{"no pair scorer", "stable", &core.SuiteSpec{Scorers: []core.ScorerSpec{regex}}, false},
		{"no suite", "stable", nil, false},
	} {
		ps := newPairState(&core.EvalRun{Baseline: c.baseline, Specs: core.RunSpecs{Suite: c.suite}})
		ps.keep("r1", pairOutput{out: textOut("GOOD reply")})
		if _, kept := ps.memory["r1"]; kept != c.want {
			t.Errorf("%s: output kept %t, want %t", c.name, kept, c.want)
		}
	}
}

// deadlineStore records whether the context of each write of results or scores has a deadline; any
// other call panics.
type deadlineStore struct {
	core.Store
	mu        sync.Mutex
	deadlines map[string][]bool // by method
}

func (d *deadlineStore) saw(method string, ctx context.Context) {
	_, ok := ctx.Deadline()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.deadlines == nil {
		d.deadlines = map[string][]bool{}
	}
	d.deadlines[method] = append(d.deadlines[method], ok)
}

func (d *deadlineStore) PutResults(ctx context.Context, _ core.EvalKeys, results []core.EvalResult) (int, error) {
	d.saw("PutResults", ctx)
	return len(results), nil
}

func (d *deadlineStore) PutScores(ctx context.Context, _ core.EvalKeys, _ []core.Score) error {
	d.saw("PutScores", ctx)
	return nil
}

// onePair is a pair scorer that answers one score.
type onePair struct{}

func (onePair) ScorePair(context.Context, *Exec, *Item, *Item, *core.Response, *core.Response) (PairScored, error) {
	one := 1.0
	return PairScored{Scores: []core.Score{{Name: "cmp", Source: core.ScoreSourceJudge, State: core.StateScored, Value: &one}}}, nil
}

// TestItemWritesAreBounded: an item's result and its pair scores are written past a stop, but within
// finishWait, so a stuck database cannot hold the run.
func TestItemWritesAreBounded(t *testing.T) {
	keepRegistries(t)
	RegisterGenerator("test-bounded", fakeGenerator{})
	ctx := context.Background()
	st := &deadlineStore{}
	s := New(Options{Store: st, Log: slog.New(slog.DiscardHandler)})
	run := &core.EvalRun{ID: core.NewID(), Project: "demo", Baseline: "b", CreatedAt: time.Now(),
		Candidates: []core.Candidate{{Raw: "a", Kind: "test-bounded"}, {Raw: "b", Kind: "test-bounded"}}}
	x := &Exec{Run: run, Svc: s}
	ps := newPairState(run)
	for _, cand := range run.Candidates {
		it := &Item{ResultID: core.ResultID(run.ID, "c1", cand.Raw, 0), Case: core.Case{ID: "c1"}, Candidate: cand}
		d := s.runItem(ctx, x, it, nil, 30)
		if d.err != nil || d.o == nil {
			t.Fatalf("item %s: %+v", cand.Raw, d)
		}
		x.finished = append(x.finished, *d.o)
		ps.index[it.ResultID] = len(x.finished) - 1
		ps.memory[it.ResultID] = pairOutput{out: textOut("GOOD " + cand.Raw)}
	}
	if err := s.scorePairs(ctx, x, x.finished[0].Item, ps, []builtPair{{Spec: core.ScorerSpec{Name: "cmp"}, Scorer: onePair{}}}); err != nil {
		t.Fatal(err)
	}
	// fmt prints a map in key order.
	if got, want := fmt.Sprint(st.deadlines), "map[PutResults:[true true] PutScores:[true]]"; got != want {
		t.Fatalf("writes with a deadline: %s, want %s", got, want)
	}
}
