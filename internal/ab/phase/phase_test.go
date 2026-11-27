// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package phase_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// writer writes registry objects of project demo through the server's store, marked as a state change.
type writer struct {
	t  *testing.T
	st core.Store
}

func (w writer) put(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// many writes puts in one transaction and returns their changes.
func (w writer) many(puts ...core.PutObject) []core.Change {
	w.t.Helper()
	_, changes, err := w.st.PutMany(ab.StateChange(context.Background()), puts)
	if err != nil {
		w.t.Fatalf("put many: %v", err)
	}
	if len(changes) != len(puts) {
		w.t.Fatalf("put many wrote %d changes, want %d", len(changes), len(puts))
	}
	return changes
}

func (w writer) one(kind core.Kind, name, spec string) core.Change {
	w.t.Helper()
	return w.many(w.put(kind, name, spec))[0]
}

func (w writer) phases(name string) []core.Phase {
	w.t.Helper()
	obj, err := w.st.GetObject(context.Background(), "demo", core.KindExperiment, name)
	if err != nil {
		w.t.Fatal(err)
	}
	var spec core.ExperimentSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		w.t.Fatal(err)
	}
	ps, err := phase.New(w.st).Phases(context.Background(), "demo", name, spec)
	if err != nil {
		w.t.Fatal(err)
	}
	return ps
}

// wantPhase checks one phase's number, start, change, weights and arms. end nil means the phase still runs.
func wantPhase(t *testing.T, p core.Phase, n int, start core.Change, end *time.Time, weights map[string]int, arms ...string) {
	t.Helper()
	if p.Number != n || !p.Start.Equal(start.CreatedAt) || p.ChangeID != start.ID || !reflect.DeepEqual(p.Weights, weights) ||
		!reflect.DeepEqual(p.Arms, arms) {
		t.Fatalf("phase %d = %+v; want start %s, change %d, weights %v, arms %v", n, p, start.CreatedAt, start.ID, weights, arms)
	}
	switch {
	case end == nil && p.End != nil:
		t.Fatalf("phase %d ends at %s, want it running", n, p.End)
	case end != nil && (p.End == nil || !p.End.Equal(*end)):
		t.Fatalf("phase %d ends at %v, want %s", n, p.End, end)
	}
}

