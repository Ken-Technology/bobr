// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package assign_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/assign"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// recorder is a fake core.Resolver: it keeps the input it got and answers a config naming in.Variant.
type recorder struct{ got []core.ResolveInput }

func (r *recorder) Resolve(_ context.Context, _ *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	r.got = append(r.got, in)
	return &core.Resolved{Operation: in.Operation, Variant: in.Variant}, nil
}

// last is the input of the newest call.
func (r *recorder) last(t *testing.T) core.ResolveInput {
	t.Helper()
	if len(r.got) == 0 {
		t.Fatal("next was not called")
	}
	return r.got[len(r.got)-1]
}

// snapshot holds operation support.draft with default and concise at the weights given, and experiment
// draft-concise on it in the state given.
func snapshot(def, concise int, state core.ExperimentState, unit core.UnitKind) *core.Snapshot {
	started := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	exp := core.ExperimentSpec{Operation: "support.draft", Primary: core.MetricRef{Metric: "cost_per_call"}, State: state, Unit: unit}
	if state != core.ExperimentDraft {
		exp.StartedAt = &started
	}
	return &core.Snapshot{
		Project: "demo",
		Operations: map[string]core.OperationSpec{"support.draft": {Group: "support", Type: core.TypeChat, Variants: []core.Variant{
			{Name: "default", Weight: def}, {Name: "concise", Weight: concise, Settings: core.Settings{MaxTokens: 256}},
		}}},
		Experiments: map[string]core.ExperimentSpec{"draft-concise": exp},
	}
}

func resolve(t *testing.T, snap *core.Snapshot, in core.ResolveInput) (*recorder, *core.Resolved) {
	t.Helper()
	rec := &recorder{}
	res, err := assign.Wrap(rec).Resolve(context.Background(), snap, in)
	if err != nil {
		t.Fatal(err)
	}
	return rec, res
}

func TestAssignNamedPassesThrough(t *testing.T) {
	snap := snapshot(90, 10, core.ExperimentRunning, "")
	for _, in := range []core.ResolveInput{
		{Project: "demo", Operation: "support.draft", UnitKey: "u0001", Variant: "concise"},
		{Project: "demo", Operation: "support.draft", UnitKey: "u0001", Override: &core.Settings{MaxTokens: 5}},
	} {
		rec, res := resolve(t, snap, in)
		if got := rec.last(t); !reflect.DeepEqual(got, in) {
			t.Errorf("next got %+v, want %+v unchanged", got, in)
		}
		if res.Experiment != "" {
			t.Errorf("experiment %q, want none", res.Experiment)
		}
	}
}

func TestAssignFallbackAnswersControl(t *testing.T) {
	in := core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: "u0001", Fallback: true}
	rec, res := resolve(t, snapshot(90, 10, core.ExperimentRunning, ""), in)
	if got := rec.last(t); got.Variant != "default" || got.Fallback {
		t.Errorf("next got variant %q fallback %v, want default and false", got.Variant, got.Fallback)
	}
	if res.Experiment != "" {
		t.Errorf("experiment %q, want none", res.Experiment)
	}

	// The control at weight 0: the registry answers its stable variant.
	rec, res = resolve(t, snapshot(0, 100, core.ExperimentRunning, ""), in)
	if got := rec.last(t); got.Variant != "" || !got.Fallback {
		t.Errorf("control at 0: next got variant %q fallback %v, want empty and true", got.Variant, got.Fallback)
	}
	if res.Experiment != "" {
		t.Errorf("control at 0: experiment %q, want none", res.Experiment)
	}
}

func TestAssignDrawsWithExperimentSalt(t *testing.T) {
	snap := snapshot(90, 10, core.ExperimentRunning, "")
	vs := snap.Operations["support.draft"].Variants
	seen := map[string]int{}
	for i := 1; i <= 200; i++ {
		unit := fmt.Sprintf("u%04d", i)
		rec, res := resolve(t, snap, core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: unit, Tenant: "acme"})
		want := registry.PickVariant("draft-concise", vs, unit).Name
		if got := rec.last(t).Variant; got != want {
			t.Fatalf("unit %s: next got variant %q, want %q", unit, got, want)
		}
		if res.Experiment != "draft-concise" || res.Variant != want {
			t.Fatalf("unit %s: answer %+v, want experiment draft-concise and variant %s", unit, res, want)
		}
		seen[want]++
	}
	if seen["default"] == 0 || seen["concise"] == 0 {
		t.Fatalf("200 units drew %v, want both arms", seen)
	}

	// unit: tenant keys on the tenant and ignores the unit key.
	snap = snapshot(50, 50, core.ExperimentRunning, core.UnitTenant)
	vs = snap.Operations["support.draft"].Variants
	for i := 1; i <= 50; i++ {
		tenant := fmt.Sprintf("t%04d", i)
		want := registry.PickVariant("draft-concise", vs, tenant).Name
		for _, unit := range []string{"u0001", "u0002", ""} {
			rec, res := resolve(t, snap, core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: unit, Tenant: tenant})
			if got := rec.last(t).Variant; got != want || res.Experiment != "draft-concise" {
				t.Fatalf("tenant %s unit %q: variant %q experiment %q, want %q and draft-concise", tenant, unit, got, res.Experiment, want)
			}
		}
	}
}

