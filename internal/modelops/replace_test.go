// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelops_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelops"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// fixture names small-1 in every kind of place a replace changes.
func fixture() refs.Objects {
	objs := refs.Objects{}
	add := func(kind core.Kind, name, spec string) {
		if objs[kind] == nil {
			objs[kind] = map[string]json.RawMessage{}
		}
		objs[kind][name] = json.RawMessage(spec)
	}
	add(core.KindModel, "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["minimal","low","high"],"context_window":128000},`+
		`"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	add(core.KindModel, "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"],"context_window":200000},`+
		`"price":{"input":3,"output":15},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]},{"vendors":[{"vendor":"fake-c","vendor_model":"large-1"}]}]}`)
	add(core.KindModel, "small-2", `{"types":["chat"],"price":{"input":0.5,"output":1},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-2"}]}]}`)
	add(core.KindSettings, "project", `{"defaults":{"model":"small-1"}}`)
	add(core.KindGroup, "support", `{"settings":{"model":"small-1","thinking":"minimal","vendors":["fake-b","fake-a"]}}`)
	add(core.KindGroup, "billing", `{"settings":{"picks":{"models":[{"model":"small-1","own_key":true}]}}}`)
	add(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"minimal"}}`)
	add(core.KindOperation, "support.classify", `{"group":"support","type":"chat"}`)
	add(core.KindOperation, "search.embed", `{"group":"billing","type":"chat"}`)
	add(core.KindOperation, "agents.plan", `{"group":"billing","type":"chat","budget_model":"small-1","settings":{"model":"large-1"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-1","thinking":"high"}}]}`)
	add(core.KindOverride, "t0", `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1"}}`)
	add(core.KindBudget, "team-cap", `{"match":{"model":["small-1"]},"limit":10}`)
	add(core.KindBudget, "cheap", `{"match":{"group":["support"]},"limit":5,"switch_to":"small-1",`+
		`"exempt":[{"models":["small-1"],"until":"2099-01-01T00:00:00Z"}]}`)
	add(core.KindRateLimit, "reply-rpm", `{"match":{"model":["small-1","large-1"]},"rpm":5}`)
	add(core.KindJudge, "helpful", `{"rubric":"helpful","kind":"classify","model":"small-1","thinking":"minimal"}`)
	add(core.KindJudge, "panel", `{"rubric":"helpful","kind":"classify","panel":["small-1","small-2"]}`)
	add(core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"small-1","follow":"latest"}`)
	return objs
}

// snapOf decodes every fixture object, so one that would not decode (and so would name nothing) fails here, and
// answers the snapshot PlanReplace reads: the models and the families.
func snapOf(t *testing.T, objs refs.Objects) *core.Snapshot {
	t.Helper()
	snap := &core.Snapshot{Models: map[string]core.ModelSpec{}, Families: map[string]core.FamilySpec{}}
	for kind, byName := range objs {
		for name, raw := range byName {
			spec, err := core.DecodeSpec(kind, raw)
			if err != nil {
				t.Fatalf("fixture %s %s: %v", kind, name, err)
			}
			switch s := spec.(type) {
			case *core.ModelSpec:
				snap.Models[name] = *s
			case *core.FamilySpec:
				snap.Families[name] = *s
			}
		}
	}
	return snap
}

func plan(t *testing.T, objs refs.Objects, req modelops.ReplaceRequest) *modelops.ReplacePlan {
	t.Helper()
	p, err := modelops.PlanReplace(objs, snapOf(t, objs), req)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// written is each put's spec by "<kind>/<name>", and those keys in put order.
func written(puts []core.PutObject) (map[string]json.RawMessage, []string) {
	specs, order := map[string]json.RawMessage{}, []string{}
	for _, in := range puts {
		key := string(in.Kind) + "/" + in.Name
		specs[key], order = in.Spec, append(order, key)
	}
	return specs, order
}

func sameJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v in %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func TestPlanReplaceAllPlaces(t *testing.T) {
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1"})
	if err := p.Err(); err != nil || p.Create != nil {
		t.Fatalf("err %v, create %v", err, p.Create)
	}
	wantCompare := modelops.Compare{
		From: []modelops.ModelFacts{{Name: "small-1", Exists: true, PriceInput: 1, PriceOutput: 2, Prices: []core.Price{{Input: 1, Output: 2}},
			ContextWindow: 128000, ThinkingLevels: []core.ThinkingLevel{"minimal", "low", "high"}, Vendors: []string{"fake-a", "fake-b"},
			Tiers: [][]string{{"fake-a"}, {"fake-b"}}}},
		To: modelops.ModelFacts{Name: "large-1", Exists: true, PriceInput: 3, PriceOutput: 15, Prices: []core.Price{{Input: 3, Output: 15}},
			ContextWindow: 200000, ThinkingLevels: []core.ThinkingLevel{"low", "medium", "high"}, Vendors: []string{"fake-a", "fake-c"},
			Tiers: [][]string{{"fake-a"}, {"fake-c"}}},
	}
	if !reflect.DeepEqual(p.Compare, wantCompare) {
		t.Fatalf("compare %+v", p.Compare)
	}

	note := "minimal is not a level of large-1: it will use low"
	ref := func(kind core.Kind, name, path, field, role, action string) modelops.ReplaceRef {
		return modelops.ReplaceRef{ID: core.ReferenceID(kind, name, path), Kind: kind, Name: name, Field: field, Role: role,
			Model: "small-1", Action: action, Ticked: role != "follows"}
	}
	group := ref(core.KindGroup, "support", "/settings/model", "model", "model", "swap")
	group.Thinking, group.NewThinking, group.ThinkingNote = "minimal", "low", note
	group.DroppedVendors, group.Follows = []string{"fake-b"}, []string{"operation/support.classify"}
	helpful := ref(core.KindJudge, "helpful", "/model", "judge model", "judge_model", "swap")
	helpful.Thinking, helpful.NewThinking, helpful.ThinkingNote = "minimal", "low", note
	variant := ref(core.KindOperation, "agents.plan", "/variants/1/settings/model", "variant b model", "model", "swap")
	variant.Thinking, variant.NewThinking = "high", "high"
	classify := ref(core.KindOperation, "support.classify", "/settings/model", "model, from group support", "follows", "set")
	classify.Thinking, classify.NewThinking, classify.ThinkingNote = "minimal", "low", note
	reply := ref(core.KindOperation, "support.reply", "/settings/model", "model", "model", "swap")
	reply.Thinking, reply.NewThinking, reply.ThinkingNote = "minimal", "low", note
	defaults := ref(core.KindSettings, "project", "/defaults/model", "default model", "model", "swap")
	defaults.Follows = []string{"operation/search.embed"}
	want := []modelops.ReplaceRef{
		ref(core.KindBudget, "cheap", "/exempt/0/models/0", "exempt models", "budget_exempt", "add"),
		ref(core.KindBudget, "cheap", "/switch_to", "switch to", "budget_switch_to", "swap"),
		ref(core.KindBudget, "team-cap", "/match/model/0", "match models", "budget_match", "add"),
		ref(core.KindFamily, "swift", "/current", "current model", "family_current", "swap"),
		ref(core.KindGroup, "billing", "/settings/picks/models/0/model", "picks", "pick", "add"),
		group,
		helpful,
		ref(core.KindJudge, "panel", "/panel/0", "panel", "judge_model", "swap"),
		ref(core.KindOperation, "agents.plan", "/budget_model", "budget model", "budget_model", "swap"),
		variant,
		ref(core.KindOperation, "search.embed", "/settings/model", "model, from the project default", "follows", "set"),
		classify,
		reply,
		ref(core.KindOverride, "t0", "/settings/model", "model", "model", "swap"),
		ref(core.KindRateLimit, "reply-rpm", "/match/model/0", "match models", "rate_limit_match", "add"),
		defaults,
	}
	got, _ := json.Marshal(p.Refs)
	wantJSON, _ := json.Marshal(want)
	if string(got) != string(wantJSON) {
		t.Fatalf("refs:\n got %s\nwant %s", got, wantJSON)
	}
	wantWarnings := []string{
		"group/support#/settings/model: large-1 is not routed to fake-b: the vendor order here is now fake-a, " +
			"and every operation below it that sets no vendor order takes it",
		"family swift follows acme/swift: the catalog may move its current model again",
	}
	if !slices.Equal(p.Warnings, wantWarnings) {
		t.Fatalf("warnings %q", p.Warnings)
	}

	puts := p.Puts(core.PutObject{Project: "demo", Reason: "move to large-1"})
	specs, order := written(puts)
	// reply-rpm already lists large-1: adding it again changes nothing, so it is not written.
	wantOrder := []string{"budget/cheap", "budget/team-cap", "family/swift", "group/billing", "group/support", "judge/helpful",
		"judge/panel", "operation/agents.plan", "operation/support.reply", "override/t0", "settings/project"}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("puts %q", order)
	}
	for _, in := range puts {
		if in.Project != "demo" || in.Reason != "move to large-1" || in.ExpectedVersion != nil {
			t.Fatalf("put %s %s: %+v", in.Kind, in.Name, in)
		}
	}
	sameJSON(t, "group/support", specs["group/support"], `{"settings":{"model":"large-1","thinking":"low","vendors":["fake-a"]}}`)
	sameJSON(t, "group/billing", specs["group/billing"],
		`{"settings":{"picks":{"models":[{"model":"small-1","own_key":true},{"model":"large-1","own_key":true}]}}}`)
	sameJSON(t, "support.reply", specs["operation/support.reply"],
		`{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"low"}}`)
	sameJSON(t, "agents.plan", specs["operation/agents.plan"], `{"group":"billing","type":"chat","budget_model":"large-1",`+
		`"settings":{"model":"large-1"},"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"large-1","thinking":"high"}}]}`)
	sameJSON(t, "cheap", specs["budget/cheap"], `{"match":{"group":["support"]},"limit":5,"switch_to":"large-1",`+
		`"exempt":[{"models":["small-1","large-1"],"until":"2099-01-01T00:00:00Z"}]}`)
	sameJSON(t, "team-cap", specs["budget/team-cap"], `{"match":{"model":["small-1","large-1"]},"limit":10}`)
	sameJSON(t, "helpful", specs["judge/helpful"], `{"rubric":"helpful","kind":"classify","model":"large-1","thinking":"low"}`)
	sameJSON(t, "panel", specs["judge/panel"], `{"rubric":"helpful","kind":"classify","panel":["large-1","small-2"]}`)
	sameJSON(t, "swift", specs["family/swift"], `{"catalog_family":"acme/swift","current":"large-1","follow":"latest"}`)
	sameJSON(t, "t0", specs["override/t0"], `{"tenant":"t0","operation":"support.reply","settings":{"model":"large-1"}}`)
	sameJSON(t, "project", specs["settings/project"], `{"defaults":{"model":"large-1"}}`)
}

// TestReplaceFactsReadTheRoute: a model priced only on its route entries shows each price its sync route bills, the
// lowest in price_input and price_output, and its sync vendors by tier; a batch entry is not compared.
func TestReplaceFactsReadTheRoute(t *testing.T) {
	objs := fixture()
	objs[core.KindModel]["mid-1"] = json.RawMessage(`{"types":["chat"],"route":[` +
		`{"vendors":[{"vendor":"fake-a","vendor_model":"mid-1","price":{"input":0.1113,"output":0.4451}},` +
		`{"vendor":"fake-b","vendor_model":"mid-1","price":{"input":0.1113,"output":0.4451}}]},` +
		`{"vendors":[{"vendor":"fake-c","vendor_model":"mid-1","price":{"input":0.2,"output":0.8}},` +
		`{"vendor":"fake-c","vendor_model":"mid-1-b","lane":"batch","price":{"input":0.05,"output":0.2}}]}]}`)
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "mid-1", Refs: []string{}})
	to := p.Compare.To
	if !reflect.DeepEqual(to.Prices, []core.Price{{Input: 0.1113, Output: 0.4451}, {Input: 0.2, Output: 0.8}}) ||
		to.PriceInput != 0.1113 || to.PriceOutput != 0.4451 || !reflect.DeepEqual(to.Tiers, [][]string{{"fake-a", "fake-b"}, {"fake-c"}}) {
		t.Fatalf("mid-1's facts: %+v", to)
	}
	if from := p.Compare.From[0]; !reflect.DeepEqual(from.Prices, []core.Price{{Input: 1, Output: 2}}) ||
		!reflect.DeepEqual(from.Tiers, [][]string{{"fake-a"}, {"fake-b"}}) {
		t.Fatalf("small-1's facts: %+v", from)
	}
}

