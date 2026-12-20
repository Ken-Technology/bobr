// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking_test

import (
	"cmp"
	"encoding/json"
	"maps"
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
			"operation support.reply takes thinking max from group support, but model small-1 has only low, medium and high",
			"operation support.reply takes thinking max from group support, but model small-1 has only low, medium and high: it is sent high"},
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
	if len(got) != 1 || got[0].Level != low || got[0].Tier != 0 || got[0].Lane != core.LaneSync {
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

// TestRunsOverrideChain pins the override chain: override, the operation it names, its group (its own, else the
// operation's), the project defaults; and which overrides are runs.
func TestRunsOverrideChain(t *testing.T) {
	reg := thinking.Registry{
		Defaults: core.Settings{Model: "small-1", Thinking: low, MaxTokens: 100},
		Groups: map[string]core.GroupSpec{
			"support": {Settings: core.Settings{Thinking: high}},
			"other":   {Settings: core.Settings{Model: "large-1", Thinking: medium}},
		},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", MaxTokens: 300}},
			"misc.thing":    {Group: core.UnsortedGroup, Type: core.TypeChat, Settings: core.Settings{Thinking: maximum}},
			"misc.own":      {Group: core.UnsortedGroup, Type: core.TypeChat, Settings: core.Settings{Model: "large-1"}},
			"agents.plan": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Thinking: high},
				Variants: []core.Variant{{Name: "a", Weight: 50}, {Name: "b", Weight: 50}}},
		},
		Overrides: map[string]core.OverrideSpec{
			"o-op":             {Tenant: "t", Operation: "support.reply", Settings: core.Settings{Thinking: medium}},
			"o-unsorted":       {Tenant: "t", Operation: "misc.thing", Settings: core.Settings{Thinking: high}},
			"o-variants":       {Tenant: "t", Operation: "agents.plan", Settings: core.Settings{Thinking: low}},
			"o-variants-model": {Tenant: "t", Operation: "agents.plan", Settings: core.Settings{Model: "large-1"}},
			"o-group":          {Tenant: "t", Group: "other", Settings: core.Settings{Model: "small-1"}},
			"o-wide":           {Tenant: "t", Settings: core.Settings{Model: "large-1"}},
			"o-missing-op":     {Tenant: "t", Operation: "nope", Settings: core.Settings{Thinking: low}},
		},
	}
	runs := thinking.Runs(reg)
	find := func(kind core.Kind, name, variant string) (thinking.Run, bool) {
		i := slices.IndexFunc(runs, func(r thinking.Run) bool { return r.Kind == kind && r.Name == name && r.Variant == variant })
		if i < 0 {
			return thinking.Run{}, false
		}
		return runs[i], true
	}
	want := map[string]thinking.Run{
		// the model comes from the operation it names, the max tokens too; the level is the override's own
		"o-op": {Kind: core.KindOverride, Name: "o-op", Model: "small-1", ModelFrom: "operation support.reply",
			Level: medium, LevelFrom: "override o-op", MaxTokens: 300, OwnLevel: true},
		// group unsorted: the defaults' model is none
		"o-unsorted": {Kind: core.KindOverride, Name: "o-unsorted", Level: high, LevelFrom: "override o-unsorted", MaxTokens: 100, OwnLevel: true},
		// its own model makes a run even on an operation with variants; the level is the operation's
		"o-variants-model": {Kind: core.KindOverride, Name: "o-variants-model", Model: "large-1", ModelFrom: "override o-variants-model",
			Level: high, LevelFrom: "operation agents.plan", MaxTokens: 100, OwnModel: true},
		// a group override that sets a model: its group's level
		"o-group": {Kind: core.KindOverride, Name: "o-group", Model: "small-1", ModelFrom: "override o-group",
			Level: medium, LevelFrom: "group other", MaxTokens: 100, OwnModel: true},
		// a project-wide override that sets a model: the project defaults' level
		"o-wide": {Kind: core.KindOverride, Name: "o-wide", Model: "large-1", ModelFrom: "override o-wide",
			Level: low, LevelFrom: "the project defaults", MaxTokens: 100, OwnModel: true},
	}
	for name, w := range want {
		got, ok := find(core.KindOverride, name, "")
		if !ok || got != w {
			t.Errorf("%s:\n got %+v (found %v)\nwant %+v", name, got, ok, w)
		}
	}
	for _, name := range []string{"o-variants", "o-missing-op"} {
		if r, ok := find(core.KindOverride, name, ""); ok {
			t.Errorf("%s reaches several models or none, so it is not a run: %+v", name, r)
		}
	}
	// An operation in group unsorted that sets its own model keeps it.
	if own, _ := find(core.KindOperation, "misc.own", ""); own.Model != "large-1" || !own.OwnModel {
		t.Errorf("misc.own: %+v", own)
	}
	// Sorted by kind, name and variant: operations before overrides.
	if !slices.IsSortedFunc(runs, func(a, b thinking.Run) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Variant, b.Variant))
	}) {
		t.Errorf("not sorted: %+v", runs)
	}
}

