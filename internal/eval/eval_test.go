// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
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

func TestStartNotBuilt(t *testing.T) {
	s := New(Options{})
	if _, err := s.Start(context.Background(), core.Principal{}, core.StartRun{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Start: %v, want an error wrapping core.ErrNotFound", err)
	}
	if err := s.Stop(context.Background(), core.Principal{}, "demo", core.NewID()); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Stop: %v, want an error wrapping core.ErrNotFound", err)
	}
	if err := s.Resume(context.Background(), "demo", core.NewID()); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Resume: %v, want an error wrapping core.ErrNotFound", err)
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