func TestPlanReplaceTicked(t *testing.T) {
	classify, helpful := "operation/support.classify#/settings/model", "judge/helpful#/model"
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{classify, helpful},
		Thinking: map[string]core.ThinkingLevel{helpful: "high"}})
	var ticked []string
	for _, r := range p.Refs {
		if r.Ticked {
			ticked = append(ticked, r.ID)
		}
		if r.ID == helpful && (r.Thinking != "minimal" || r.NewThinking != "high" || r.ThinkingNote != "") {
			t.Fatalf("asked level: %+v", r)
		}
		if r.ID == classify && r.DroppedVendors != nil {
			t.Fatalf("group support is not ticked and keeps small-1, so a call drops its vendor order on classify, which runs large-1: %+v", r)
		}
	}
	if len(p.Refs) != 16 || !slices.Equal(ticked, []string{helpful, classify}) {
		t.Fatalf("%d places, ticked %q", len(p.Refs), ticked)
	}
	specs, order := written(p.Puts(core.PutObject{}))
	if !slices.Equal(order, []string{"judge/helpful", "operation/support.classify"}) {
		t.Fatalf("puts %q", order)
	}
	sameJSON(t, "helpful", specs["judge/helpful"], `{"rubric":"helpful","kind":"classify","model":"large-1","thinking":"high"}`)
	// A follower ticked gets a model of its own, and pins the level its group's rounds to. Its group's vendor order
	// was written for small-1: a call drops it on a block that runs large-1, so there is no order to fix.
	sameJSON(t, "classify", specs["operation/support.classify"],
		`{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"low"}}`)
	if len(p.Warnings) != 0 {
		t.Fatalf("warnings %q", p.Warnings)
	}
}