func TestAssignNoExperimentPassesThrough(t *testing.T) {
	none := snapshot(90, 10, core.ExperimentDraft, "")
	none.Experiments = nil
	for name, snap := range map[string]*core.Snapshot{
		"draft":   snapshot(90, 10, core.ExperimentDraft, ""),
		"stopped": snapshot(90, 10, core.ExperimentStopped, ""),
		"none":    none,
	} {
		in := core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: "u0001"}
		rec, res := resolve(t, snap, in)
		if got := rec.last(t); !reflect.DeepEqual(got, in) || res.Experiment != "" {
			t.Errorf("%s: next got %+v and the answer has experiment %q; want the input unchanged and none", name, got, res.Experiment)
		}
	}

	// A running experiment on an operation the snapshot does not hold.
	snap := snapshot(90, 10, core.ExperimentRunning, "")
	delete(snap.Operations, "support.draft")
	in := core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: "u0001"}
	if rec, res := resolve(t, snap, in); !reflect.DeepEqual(rec.last(t), in) || res.Experiment != "" {
		t.Errorf("unknown operation: next got %+v, experiment %q", rec.last(t), res.Experiment)
	}
}

func TestAssignUnitCallDrawsPerCall(t *testing.T) {
	snap := snapshot(50, 50, core.ExperimentRunning, core.UnitCall)
	seen := map[string]int{}
	for range 200 {
		rec, res := resolve(t, snap, core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: "u0001"})
		seen[rec.last(t).Variant]++
		if res.Experiment != "draft-concise" {
			t.Fatalf("experiment %q, want draft-concise", res.Experiment)
		}
	}
	if seen["default"] == 0 || seen["concise"] == 0 {
		t.Fatalf("200 calls of one unit drew %v, want both arms", seen)
	}
}

// TestAssignNoVariantsDrawsDefault: an operation with no variants draws default.
func TestAssignNoVariantsDrawsDefault(t *testing.T) {
	snap := snapshot(90, 10, core.ExperimentRunning, "")
	snap.Operations["support.draft"] = core.OperationSpec{Group: "support", Type: core.TypeChat}
	rec, res := resolve(t, snap, core.ResolveInput{Project: "demo", Operation: "support.draft", UnitKey: "u0001"})
	if rec.last(t).Variant != "default" || res.Experiment != "draft-concise" {
		t.Fatalf("variant %q experiment %q, want default and draft-concise", rec.last(t).Variant, res.Experiment)
	}
}

// TestDemoSplitCounts is acceptance steps 5 to 7: over u0001 to u2000 with salt draft-concise, 209 land in concise
// at 90/10, and 990 at 50/50, every one of the 209 among them.
func TestDemoSplitCounts(t *testing.T) {
	count := func(def, concise int) map[string]bool {
		vs := []core.Variant{{Name: "default", Weight: def}, {Name: "concise", Weight: concise}}
		in := map[string]bool{}
		for i := 1; i <= 2000; i++ {
			unit := fmt.Sprintf("u%04d", i)
			if registry.PickVariant("draft-concise", vs, unit).Name == "concise" {
				in[unit] = true
			}
		}
		return in
	}
	at10, at50 := count(90, 10), count(50, 50)
	joined := 0
	for u := range at50 {
		if !at10[u] {
			joined++
		}
	}
	for u := range at10 {
		if !at50[u] {
			t.Errorf("unit %s left concise when the weights went from 90/10 to 50/50", u)
		}
	}
	if len(at10) != 209 || len(at50) != 990 || joined != 781 {
		t.Errorf("concise holds %d units at 90/10 and %d at 50/50 (%d joined); want 209, 990 and 781", len(at10), len(at50), joined)
	}
}