// TestMismatchSentWords pins the sent part of a warning: the run's max tokens step a level down as a call does,
// an entry's own reasoning wins at that entry, a vendor is named once at its first entry, and an entry that sends
// nothing reads "no level at".
func TestMismatchSentWords(t *testing.T) {
	budgets := core.Capabilities{ThinkingLevels: []core.ThinkingLevel{low, high}, ThinkingBudgets: map[core.ThinkingLevel]int{low: 500, high: 2000}}
	noLevels := &core.Capabilities{}
	reg := thinking.Registry{
		Groups: map[string]core.GroupSpec{"support": {Settings: core.Settings{MaxTokens: 1000}}},
		Operations: map[string]core.OperationSpec{
			// max rounds to high, whose budget of 2000 does not fit the group's 1000 max tokens: low is sent
			"support.budget": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "budget-1", Thinking: maximum}},
			// fake-a's own reasoning low wins there
			"support.reason": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "reason-1", Thinking: maximum}},
			"support.many":   {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "many-1", Thinking: minimal}},
			// none of a model that lacks none rounds up, as a call does
			"support.none": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "many-1", Thinking: none}},
			// none of a model that declares it is met
			"support.off": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "off-1", Thinking: none}},
			// a model that does not exist, and a family whose current model does not exist: no mismatch
			"support.gone":   {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "gone-1", Thinking: maximum}},
			"support.family": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "empty", Thinking: maximum}},
			// a name that is a model and a family is the model
			"support.both": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "budget-1", Thinking: minimal}},
		},
		Models: map[string]core.ModelSpec{
			"budget-1": {Capabilities: budgets, Route: tiers(entry("fake-a"))},
			"reason-1": {Capabilities: caps(low, medium, high), Route: []core.Tier{
				{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "r", Reasoning: low}}},
				{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "r"}}}}},
			"many-1": {Capabilities: caps(low, medium, high), Route: []core.Tier{
				{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m"}, {Vendor: "fake-b", VendorModel: "m", Capabilities: &core.Capabilities{ThinkingLevels: []core.ThinkingLevel{high}}}}},
				{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m2", Capabilities: noLevels}, {Vendor: "fake-c", VendorModel: "m", Capabilities: noLevels}}}}},
			"off-1": {Capabilities: caps(none, low), Route: tiers(entry("fake-a"))},
		},
		Families: map[string]core.FamilySpec{
			"empty":    {CatalogFamily: "acme/empty", Current: "missing-1"},
			"budget-1": {CatalogFamily: "acme/budget", Current: "reason-1"},
		},
	}
	got := map[string]thinking.Mismatch{}
	for _, m := range thinking.Mismatches(reg) {
		got[m.Subject()] = m
	}
	want := map[string]string{
		"operation support.budget": "operation support.budget asks for thinking max, but model budget-1 has only low and high: it is sent low",
		"operation support.reason": "operation support.reason asks for thinking max, but model reason-1 has only low, medium and high: it is sent low at fake-a and high at fake-b",
		"operation support.many": "operation support.many asks for thinking minimal, but model many-1 has only low, medium and high: " +
			"it is sent low at fake-a, high at fake-b and no level at fake-c",
		"operation support.none": "operation support.none asks for thinking none, but model many-1 has only low, medium and high: " +
			"it is sent low at fake-a, high at fake-b and no level at fake-c",
		"operation support.both": "operation support.both asks for thinking minimal, but model budget-1 has only low and high: it is sent low",
	}
	if len(got) != len(want) {
		t.Errorf("got %d mismatches, want %d: %v", len(got), len(want), slices.Sorted(maps.Keys(got)))
	}
	for subject, w := range want {
		if m := got[subject]; m.Warning() != w {
			t.Errorf("%s:\n got %q\nwant %q", subject, m.Warning(), w)
		}
	}
	if m := got["operation support.budget"]; m.MaxTokens != 1000 || m.Nearest != high || len(m.Sent) != 1 || m.Sent[0].Level != low {
		t.Errorf("support.budget: %+v", m)
	}
	if m := got["operation support.both"]; m.Family != "" || m.Resolved != "budget-1" {
		t.Errorf("a model of the name wins over a family of it: %+v", m)
	}
	if m := got["operation support.many"]; len(m.Sent) != 4 || m.Sent[2].Tier != 1 || m.Sent[2].VendorModel != "m2" || m.Sent[2].Level != "" {
		t.Errorf("support.many sent: %+v", m.Sent)
	}
}

// TestFromObjectsKinds pins that FromObjects reads only the project settings object and the kinds the rules read.
func TestFromObjectsKinds(t *testing.T) {
	r := thinking.FromObjects([]core.Object{
		{Kind: core.KindSettings, Name: "other", Spec: json.RawMessage(`{"defaults":{"model":"large-1"}}`)},
		{Kind: core.KindVendor, Name: "fake-a", Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:1"}`)},
		{Kind: core.KindFamily, Name: "large", Spec: json.RawMessage(`{"catalog_family":"acme/large","current":"large-1"}`)},
		{Kind: core.KindOverride, Name: "t0", Spec: json.RawMessage(`{"tenant":"t0","settings":{"model":"large"}}`)},
	})
	if r.Defaults.Model != "" {
		t.Errorf("a settings object other than project is left out: %+v", r.Defaults)
	}
	if r.Families["large"].Current != "large-1" || r.Overrides["t0"].Settings.Model != "large" {
		t.Errorf("%+v", r)
	}
	if name, _, family, ok := (thinking.Registry{Models: map[string]core.ModelSpec{"large-1": {}}, Families: r.Families}).ModelOf("large"); !ok || name != "large-1" || family != "large" {
		t.Errorf("ModelOf(large): %q %q %v", name, family, ok)
	}
}

// A setting that takes its level from its group or the project defaults says so; one that sets it itself asks.
func TestMismatchSaysWhereTheLevelComesFrom(t *testing.T) {
	m := thinking.Mismatch{Run: thinking.Run{Kind: core.KindOperation, Name: "agents.plan", Level: "low", LevelFrom: "the project defaults"},
		Resolved: "mid-1"}
	if got, want := m.Warning(), "operation agents.plan takes thinking low from the project defaults, but model mid-1 has no thinking control: no level is sent"; got != want {
		t.Errorf("inherited: %q, want %q", got, want)
	}
	m.LevelFrom, m.OwnLevel = "operation agents.plan", true
	if got, want := m.Warning(), "operation agents.plan asks for thinking low, but model mid-1 has no thinking control: no level is sent"; got != want {
		t.Errorf("its own: %q, want %q", got, want)
	}
}

// TestRefusals: the variants of one operation whose sentences differ only in the variant share one sentence, which
// names the operation alone when they are all of its variants; a single variant, another operation and an override
// keep their own sentences, in the order given.
func TestRefusals(t *testing.T) {
	small := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Capabilities: caps(low, high), Route: tiers(entry("fake-a"))}
	reg := thinking.Registry{
		Groups: map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", Thinking: maximum},
				Variants: []core.Variant{{Name: "default", Weight: 100}, {Name: "concise"}}},
			"support.classify": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", Thinking: maximum},
				Variants: []core.Variant{{Name: "a", Weight: 100}, {Name: "b"}, {Name: "c", Settings: core.Settings{Thinking: medium}},
					{Name: "d", Settings: core.Settings{Thinking: medium}}, {Name: "e", Settings: core.Settings{Thinking: low}}}},
			"support.plain": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", Thinking: medium}},
			"support.one": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"},
				Variants: []core.Variant{{Name: "a", Weight: 100}, {Name: "b", Settings: core.Settings{Thinking: maximum}}}},
		},
		Overrides: map[string]core.OverrideSpec{"t0": {Tenant: "t0", Operation: "support.plain", Settings: core.Settings{Model: "small-1", Thinking: maximum}}},
		Models:    map[string]core.ModelSpec{"small-1": small},
	}
	const has = ", but model small-1 has only low and high"
	want := "operation support.classify (variants a and b) asks for thinking max" + has +
		"; operation support.classify (variants c and d) asks for thinking medium" + has +
		"; operation support.one variant b asks for thinking max" + has +
		"; operation support.plain asks for thinking medium" + has +
		"; operation support.reply asks for thinking max" + has +
		"; override t0 asks for thinking max" + has
	if got := thinking.Refusals(reg, thinking.Mismatches(reg)); got != want {
		t.Errorf("Refusals:\n%s\nwant\n%s", got, want)
	}
	if got := thinking.Refusals(reg, nil); got != "" {
		t.Errorf("no mismatches: %q, want nothing", got)
	}
}