func TestPlanReplaceCreates(t *testing.T) {
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-2",
		Create: &modelops.CreateOptions{Catalog: "acme/large-2"}})
	if p.Create == nil || p.Create.Catalog != "acme/large-2" || p.Create.Route[0].Vendors[0].VendorModel != "large-2" ||
		p.Compare.To.Exists || p.Compare.To.Name != "large-2" || p.Compare.To.PriceInput != 1 {
		t.Fatalf("create %+v, compare %+v", p.Create, p.Compare.To)
	}
	want := []string{"the prices and capabilities are small-1's: check them for acme/large-2",
		"fake-a and fake-b are asked for large-2, the new name, in place of small-1: give their ids for large-2 as the vendor model if they call it something else",
		"family swift follows acme/swift: the catalog may move its current model again"}
	if !slices.Equal(p.Warnings, want) {
		t.Fatalf("warnings %q", p.Warnings)
	}
	for _, r := range p.Refs {
		if r.ThinkingNote != "" || r.DroppedVendors != nil || r.Problem != "" {
			t.Fatalf("a copy of small-1 fits every place as it is: %+v", r)
		}
	}
	puts := p.Puts(core.PutObject{})
	if len(puts) != 13 || puts[0].Kind != core.KindModel || puts[0].Name != "large-2" ||
		puts[0].ExpectedVersion == nil || *puts[0].ExpectedVersion != 0 {
		t.Fatalf("%d puts, first %+v", len(puts), puts[0])
	}
}

func TestPlanReplaceProblems(t *testing.T) {
	objs := fixture()
	objs[core.KindOverride]["t0"] = json.RawMessage(`{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1","vendors":["fake-b"]}}`)
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1", "small-2"}, To: "large-1"})
	err := p.Err()
	want := "judge/panel#/panel/1: the panel would hold large-1 alone: a panel takes 2 to 5 models; " +
		"override/t0#/settings/model: large-1 is routed to none of the vendors this setting orders: fake-b"
	if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("err %v", err)
	}
	// Left out, the same places refuse nothing.
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1", "small-2"}, To: "large-1",
		Refs: []string{"operation/support.reply#/settings/model"}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestPlanReplaceRefusals(t *testing.T) {
	reply := "operation/support.reply#/settings/model"
	for _, tc := range []struct {
		req  modelops.ReplaceRequest
		want string
	}{
		{modelops.ReplaceRequest{To: "large-1"}, "from is required: the models to replace"},
		{modelops.ReplaceRequest{From: []string{"small-1"}}, "to is required: the model that takes their place"},
		{modelops.ReplaceRequest{From: []string{"small-1"}, To: "swift"}, "swift is a family: replace names models"},
		{modelops.ReplaceRequest{From: []string{"nope-9"}, To: "large-1"}, "model nope-9 does not exist"},
		{modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-1"}, "to must differ from small-1"},
		{modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Create: &modelops.CreateOptions{}},
			"model large-1 exists: leave out create"},
		{modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-2",
			Create: &modelops.CreateOptions{VendorModels: map[string]string{"fake-c": "c-1"}}},
			"create.vendor_models names fake-c, which is not in the route of small-1"},
		{modelops.ReplaceRequest{From: []string{"small-1", "small-2"}, To: "large-1", Refs: []string{"override/t9#/settings/model"}},
			"override/t9#/settings/model does not name small-1 or small-2"},
		{modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1",
			Thinking: map[string]core.ThinkingLevel{"budget/team-cap#/match/model/0": "low"}},
			"thinking for budget/team-cap#/match/model/0: it is no ticked place that sets a model and its thinking level"},
		{modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Thinking: map[string]core.ThinkingLevel{reply: "max"}},
			"thinking for " + reply + ": large-1 has no level max; it has low, medium, high"},
	} {
		objs := fixture()
		_, err := modelops.PlanReplace(objs, snapOf(t, objs), tc.req)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != tc.want {
			t.Errorf("%+v: err %v, want %q", tc.req, err, tc.want)
		}
	}
}

