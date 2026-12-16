// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

const (
	none    = core.ThinkingNone
	minimal = core.ThinkingMinimal
	low     = core.ThinkingLow
	medium  = core.ThinkingMedium
	high    = core.ThinkingHigh
	maximum = core.ThinkingMax
)

func entry(vendor string, caps ...core.ThinkingLevel) core.RouteVendor {
	rv := core.RouteVendor{Vendor: vendor, VendorModel: vendor + "-m"}
	if caps != nil {
		rv.Capabilities = &core.Capabilities{ThinkingLevels: caps}
	}
	return rv
}

func tiers(entries ...core.RouteVendor) []core.Tier {
	var out []core.Tier
	for _, e := range entries {
		out = append(out, core.Tier{Vendors: []core.RouteVendor{e}})
	}
	return out
}

func caps(ls ...core.ThinkingLevel) core.Capabilities { return core.Capabilities{ThinkingLevels: ls} }

// testRegistry holds one case of each rule.
func testRegistry() thinking.Registry {
	return thinking.Registry{
		Defaults: core.Settings{Model: "small-1", Thinking: low},
		Groups:   map[string]core.GroupSpec{"support": {Settings: core.Settings{Thinking: maximum}}},
		Operations: map[string]core.OperationSpec{
			// model set here, level max from the group: small-1 lacks max
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"}},
			// large-1 has max
			"support.classify": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "large-1", Thinking: maximum}},
			// variant a runs small-1 from the defaults at high: fine; variant b runs plain-1, which has no thinking control
			"agents.plan": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Thinking: high},
				Variants: []core.Variant{{Name: "a", Weight: 50}, {Name: "b", Weight: 50, Settings: core.Settings{Model: "plain-1"}}}},
			// group unsorted, model from the defaults: a call names its own model, so no run model
			"misc.thing": {Group: core.UnsortedGroup, Type: core.TypeChat, Settings: core.Settings{Thinking: maximum}},
			// a family name: large stands for large-1, which lacks minimal
			"support.draft": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "large", Thinking: minimal}},
			// none of a model with no thinking control is met
			"support.plain": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "plain-1", Thinking: none}},
			// two entries that send different levels
			"support.mixed": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "mixed-1", Thinking: minimal}},
		},
		Overrides: map[string]core.OverrideSpec{
			"t0": {Tenant: "t0", Operation: "support.reply", Settings: core.Settings{Model: "large-1", Thinking: minimal}},
			// a group override with no model reaches several models: not a run
			"t1": {Tenant: "t1", Group: "support", Settings: core.Settings{Thinking: minimal}},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Capabilities: caps(low, medium, high), Route: tiers(entry("fake-a"), entry("fake-b", medium, high))},
			"large-1": {Capabilities: caps(low, medium, high, maximum), Route: tiers(entry("fake-a"))},
			"plain-1": {Route: tiers(entry("fake-a"))},
			"mixed-1": {Capabilities: caps(low, medium, high), Route: tiers(entry("fake-a"), entry("fake-b", high))},
		},
		Families: map[string]core.FamilySpec{"large": {CatalogFamily: "acme/large", Current: "large-1"}},
	}
}

func TestLevelsOf(t *testing.T) {
	r := testRegistry()
	for _, c := range []struct {
		model string
		want  []core.ThinkingLevel
	}{
		{"small-1", []core.ThinkingLevel{low, medium, high}}, // fake-b's own {medium, high} adds nothing
		{"large-1", []core.ThinkingLevel{low, medium, high, maximum}},
		{"plain-1", nil},
		{"mixed-1", []core.ThinkingLevel{low, medium, high}},
	} {
		if got := thinking.LevelsOf(r.Models[c.model]); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.model, got, c.want)
		}
	}
	// An entry's own capabilities add a level the model does not declare.
	m := core.ModelSpec{Capabilities: caps(low), Route: tiers(entry("fake-a"), entry("fake-b", low, maximum))}
	if got := thinking.LevelsOf(m); !slices.Equal(got, []core.ThinkingLevel{low, maximum}) {
		t.Errorf("entry adds max: %v", got)
	}
	// No route: the model's own.
	if got := thinking.LevelsOf(core.ModelSpec{Capabilities: caps(high, low)}); !slices.Equal(got, []core.ThinkingLevel{low, high}) {
		t.Errorf("no route: %v", got)
	}
}