const (
	draft   = `{"operation":"support.draft","primary":{"metric":"cost_per_call"}}`
	started = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running","started_at":"2026-11-24T10:00:00Z"}`
	stopped = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"stopped","started_at":"2026-11-24T10:00:00Z",` +
		`"ended_at":"2099-01-01T00:00:00Z","end_reason":"stopped by test"}`
)

// operation is support.draft (or another name's spec) with the variants given as JSON.
func operation(settings, variants string) string {
	return `{"group":"support","type":"chat","settings":` + settings + `,"variants":` + variants + `}`
}

func TestPhases(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	w := writer{t: t, st: srv.Parts.Store}
	w.one(core.KindModel, "small-2", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]}]}`)
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
		`[{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"max_tokens":256}}]`))

	w.one(core.KindExperiment, "draft-concise", draft)
	if ps := w.phases("draft-concise"); len(ps) != 0 {
		t.Fatalf("a draft has phases %+v", ps)
	}

	// The start: the operation at 90/10, then the experiment, in one transaction. Phase 1 starts at the experiment's change.
	start := w.many(
		w.put(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
			`[{"name":"default","weight":90},{"name":"concise","weight":10,"settings":{"max_tokens":256}}]`)),
		w.put(core.KindExperiment, "draft-concise", started),
	)[1]
	ps := w.phases("draft-concise")
	if len(ps) != 1 {
		t.Fatalf("after the start: %d phases, want 1", len(ps))
	}
	wantPhase(t, ps[0], 1, start, nil, map[string]int{"default": 90, "concise": 10}, "concise", "default")
	if len(ps[0].Variants) != 2 || ps[0].Variants[1].Settings.MaxTokens != 256 {
		t.Fatalf("phase 1 variants = %+v", ps[0].Variants)
	}

	// A variant added at weight 0 starts nothing.
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
		`[{"name":"default","weight":90},{"name":"concise","weight":10,"settings":{"max_tokens":256}},{"name":"extra","weight":0}]`))
	if ps := w.phases("draft-concise"); len(ps) != 1 {
		t.Fatalf("adding a variant at weight 0: %d phases, want 1", len(ps))
	}

	// A ramp starts phase 2 and ends phase 1 there.
	ramp := w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
		`[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":256}},{"name":"extra","weight":0}]`))
	ps = w.phases("draft-concise")
	if len(ps) != 2 {
		t.Fatalf("after the ramp: %d phases, want 2", len(ps))
	}
	w5050 := map[string]int{"default": 50, "concise": 50, "extra": 0}
	wantPhase(t, ps[0], 1, start, &ramp.CreatedAt, map[string]int{"default": 90, "concise": 10}, "concise", "default")
	wantPhase(t, ps[1], 2, ramp, nil, w5050, "concise", "default")

	// A model change on a live arm starts phase 3.
	model := w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
		`[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":256,"model":"small-2"}},{"name":"extra","weight":0}]`))
	ps = w.phases("draft-concise")
	if len(ps) != 3 {
		t.Fatalf("after the model change: %d phases, want 3", len(ps))
	}
	wantPhase(t, ps[1], 2, ramp, &model.CreatedAt, w5050, "concise", "default")
	wantPhase(t, ps[2], 3, model, nil, w5050, "concise", "default")
	if ps[2].Variants[1].Settings.Model != "small-2" {
		t.Fatalf("phase 3 variants = %+v", ps[2].Variants)
	}

	// A settings change on a drained variant, and the operation's eval_gate, which no call reads, start nothing.
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
		`[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":256,"model":"small-2"}},{"name":"extra","weight":0,"settings":{"max_tokens":9}}]`))
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1","eval_gate":"advisory"}`,
		`[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":256,"model":"small-2"}},{"name":"extra","weight":0,"settings":{"max_tokens":9}}]`))
	if ps := w.phases("draft-concise"); len(ps) != 3 {
		t.Fatalf("after changes that start nothing: %d phases, want 3", len(ps))
	}

	// The stop ends phase 3 at ended_at; an operation change after it starts nothing.
	w.one(core.KindExperiment, "draft-concise", stopped)
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`, `[{"name":"default","weight":100},{"name":"concise","weight":0}]`))
	ps = w.phases("draft-concise")
	endedAt := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	if len(ps) != 3 {
		t.Fatalf("after the stop: %d phases, want 3", len(ps))
	}
	wantPhase(t, ps[2], 3, model, &endedAt, w5050, "concise", "default")

	// An experiment written as concluded, never started through bobr, has no phases.
	w.one(core.KindExperiment, "old-test", `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"concluded",`+
		`"started_at":"2026-11-02T09:00:00Z","ended_at":"2026-11-09T09:00:00Z","end_reason":"concluded","shipped":"concise"}`)
	if ps := w.phases("old-test"); len(ps) != 0 {
		t.Fatalf("a concluded experiment with no start has phases %+v", ps)
	}
}

// TestPhasesSameTransaction: an operation change written in the start's transaction after the experiment (a
// higher id, the same created_at) belongs to phase 1.
func TestPhasesSameTransaction(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	w := writer{t: t, st: srv.Parts.Store}
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`, `[{"name":"default","weight":100},{"name":"concise","weight":0}]`))
	w.one(core.KindExperiment, "draft-concise", draft)
	changes := w.many(
		w.put(core.KindExperiment, "draft-concise", started),
		w.put(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`, `[{"name":"default","weight":90},{"name":"concise","weight":10}]`)),
	)
	if changes[1].ID <= changes[0].ID || !changes[1].CreatedAt.Equal(changes[0].CreatedAt) {
		t.Fatalf("changes %+v: want the operation's after the experiment's, at the same time", changes)
	}
	ps := w.phases("draft-concise")
	if len(ps) != 1 {
		t.Fatalf("%d phases, want 1: %+v", len(ps), ps)
	}
	wantPhase(t, ps[0], 1, changes[0], nil, map[string]int{"default": 90, "concise": 10}, "concise", "default")
}

// TestPhasesNoVariants: an operation with no variants is default at 100.
func TestPhasesNoVariants(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	w := writer{t: t, st: srv.Parts.Store}
	w.one(core.KindOperation, "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	w.one(core.KindExperiment, "draft-concise", draft)
	start := w.one(core.KindExperiment, "draft-concise", started)
	// Writing the implicit variant out changes nothing.
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`, `[{"name":"default","weight":100}]`))
	ps := w.phases("draft-concise")
	if len(ps) != 1 {
		t.Fatalf("%d phases, want 1: %+v", len(ps), ps)
	}
	wantPhase(t, ps[0], 1, start, nil, map[string]int{"default": 100}, "default")
}

// TestPhasesOperationSettings: a change of the operation's own settings starts a phase when a live arm inherits it,
// and not when only a drained arm does.
func TestPhasesOperationSettings(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	w := writer{t: t, st: srv.Parts.Store}
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
		`[{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"max_tokens":256}}]`))
	w.one(core.KindExperiment, "draft-concise", draft)
	start := w.many(
		w.put(core.KindOperation, "support.draft", operation(`{"model":"small-1"}`,
			`[{"name":"default","weight":90},{"name":"concise","weight":10,"settings":{"max_tokens":256}}]`)),
		w.put(core.KindExperiment, "draft-concise", started),
	)[1]

	// The control has no settings of its own, so it runs the operation's max_tokens: phase 2.
	maxTokens := w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1","max_tokens":512}`,
		`[{"name":"default","weight":90},{"name":"concise","weight":10,"settings":{"max_tokens":256}}]`))
	ps := w.phases("draft-concise")
	if len(ps) != 2 {
		t.Fatalf("after the operation's max_tokens: %d phases, want 2", len(ps))
	}
	w9010 := map[string]int{"default": 90, "concise": 10}
	wantPhase(t, ps[0], 1, start, &maxTokens.CreatedAt, w9010, "concise", "default")
	wantPhase(t, ps[1], 2, maxTokens, nil, w9010, "concise", "default")

	// Drain the control (phase 3). concise sets its own max_tokens, so a change only the drained control inherits
	// starts nothing.
	drain := w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1","max_tokens":512}`,
		`[{"name":"default","weight":0},{"name":"concise","weight":100,"settings":{"max_tokens":256}}]`))
	w.one(core.KindOperation, "support.draft", operation(`{"model":"small-1","max_tokens":600}`,
		`[{"name":"default","weight":0},{"name":"concise","weight":100,"settings":{"max_tokens":256}}]`))
	ps = w.phases("draft-concise")
	if len(ps) != 3 {
		t.Fatalf("after a change only the drained arm inherits: %d phases, want 3", len(ps))
	}
	wantPhase(t, ps[2], 3, drain, nil, map[string]int{"default": 0, "concise": 100}, "concise")
}