func TestPlanReplaceNoThinkingLevel(t *testing.T) {
	group, reply, panel := "group/support#/settings/model", "operation/support.reply#/settings/model", "judge/panel#/panel/0"
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{group, reply}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	note := "small-2 takes no thinking level: thinking is left out here"
	for _, r := range p.Refs {
		switch r.ID {
		case group, reply:
			if r.Thinking != "minimal" || r.NewThinking != "" || r.ThinkingNote != note {
				t.Fatalf("%+v", r)
			}
		case panel:
			// Not ticked, the panel still shows why it could not take small-2, and refuses nothing.
			if r.Ticked || r.Problem != "the panel would hold small-2 alone: a panel takes 2 to 5 models" {
				t.Fatalf("%+v", r)
			}
		}
	}
	specs, order := written(p.Puts(core.PutObject{}))
	if !slices.Equal(order, []string{"group/support", "operation/support.reply"}) {
		t.Fatalf("puts %q", order)
	}
	// Each block's own level is removed; small-2 is routed to fake-a only.
	sameJSON(t, "group/support", specs["group/support"], `{"settings":{"model":"small-2","vendors":["fake-a"]}}`)
	sameJSON(t, "support.reply", specs["operation/support.reply"], `{"group":"support","type":"chat","settings":{"model":"small-2"}}`)

	// Every place ticked: the panel refuses the replace and is not written, and the judge and the variant lose
	// their own levels too.
	p = plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2"})
	if err := p.Err(); err == nil || err.Error() != panel+": the panel would hold small-2 alone: a panel takes 2 to 5 models" {
		t.Fatalf("err %v", err)
	}
	specs, _ = written(p.Puts(core.PutObject{}))
	if _, ok := specs["judge/panel"]; ok {
		t.Fatalf("a panel with a problem is not written: %s", specs["judge/panel"])
	}
	sameJSON(t, "helpful", specs["judge/helpful"], `{"rubric":"helpful","kind":"classify","model":"small-2"}`)
	sameJSON(t, "agents.plan", specs["operation/agents.plan"], `{"group":"billing","type":"chat","budget_model":"small-2",`+
		`"settings":{"model":"large-1"},"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-2"}}]}`)

	// A model that declares only none has no level to send either.
	objs := fixture()
	objs[core.KindModel]["small-3"] = json.RawMessage(`{"types":["chat"],"capabilities":{"thinking_levels":["none"]},` +
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-3"}]}]}`)
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-3", Refs: []string{reply}})
	// Its group is left out and still sets minimal, so support.reply would take it: it gets none.
	for _, r := range p.Refs {
		if r.ID == reply && (r.NewThinking != "none" ||
			r.ThinkingNote != "small-3 has only none: thinking is set to none here, where it would take minimal from above") {
			t.Fatalf("%+v", r)
		}
	}
	// A judge inherits nothing: on small-3 its own level is left out, and the note says small-3 has only none.
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-3", Refs: []string{"judge/helpful#/model"}})
	judged := false
	for _, r := range p.Refs {
		if r.ID == "judge/helpful#/model" {
			judged = true
			if r.NewThinking != "" || r.ThinkingNote != "small-3 has only none: thinking is left out here" {
				t.Fatalf("%+v", r)
			}
		}
	}
	if !judged {
		t.Fatalf("no judge/helpful#/model in %+v", p.Refs)
	}

	_, err := modelops.PlanReplace(fixture(), snapOf(t, fixture()), modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2",
		Thinking: map[string]core.ThinkingLevel{reply: "low"}})
	if want := "thinking for " + reply + ": small-2 has no level low; it takes none"; err == nil || err.Error() != want {
		t.Fatalf("err %v, want %q", err, want)
	}
}

// TestPlanReplaceNoneWhereALevelIsInherited: on a model with no thinking control, an operation's block that would take
// a level from above gets none, which says what its calls get, and a variant on a model of its own keeps the level it
// ran.
func TestPlanReplaceNoneWhereALevelIsInherited(t *testing.T) {
	reply := "operation/support.reply#/settings/model"
	// support.reply alone: its own minimal goes, and its group still sets minimal, so it gets none.
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{reply}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	note := "small-2 takes no thinking level: thinking is set to none here, where it would take minimal from above"
	for _, r := range p.Refs {
		if r.ID == reply && (r.Thinking != "minimal" || r.NewThinking != "none" || r.ThinkingNote != note) {
			t.Fatalf("%+v", r)
		}
	}
	specs, _ := written(p.Puts(core.PutObject{}))
	sameJSON(t, "support.reply", specs["operation/support.reply"], `{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"none"}}`)

	// An operation that sets no level, with a variant on a model of its own that sets none either.
	objs := fixture()
	objs[core.KindOperation]["support.reply"] = json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1"},` +
		`"variants":[{"name":"a","weight":50},{"name":"big","weight":50,"settings":{"model":"large-1"}}]}`)
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{reply}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Refs {
		if r.ID == reply && (r.Thinking != "minimal" || r.NewThinking != "none" || r.ThinkingNote != note) {
			t.Fatalf("%+v", r)
		}
	}
	specs, _ = written(p.Puts(core.PutObject{}))
	sameJSON(t, "support.reply", specs["operation/support.reply"], `{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"none"},`+
		`"variants":[{"name":"a","weight":50},{"name":"big","weight":50,"settings":{"model":"large-1","thinking":"minimal"}}]}`)
	if slices.ContainsFunc(p.Warnings, func(w string) bool { return strings.Contains(w, "variants/1") }) {
		t.Fatalf("a kept level is no moved level: %q", p.Warnings)
	}

	// A variant on a model of its own is planned too: variant b of agents.plan moves to small-2 and its own high
	// goes; agents.plan itself sets no level and nothing above it does, so nothing is left to take and it is removed.
	plan2 := "operation/agents.plan#/variants/1/settings/model"
	p = plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{plan2}})
	for _, r := range p.Refs {
		if r.ID == plan2 && (r.NewThinking != "" || r.ThinkingNote != "small-2 takes no thinking level: thinking is left out here") {
			t.Fatalf("%+v", r)
		}
	}
	// With agents.plan's own settings at medium, the variant would take medium from it: it gets none.
	objs = fixture()
	objs[core.KindOperation]["agents.plan"] = json.RawMessage(`{"group":"billing","type":"chat","settings":{"model":"large-1","thinking":"medium"},` +
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-1","thinking":"high"}}]}`)
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{plan2}})
	for _, r := range p.Refs {
		if r.ID == plan2 && (r.NewThinking != "none" ||
			r.ThinkingNote != "small-2 takes no thinking level: thinking is set to none here, where it would take medium from above") {
			t.Fatalf("%+v", r)
		}
	}
	specs, _ = written(p.Puts(core.PutObject{}))
	sameJSON(t, "agents.plan", specs["operation/agents.plan"], `{"group":"billing","type":"chat","settings":{"model":"large-1","thinking":"medium"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-2","thinking":"none"}}]}`)

	// A group keeps today's removal: it reaches other models.
	group := "group/support#/settings/model"
	objs = fixture()
	objs[core.KindSettings]["project"] = json.RawMessage(`{"defaults":{"model":"small-1","thinking":"low"}}`)
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{group}})
	for _, r := range p.Refs {
		if r.ID == group && (r.NewThinking != "" || r.ThinkingNote != "small-2 takes no thinking level: thinking is left out here") {
			t.Fatalf("%+v", r)
		}
	}
	specs, _ = written(p.Puts(core.PutObject{}))
	sameJSON(t, "group/support", specs["group/support"], `{"settings":{"model":"small-2","vendors":["fake-a"]}}`)
}