func TestRuns(t *testing.T) {
	runs := thinking.Runs(testRegistry())
	find := func(kind core.Kind, name, variant string) (thinking.Run, bool) {
		i := slices.IndexFunc(runs, func(r thinking.Run) bool { return r.Kind == kind && r.Name == name && r.Variant == variant })
		if i < 0 {
			return thinking.Run{}, false
		}
		return runs[i], true
	}
	reply, _ := find(core.KindOperation, "support.reply", "")
	if reply.Model != "small-1" || reply.ModelFrom != "operation support.reply" || !reply.OwnModel ||
		reply.Level != maximum || reply.LevelFrom != "group support" || reply.OwnLevel {
		t.Errorf("support.reply: %+v", reply)
	}
	b, _ := find(core.KindOperation, "agents.plan", "b")
	if b.Model != "plain-1" || b.ModelFrom != "variant b" || !b.OwnModel || b.Level != high || b.LevelFrom != "operation agents.plan" || !b.OwnLevel {
		t.Errorf("agents.plan b: %+v", b)
	}
	a, _ := find(core.KindOperation, "agents.plan", "a")
	if a.Model != "small-1" || a.ModelFrom != "the project defaults" || a.OwnModel {
		t.Errorf("agents.plan a: %+v", a)
	}
	if _, ok := find(core.KindOperation, "agents.plan", ""); ok {
		t.Error("an operation with variants has no run of its own")
	}
	misc, _ := find(core.KindOperation, "misc.thing", "")
	if misc.Model != "" {
		t.Errorf("misc.thing in group unsorted: model %q, want none", misc.Model)
	}
	t0, _ := find(core.KindOverride, "t0", "")
	if t0.Model != "large-1" || !t0.OwnModel || t0.Level != minimal || !t0.OwnLevel || t0.Subject() != "override t0" {
		t.Errorf("t0: %+v", t0)
	}
	if _, ok := find(core.KindOverride, "t1", ""); ok {
		t.Error("a group override with no model is not a run")
	}
	if b.Subject() != "operation agents.plan variant b" || reply.Subject() != "operation support.reply" {
		t.Errorf("subjects: %q %q", b.Subject(), reply.Subject())
	}
}

func TestMismatches(t *testing.T) {
	got := thinking.Mismatches(testRegistry())
	want := []struct{ subject, refusal, warning string }{
		{"operation agents.plan variant b",
			"operation agents.plan variant b asks for thinking high, but model plain-1 has no thinking control: leave the level unset",
			"operation agents.plan variant b asks for thinking high, but model plain-1 has no thinking control: no level is sent"},
		{"operation support.draft",
			"operation support.draft asks for thinking minimal, but family large (now model large-1) has only low, medium, high and max",
			"operation support.draft asks for thinking minimal, but family large (now model large-1) has only low, medium, high and max: it is sent low"},
		{"operation support.mixed",
			"operation support.mixed asks for thinking minimal, but model mixed-1 has only low, medium and high",
			"operation support.mixed asks for thinking minimal, but model mixed-1 has only low, medium and high: it is sent low at fake-a and high at fake-b"},
		{"operation support.reply",
			"operation support.reply asks for thinking max, but model small-1 has only low, medium and high",
			"operation support.reply asks for thinking max, but model small-1 has only low, medium and high: it is sent high"},
		{"override t0",
			"override t0 asks for thinking minimal, but model large-1 has only low, medium, high and max",
			"override t0 asks for thinking minimal, but model large-1 has only low, medium, high and max: it is sent low"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d mismatches, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		m := got[i]
		if m.Subject() != w.subject || m.Refusal() != w.refusal || m.Warning() != w.warning {
			t.Errorf("%d:\n got %q\n     %q\n     %q\nwant %q\n     %q\n     %q", i, m.Subject(), m.Refusal(), m.Warning(), w.subject, w.refusal, w.warning)
		}
	}
	draft := got[1]
	if draft.Resolved != "large-1" || draft.Family != "large" || draft.Nearest != low {
		t.Errorf("support.draft: %+v", draft)
	}
	if got[0].Nearest != "" {
		t.Errorf("plain-1 has no levels, nearest %q", got[0].Nearest)
	}
	if got[3].Key() != "operation support.reply\x00small-1\x00max" {
		t.Errorf("key %q", got[3].Key())
	}
}

func TestSentAtStepsDown(t *testing.T) {
	// An entry with its own max_tokens 1000: high's budget of 2000 does not fit, so it steps down to low.
	c := core.Capabilities{ThinkingLevels: []core.ThinkingLevel{low, high}, ThinkingBudgets: map[core.ThinkingLevel]int{low: 500, high: 2000}}
	m := core.ModelSpec{Capabilities: c, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a", MaxTokens: 1000}}}}}
	got := thinking.SentAt(m, high, 0)
	if len(got) != 1 || got[0].Level != low || got[0].Tier != 1 || got[0].Lane != core.LaneSync {
		t.Fatalf("%+v", got)
	}
}

func TestFromObjects(t *testing.T) {
	objs := []core.Object{
		{Kind: core.KindSettings, Name: "project", Spec: json.RawMessage(`{"defaults":{"model":"small-1"}}`)},
		{Kind: core.KindOperation, Name: "support.reply", Spec: json.RawMessage(`{"group":"support","type":"chat","settings":{"thinking":"max"}}`)},
		{Kind: core.KindOperation, Name: "old.one", Deleted: true, Spec: json.RawMessage(`{"group":"support","type":"chat"}`)},
		{Kind: core.KindModel, Name: "broken", Spec: json.RawMessage(`{"nope":1}`)},
	}
	r := thinking.FromObjects(objs)
	if r.Defaults.Model != "small-1" || r.Operations["support.reply"].Settings.Thinking != maximum {
		t.Fatalf("%+v", r)
	}
	if _, ok := r.Operations["old.one"]; ok {
		t.Error("a deleted object is left out")
	}
	if _, ok := r.Models["broken"]; ok {
		t.Error("an object that does not decode is left out")
	}
}
