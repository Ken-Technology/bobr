// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// getCall calls GetCall through the interface, as the executor's parts call the store.
//
//go:noinline
func getCall(st core.Store) { _, _ = st.GetCall(context.Background(), "demo", core.NewID()) }

// TestPanicError: only a call of a store method the client store does not have fails a client run as
// server-only; any other panic is the executor's own.
func TestPanicError(t *testing.T) {
	recovered := func(f func()) (err error) {
		defer func() {
			if v := recover(); v != nil {
				err = panicError(v)
			}
		}()
		f()
		return nil
	}
	if err := recovered(func() { getCall(&clientStore{}) }); !errors.Is(err, errServerOnly) {
		t.Errorf("a server-only store method: %v, want %v", err, errServerOnly)
	}
	var none []int
	if err := recovered(func() { none[len(none)]++ }); err == nil || errors.Is(err, errServerOnly) {
		t.Errorf("an index out of range: %v, want the executor's own panic", err)
	}
	var run *core.EvalRun
	if err := recovered(func() { run.ID = "x" }); err == nil || errors.Is(err, errServerOnly) {
		t.Errorf("a nil run: %v, want the executor's own panic", err)
	}
}

// TestFirstRunes: a client's stop reason is cut at its 500th rune in place, with no copy of the whole
// reason, which may be as long as the request body.
func TestFirstRunes(t *testing.T) {
	for _, c := range []struct {
		s    string
		n    int
		want string
	}{
		{"", 3, ""},
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
		{"héllo", 2, "hé"},
		{"日本語です", 4, "日本語で"},
		{"abc", 0, ""},
	} {
		if got := firstRunes(c.s, c.n); got != c.want {
			t.Errorf("firstRunes(%q, %d) = %q, want %q", c.s, c.n, got, c.want)
		}
	}
	long := strings.Repeat("é", 1<<20)
	if got := firstRunes(long, maxStopReason); got != strings.Repeat("é", maxStopReason) {
		t.Fatalf("a long reason cut to %d bytes, want %d runes", len(got), maxStopReason)
	}
	if allocs := testing.AllocsPerRun(10, func() { _ = firstRunes(long, maxStopReason) }); allocs != 0 {
		t.Fatalf("cutting a 1 Mi rune reason allocated %v times, want none", allocs)
	}
}

// objectBackend answers the objects of objs, by kind then name, as the server does; any other is not found.
type objectBackend struct {
	ClientBackend
	objs map[core.Kind]map[string]string
}

func (b objectBackend) GetObject(_ context.Context, kind core.Kind, name string) (*core.Object, error) {
	spec, ok := b.objs[kind][name]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "%s %s not found", kind, name)
	}
	return &core.Object{Kind: kind, Name: name, Spec: json.RawMessage(spec)}, nil
}

// TestClientRunJudgeOnFamily: in a client run, a judge that names a family is built on the family's current
// model, as in a server run; a name that is neither a model nor a family is still a model that does not exist.
func TestClientRunJudgeOnFamily(t *testing.T) {
	b := objectBackend{objs: map[core.Kind]map[string]string{
		core.KindModel:  {"judge-2": `{"capabilities":{"json_schema":true}}`},
		core.KindFamily: {"judges": `{"catalog_family":"acme/judge","current":"judge-2"}`},
	}}
	for _, c := range []struct{ model, err string }{
		{"judges", ""},
		{"nothing", "scorer s: model nothing does not exist"},
	} {
		rj := core.RunJudge{Spec: core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: c.model}, Rubric: helpfulRubric}
		run := &core.EvalRun{ID: "run-1", Project: "demo", Executor: core.ExecutorClient, Specs: core.RunSpecs{Judges: map[string]core.RunJudge{"j": rj}}}
		cs := &clientStore{b: b, run: run}
		svc := New(Options{Store: cs, Registry: registry.New(cs, time.Hour, slog.New(slog.DiscardHandler))})
		sc, err := newJudgeScorer(&Exec{Run: run, Svc: svc}, core.ScorerSpec{Name: "s", Judge: "j"})
		switch {
		case c.err != "" && (err == nil || err.Error() != c.err):
			t.Errorf("a judge on %s: %v, want %s", c.model, err, c.err)
		case c.err == "" && err != nil:
			t.Errorf("a judge on %s: %v, want it built", c.model, err)
		case c.err == "":
			if js := sc.(*judgeScorer); len(js.members) != 1 || js.members[0] != (judgeModel{name: c.model, jsonMode: true}) {
				t.Errorf("a judge on %s asks %+v, want %s in JSON mode", c.model, js.members, c.model)
			}
		}
	}
}