// TestPlanReplaceNoneOnlyForAnOperation: an override and a judge inherit nothing here, so on a model with no thinking
// control they lose their level as before, though the operation above the override sets one. A variant of an
// operation the plan leaves alone is warned of, not pinned, and a variant already on To takes the none above it.
func TestPlanReplaceNoneOnlyForAnOperation(t *testing.T) {
	objs := fixture()
	objs[core.KindOverride]["t0"] = json.RawMessage(`{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1","thinking":"high"}}`)
	override, judge := "override/t0#/settings/model", "judge/helpful#/model"
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{override, judge}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Refs {
		if (r.ID == override || r.ID == judge) && (r.NewThinking != "" || r.ThinkingNote != "small-2 takes no thinking level: thinking is left out here") {
			t.Fatalf("%+v", r)
		}
	}
	specs, _ := written(p.Puts(core.PutObject{}))
	sameJSON(t, "t0", specs["override/t0"], `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-2"}}`)
	sameJSON(t, "helpful", specs["judge/helpful"], `{"rubric":"helpful","kind":"classify","model":"small-2"}`)

	// Only the group moves: support.classify is left out, so its variant on a model of its own keeps no level of
	// its own and is warned of instead.
	objs = fixture()
	objs[core.KindOperation]["support.classify"] = json.RawMessage(`{"group":"support","type":"chat",` +
		`"variants":[{"name":"a","weight":50},{"name":"big","weight":50,"settings":{"model":"large-1"}}]}`)
	group := "group/support#/settings/model"
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{group}})
	specs, _ = written(p.Puts(core.PutObject{}))
	if _, ok := specs["operation/support.classify"]; ok {
		t.Fatalf("support.classify is left out, but written: %s", specs["operation/support.classify"])
	}
	warn := "operation/support.classify#/variants/1/settings/thinking: it runs large-1 and inherits its thinking level, which moves from minimal to no level"
	if !slices.Contains(p.Warnings, warn) {
		t.Fatalf("warnings %q, want %q", p.Warnings, warn)
	}

	// A variant already on To sets no level: it takes the none its operation now holds, as nothing pins it.
	objs = fixture()
	objs[core.KindOperation]["support.reply"] = json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"minimal"},` +
		`"variants":[{"name":"a","weight":50},{"name":"on-to","weight":50,"settings":{"model":"small-2"}}]}`)
	reply := "operation/support.reply#/settings/model"
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{reply}})
	specs, _ = written(p.Puts(core.PutObject{}))
	sameJSON(t, "support.reply", specs["operation/support.reply"], `{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"none"},`+
		`"variants":[{"name":"a","weight":50},{"name":"on-to","weight":50,"settings":{"model":"small-2"}}]}`)
}

func TestPlanReplaceNothingTicked(t *testing.T) {
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{}})
	for _, r := range p.Refs {
		if r.Ticked {
			t.Fatalf("an empty list ticks nothing: %+v", r)
		}
	}
	if puts := p.Puts(core.PutObject{}); len(p.Refs) != 16 || len(puts) != 0 || len(p.Warnings) != 0 || p.Err() != nil {
		t.Fatalf("%d places, puts %+v, warnings %q, err %v", len(p.Refs), puts, p.Warnings, p.Err())
	}
	// With a model to add, that model is the only write.
	p = plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-2", Refs: []string{}})
	if puts := p.Puts(core.PutObject{}); len(puts) != 1 || puts[0].Kind != core.KindModel || puts[0].Name != "large-2" {
		t.Fatalf("puts %+v", puts)
	}
}

func TestPlanReplaceFromTwice(t *testing.T) {
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1", "small-1"}, To: "large-1"})
	if len(p.Compare.From) != 1 || len(p.Refs) != 16 {
		t.Fatalf("%d models compared, %d places", len(p.Compare.From), len(p.Refs))
	}
}

func TestPlanReplaceExcludeLists(t *testing.T) {
	objs := fixture()
	objs[core.KindBudget]["spare"] = json.RawMessage(`{"match":{"group":["support"]},"exclude":{"model":["small-1"]},"limit":3}`)
	objs[core.KindRateLimit]["slow"] = json.RawMessage(`{"match":{"group":["support"]},"exclude":{"model":["small-1"]},"rpm":5}`)
	budget, limit := "budget/spare#/exclude/model/0", "rate_limit/slow#/exclude/model/0"
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{budget, limit}})
	for _, r := range p.Refs {
		if (r.ID == budget && r.Role != "budget_exclude") || (r.ID == limit && r.Role != "rate_limit_exclude") || (r.Ticked && r.Action != "add") {
			t.Fatalf("%+v", r)
		}
	}
	specs, order := written(p.Puts(core.PutObject{}))
	if !slices.Equal(order, []string{"budget/spare", "rate_limit/slow"}) {
		t.Fatalf("puts %q", order)
	}
	sameJSON(t, "spare", specs["budget/spare"], `{"match":{"group":["support"]},"exclude":{"model":["small-1","large-1"]},"limit":3}`)
	sameJSON(t, "slow", specs["rate_limit/slow"], `{"match":{"group":["support"]},"exclude":{"model":["small-1","large-1"]},"rpm":5}`)
}

func TestPlanReplaceListsAndInheritance(t *testing.T) {
	objs := fixture()
	objs[core.KindRateLimit]["reply-rpm"] = json.RawMessage(`{"match":{"model":["small-1","small-2"]},"rpm":5}`)
	objs[core.KindJudge]["panel"] = json.RawMessage(`{"rubric":"helpful","kind":"classify","panel":["small-1","large-1","small-2"]}`)
	objs[core.KindOperation]["agents.plan"] = json.RawMessage(`{"group":"billing","type":"chat","settings":{"model":"large-1","thinking":"minimal"},` +
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-1"}}]}`)
	variant := "operation/agents.plan#/variants/1/settings/model"
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1", "small-2"}, To: "large-1", Refs: []string{variant,
		"rate_limit/reply-rpm#/match/model/0", "rate_limit/reply-rpm#/match/model/1"}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Refs {
		if r.ID == variant &&
			(r.Thinking != "minimal" || r.NewThinking != "low" || r.ThinkingNote != "minimal is not a level of large-1: it will use low") {
			t.Fatalf("a variant runs its operation's level: %+v", r)
		}
	}
	specs, order := written(p.Puts(core.PutObject{}))
	if !slices.Equal(order, []string{"operation/agents.plan", "rate_limit/reply-rpm"}) {
		t.Fatalf("puts %q", order)
	}
	// Two models of one list add large-1 once.
	sameJSON(t, "reply-rpm", specs["rate_limit/reply-rpm"], `{"match":{"model":["small-1","small-2","large-1"]},"rpm":5}`)
	// The variant pins the level its operation's would round to.
	sameJSON(t, "agents.plan", specs["operation/agents.plan"], `{"group":"billing","type":"chat","settings":{"model":"large-1","thinking":"minimal"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"large-1","thinking":"low"}}]}`)

	// A second large-1 in the panel is dropped.
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{"judge/panel#/panel/0"}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	specs, _ = written(p.Puts(core.PutObject{}))
	sameJSON(t, "panel", specs["judge/panel"], `{"rubric":"helpful","kind":"classify","panel":["large-1","small-2"]}`)
}

// A call keeps a vendor order it inherits only while the block runs the model the order was written for
// (core.MergeSettings drops it on a change of model). So a block that moves to To while the block above it keeps
// another model inherits no order: there is nothing to drop, nothing to pin and nothing to refuse.
func TestPlanReplaceInheritedVendorsOfAnotherModel(t *testing.T) {
	reply := "operation/support.reply#/settings/model"
	for _, order := range []string{`["fake-b"]`, `["fake-b","fake-a"]`} {
		objs := fixture()
		objs[core.KindGroup]["support"] = json.RawMessage(`{"settings":{"model":"small-1","thinking":"minimal","vendors":` + order + `}}`)
		p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{reply}})
		if err := p.Err(); err != nil {
			t.Fatalf("group order %s: %v", order, err)
		}
		for _, r := range p.Refs {
			if r.ID == reply && (r.DroppedVendors != nil || r.Problem != "") {
				t.Fatalf("group order %s: %+v", order, r)
			}
		}
		if len(p.Warnings) != 0 {
			t.Fatalf("group order %s: warnings %q", order, p.Warnings)
		}
		specs, puts := written(p.Puts(core.PutObject{}))
		if !slices.Equal(puts, []string{"operation/support.reply"}) {
			t.Fatalf("group order %s: puts %q", order, puts)
		}
		sameJSON(t, "support.reply", specs["operation/support.reply"],
			`{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"low"}}`)
	}

	// The block's own order is still checked: an operation's warning names no operations below it.
	objs := fixture()
	objs[core.KindOperation]["support.reply"] = json.RawMessage(`{"group":"support","type":"chat",` +
		`"settings":{"model":"small-1","thinking":"minimal","vendors":["fake-b","fake-a"]}}`)
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{reply}})
	if want := []string{reply + ": large-1 is not routed to fake-b: the vendor order here is now fake-a"}; !slices.Equal(p.Warnings, want) {
		t.Fatalf("warnings %q", p.Warnings)
	}
	specs, _ := written(p.Puts(core.PutObject{}))
	sameJSON(t, "support.reply", specs["operation/support.reply"],
		`{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"low","vendors":["fake-a"]}}`)
}

// A block that runs the same model as the block above it keeps taking that block's level and vendor order as the
// replace leaves them, so it holds neither as its own.
func TestPlanReplaceFollowerOfTickedGroup(t *testing.T) {
	group, classify := "group/support#/settings/model", "operation/support.classify#/settings/model"
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{group, classify}})
	for _, r := range p.Refs {
		if r.ID == classify && (r.DroppedVendors != nil || r.Thinking != "minimal" || r.NewThinking != "low") {
			t.Fatalf("%+v", r)
		}
	}
	specs, order := written(p.Puts(core.PutObject{}))
	if !slices.Equal(order, []string{"group/support", "operation/support.classify"}) {
		t.Fatalf("puts %q", order)
	}
	sameJSON(t, "classify", specs["operation/support.classify"], `{"group":"support","type":"chat","settings":{"model":"large-1"}}`)
	sameJSON(t, "group/support", specs["group/support"], `{"settings":{"model":"large-1","thinking":"low","vendors":["fake-a"]}}`)

	// A level asked for a follows row is taken only when the row is ticked.
	_, err := modelops.PlanReplace(fixture(), snapOf(t, fixture()), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1",
		Thinking: map[string]core.ThinkingLevel{classify: "high"}})
	if want := "thinking for " + classify + ": it is no ticked place that sets a model and its thinking level"; err == nil || err.Error() != want {
		t.Fatalf("err %v", err)
	}
	p = plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{group, classify},
		Thinking: map[string]core.ThinkingLevel{classify: "high"}})
	specs, _ = written(p.Puts(core.PutObject{}))
	sameJSON(t, "classify", specs["operation/support.classify"],
		`{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"high"}}`)
}

// A block the replace leaves on another model, with no level of its own, takes the level a replaced group writes:
// the plan says so, and leaves the block as it is.
func TestPlanReplaceWarnsInheritedLevel(t *testing.T) {
	group := "group/support#/settings/model"
	objsWith := func(embedModel string) refs.Objects {
		objs := fixture()
		objs[core.KindOperation]["search.embed"] = json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"` + embedModel + `"}}`)
		objs[core.KindOperation]["support.reply"] = json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
		return objs
	}
	p := plan(t, objsWith("small-2"), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{group}})
	want := []string{
		group + ": large-1 is not routed to fake-b: the vendor order here is now fake-a, and every operation below it that sets no vendor order takes it",
		"operation/search.embed#/settings/thinking: it runs small-2 and inherits its thinking level, which moves from minimal to low",
		// support.reply is left out: it keeps small-1, and the level it takes from its group.
		"operation/support.reply#/settings/thinking: it runs small-1 and inherits its thinking level, which moves from minimal to low",
	}
	if !slices.Equal(p.Warnings, want) {
		t.Fatalf("warnings %q", p.Warnings)
	}
	if _, order := written(p.Puts(core.PutObject{})); !slices.Equal(order, []string{"group/support"}) {
		t.Fatalf("puts %q", order)
	}

	// To takes no level: the group's own level is removed, and the blocks below it on other models lose the one they
	// took. A block on To is not named: To sends no level either way.
	objs := objsWith("large-1")
	objs[core.KindOperation]["agents.plan"] = json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-2"}}`)
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "small-2", Refs: []string{group}})
	want = []string{
		group + ": small-2 is not routed to fake-b: the vendor order here is now fake-a, and every operation below it that sets no vendor order takes it",
		"operation/search.embed#/settings/thinking: it runs large-1 and inherits its thinking level, which moves from minimal to no level",
		"operation/support.reply#/settings/thinking: it runs small-1 and inherits its thinking level, which moves from minimal to no level",
	}
	if !slices.Equal(p.Warnings, want) {
		t.Fatalf("warnings %q", p.Warnings)
	}

	// Left out, the group changes nothing below it.
	p = plan(t, objsWith("small-2"), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1",
		Refs: []string{"operation/support.reply#/settings/model"}})
	if len(p.Warnings) != 0 {
		t.Fatalf("warnings %q", p.Warnings)
	}
}

// Every from model is looked up before to is compared with them, as the refusals are listed.
func TestPlanReplaceRefusalOrder(t *testing.T) {
	objs := fixture()
	_, err := modelops.PlanReplace(objs, snapOf(t, objs), modelops.ReplaceRequest{From: []string{"small-1", "nope-9"}, To: "small-1"})
	if want := "model nope-9 does not exist"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("err %v, want %q", err, want)
	}
}

// The added model takes create's vendor ids, and its put is a model spec the store decodes.
func TestPlanReplaceCreatesWithVendorModels(t *testing.T) {
	p := plan(t, fixture(), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-2",
		Create: &modelops.CreateOptions{VendorModels: map[string]string{"fake-b": "large-2-b"}}})
	puts := p.Puts(core.PutObject{Project: "demo"})
	spec, err := core.DecodeSpec(core.KindModel, puts[0].Spec)
	if err != nil {
		t.Fatalf("%v in %s", err, puts[0].Spec)
	}
	m := spec.(*core.ModelSpec)
	if puts[0].Name != "large-2" || puts[0].Project != "demo" || m.Route[0].Vendors[0].VendorModel != "large-2" ||
		m.Route[1].Vendors[0].VendorModel != "large-2-b" || !slices.Equal(p.Compare.To.Vendors, []string{"fake-a", "fake-b"}) {
		t.Fatalf("put %s %s, compare %+v", puts[0].Name, puts[0].Spec, p.Compare.To)
	}
	// No catalog given: fake-a is renamed, and the family follows the catalog.
	if want := []string{"fake-a is asked for large-2, the new name, in place of small-1: give its id for large-2 as the vendor model if fake-a calls it something else",
		"family swift follows acme/swift: the catalog may move its current model again"}; !slices.Equal(p.Warnings, want) {
		t.Fatalf("warnings %q", p.Warnings)
	}
}

// An operation left out that follows a ticked default, with its own vendor order naming a vendor To lacks, blocks the
// plan; ticked too, it takes To with the vendors that fit.
func TestPlanReplaceFollowerThatBlocks(t *testing.T) {
	objs := fixture()
	objs[core.KindOperation]["support.classify"] = json.RawMessage(`{"group":"support","type":"chat","settings":{"vendors":["fake-a","fake-b"]}}`)
	group, classify := "group/support#/settings/model", "operation/support.classify#/settings/model"
	want := "it takes its model from group support, which moves to large-1, and its vendor order names fake-b, " +
		"which large-1 is not routed to; change it too, so it keeps only the vendors large-1 is routed to, or leave group support out"

	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{group}})
	i := slices.IndexFunc(p.Refs, func(r modelops.ReplaceRef) bool { return r.ID == classify })
	if i < 0 || p.Refs[i].Ticked || p.Refs[i].Problem != want {
		t.Fatalf("classify %+v", p.Refs)
	}
	if err := p.Err(); err == nil || err.Error() != classify+": "+want {
		t.Fatalf("err %v", err)
	}

	// Its default left out, nothing moves it: no problem, no refusal.
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{"operation/support.reply#/settings/model"}})
	if i := slices.IndexFunc(p.Refs, func(r modelops.ReplaceRef) bool { return r.ID == classify }); i < 0 || p.Refs[i].Problem != "" || p.Err() != nil {
		t.Fatalf("default left out: %+v, err %v", p.Refs, p.Err())
	}

	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{group, classify}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	specs, _ := written(p.Puts(core.PutObject{}))
	sameJSON(t, "classify", specs["operation/support.classify"], `{"group":"support","type":"chat","settings":{"model":"large-1","vendors":["fake-a"]}}`)

	// An operation in group unsorted runs the model a call names, so the store leaves its order alone, and so does
	// the plan.
	objs[core.KindOperation]["search.embed"] = json.RawMessage(`{"group":"unsorted","type":"chat","settings":{"vendors":["fake-a","fake-b"]}}`)
	p = plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{"settings/project#/defaults/model"}})
	embed := "operation/search.embed#/settings/model"
	if i := slices.IndexFunc(p.Refs, func(r modelops.ReplaceRef) bool { return r.ID == embed }); i < 0 || p.Refs[i].Problem != "" || p.Err() != nil {
		t.Fatalf("unsorted: %+v, err %v", p.Refs, p.Err())
	}
}

// An operation that follows the project default through a group with no model of its own, and takes its vendor
// order from that group, does not block: the order the moved default breaks is the group's, which the store names.
// One that orders vendors itself does, in the project default's words.
func TestPlanReplaceFollowerOfTheProjectDefault(t *testing.T) {
	objs := fixture()
	objs[core.KindGroup]["billing"] = json.RawMessage(`{"settings":{"vendors":["fake-a","fake-b"]}}`)
	project, embed := "settings/project#/defaults/model", "operation/search.embed#/settings/model"
	req := modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-1", Refs: []string{project}}

	p := plan(t, objs, req)
	i := slices.IndexFunc(p.Refs, func(r modelops.ReplaceRef) bool { return r.ID == embed })
	if i < 0 || p.Refs[i].Role != "follows" || p.Refs[i].Problem != "" || p.Err() != nil {
		t.Fatalf("inherited order: %+v, err %v", p.Refs, p.Err())
	}

	objs[core.KindGroup]["billing"] = json.RawMessage(`{"settings":{"vendors":["fake-b"]}}`)
	p = plan(t, objs, req)
	if p.Err() != nil {
		t.Fatalf("inherited order, no vendor fits: err %v", p.Err())
	}

	objs[core.KindGroup]["billing"] = json.RawMessage(`{}`)
	objs[core.KindOperation]["search.embed"] = json.RawMessage(`{"group":"billing","type":"chat","settings":{"vendors":["fake-b","fake-a"]}}`)
	want := embed + ": it takes its model from the project default, which moves to large-1, and its vendor order names fake-b, " +
		"which large-1 is not routed to; change it too, so it keeps only the vendors large-1 is routed to, or leave the project default out"
	if err := plan(t, objs, req).Err(); err == nil || err.Error() != want {
		t.Fatalf("own order: err %v, want %q", err, want)
	}
}

// TestPlanReplaceLevelsOfTheRoute: To's levels are those its route entries take (thinking.LevelsOf), as the store's
// refusal, the levels route and the model page count them, not its own capabilities alone.
func TestPlanReplaceLevelsOfTheRoute(t *testing.T) {
	reply := "operation/support.reply#/settings/model"
	objs := fixture()
	// large-2 declares no level itself; its one entry's own capabilities have minimal and high.
	objs[core.KindModel]["large-2"] = json.RawMessage(`{"types":["chat"],"price":{"input":3,"output":15},` +
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-2","capabilities":{"thinking_levels":["minimal","high"]}}]}]}`)
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-2", Refs: []string{reply}})
	if got := p.Compare.To.ThinkingLevels; !slices.Equal(got, []core.ThinkingLevel{"minimal", "high"}) {
		t.Fatalf("to levels %v", got)
	}
	for _, r := range p.Refs {
		if r.ID == reply && (r.NewThinking != "minimal" || r.ThinkingNote != "") {
			t.Fatalf("support.reply keeps minimal, which large-2's entry takes: %+v", r)
		}
	}
	if _, err := modelops.PlanReplace(objs, snapOf(t, objs), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-2",
		Thinking: map[string]core.ThinkingLevel{reply: "high"}}); err != nil {
		t.Fatalf("high is a level of large-2's entry: %v", err)
	}

	// The reverse: large-3 declares max, but its only entry's own capabilities lack it, so max is no level of it.
	objs[core.KindModel]["large-3"] = json.RawMessage(`{"types":["chat"],"capabilities":{"thinking_levels":["low","max"]},` +
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-3","capabilities":{"thinking_levels":["low"]}}]}]}`)
	_, err := modelops.PlanReplace(objs, snapOf(t, objs), modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-3",
		Thinking: map[string]core.ThinkingLevel{reply: "max"}})
	if want := "thinking for " + reply + ": large-3 has no level max; it has low"; err == nil || err.Error() != want {
		t.Fatalf("err %v, want %q", err, want)
	}
}

// TestPlanReplaceRoundsToTheRouteLevels: a level To declares but no route entry takes is no level of To, so a block
// that runs it rounds to the nearest level an entry takes, and the write pins that level, instead of keeping a level
// the store then refuses.
func TestPlanReplaceRoundsToTheRouteLevels(t *testing.T) {
	variant := "operation/agents.plan#/variants/1/settings/model"
	objs := fixture()
	// large-3 declares low and high, but its only entry's own capabilities have low alone.
	objs[core.KindModel]["large-3"] = json.RawMessage(`{"types":["chat"],"capabilities":{"thinking_levels":["low","high"]},` +
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-3","capabilities":{"thinking_levels":["low"]}}]}]}`)
	p := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "large-3", Refs: []string{variant}})
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	if got := p.Compare.To.ThinkingLevels; !slices.Equal(got, []core.ThinkingLevel{"low"}) {
		t.Fatalf("to levels %v, want [low]", got)
	}
	found := false
	for _, r := range p.Refs {
		if r.ID == variant {
			found = true
			if r.Thinking != "high" || r.NewThinking != "low" || r.ThinkingNote != "high is not a level of large-3: it will use low" {
				t.Fatalf("variant b runs high, which no entry of large-3 takes: %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("no ref %s in %+v", variant, p.Refs)
	}
	specs, _ := written(p.Puts(core.PutObject{}))
	sameJSON(t, "agents.plan", specs["operation/agents.plan"], `{"group":"billing","type":"chat","budget_model":"small-1","settings":{"model":"large-1"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"large-3","thinking":"low"}}]}`)
}
