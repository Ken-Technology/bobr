// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// tlPut writes one object of demo and answers it.
func tlPut(t *testing.T, st *store.PG, kind core.Kind, name, spec string) *core.Object {
	t.Helper()
	obj, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
	return obj
}

// tlModel is a chat model on fake-a that takes levels.
func tlModel(levels ...string) string {
	b, _ := json.Marshal(levels)
	return `{"types":["chat"],"capabilities":{"thinking_levels":` + string(b) + `},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`
}

func TestThinkingLevelKind(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	tlPut(t, st, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	tlPut(t, st, core.KindModel, "small-1", tlModel("low", "high"))
	tlPut(t, st, core.KindFamily, "small", `{"catalog_family":"acme/small","current":"small-1"}`)
	tlPut(t, st, core.KindGroup, "support", `{}`)
	tlPut(t, st, core.KindGroup, "agents", `{}`)
	tlPut(t, st, core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"high"}}`)
	tlPut(t, st, core.KindOperation, "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"}}`)
	tlPut(t, st, core.KindOperation, "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"},
		"variants":[{"name":"a","weight":50,"settings":{"thinking":"high"}},{"name":"b","weight":50,"settings":{"thinking":"high"}}]}`)
	tlPut(t, st, core.KindOperation, "agents.plan", `{"group":"agents","type":"chat","settings":{"model":"small","thinking":"high"}}`)
	tlPut(t, st, core.KindOverride, "pin-t1", `{"tenant":"t-1","settings":{"model":"small-1","thinking":"high"}}`)
	// small-1 loses high, and the settings that ask for it stay as they are.
	model := tlPut(t, st, core.KindModel, "small-1", tlModel("low", "medium"))

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]core.InboxItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	want := []string{"thinking_level:agents.plan:small-1:high", "thinking_level:override/pin-t1:small-1:high",
		"thinking_level:support.draft:small-1:high", "thinking_level:support.reply:small-1:high"}
	got := make([]string, 0, len(byID))
	for id := range byID {
		got = append(got, id)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) || len(items) != len(want) {
		t.Fatalf("ids %v (%d items), want %v: the variants of support.draft fold into one item", got, len(items), want)
	}
	reply := byID["thinking_level:support.reply:small-1:high"]
	if reply.Kind != core.InboxThinkingLevel ||
		reply.Title != "support.reply asks for thinking level high, which small-1 does not take. Calls are sent medium instead." ||
		reply.Subject != (core.InboxRef{Kind: "operation", Name: "support.reply"}) || reply.Model != "small-1" ||
		!reply.CreatedAt.Equal(model.UpdatedAt) ||
		!slices.Equal(reply.Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}, {Kind: "model", Name: "small-1"}}) ||
		!slices.Equal(reply.Actions, []string{core.InboxActFixLevels, core.InboxActDismiss}) {
		t.Fatalf("support.reply %+v", reply)
	}
	pin := byID["thinking_level:override/pin-t1:small-1:high"]
	if !strings.HasPrefix(pin.Title, "The override pin-t1 asks for thinking level high, which small-1 does not take.") ||
		pin.Subject != (core.InboxRef{Kind: "override", Name: "pin-t1"}) ||
		!slices.Equal(pin.Touches, []core.InboxRef{{Kind: "override", Name: "pin-t1"}, {Kind: "model", Name: "small-1"}}) {
		t.Fatalf("pin-t1 %+v", pin)
	}
	plan := byID["thinking_level:agents.plan:small-1:high"]
	if !slices.Equal(plan.Touches, []core.InboxRef{{Kind: "operation", Name: "agents.plan"}, {Kind: "model", Name: "small-1"},
		{Kind: "family", Name: "small"}}) || plan.Model != "small-1" {
		t.Fatalf("agents.plan, which names family small: %+v", plan)
	}

	// The setting changes after its model did: created_at is the setting's change.
	op := tlPut(t, st, core.KindOperation, "support.reply", `{"group":"support","type":"chat","sensitive":true,
		"settings":{"model":"small-1","thinking":"high"}}`)
	items, err = thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.ID == "thinking_level:support.reply:small-1:high" && !it.CreatedAt.Equal(op.UpdatedAt) {
			t.Fatalf("created_at %v, want the operation's %v", it.CreatedAt, op.UpdatedAt)
		}
	}
}

func TestThinkingSentText(t *testing.T) {
	for _, c := range []struct {
		sent []thinking.Sent
		want string
	}{
		{nil, ""},
		{[]thinking.Sent{{Vendor: "fake-a", Level: "medium"}, {Vendor: "fake-b", Level: "medium"}}, " Calls are sent medium instead."},
		{[]thinking.Sent{{Vendor: "fake-a", Level: "medium"}, {Vendor: "fake-b", Level: "low"}}, " Calls are sent medium or low instead."},
		{[]thinking.Sent{{Vendor: "fake-a", Level: ""}}, " Calls are sent no thinking level instead."},
	} {
		if got := tlSentText(c.sent); got != c.want {
			t.Errorf("tlSentText(%+v) = %q, want %q", c.sent, got, c.want)
		}
	}
}

// tlProject makes project demo with vendor fake-a on a fresh store.
func tlProject(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(context.Background(), "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	tlPut(t, st, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	return st
}

// An item about a level the setting only takes from above it says where the level comes from; a setting's own level
// is one it asks for.
func TestThinkingLevelSaysAnInheritedLevel(t *testing.T) {
	st := tlProject(t)
	ctx := context.Background()
	tlPut(t, st, core.KindModel, "small-1", tlModel("medium"))
	tlPut(t, st, core.KindSettings, "project", `{"defaults":{"thinking":"low"}}`)
	tlPut(t, st, core.KindGroup, "support", `{"settings":{"model":"small-1"}}`)
	tlPut(t, st, core.KindGroup, "agents", `{}`)
	tlPut(t, st, core.KindOperation, "support.classify", `{"group":"support","type":"chat"}`)
	tlPut(t, st, core.KindOperation, "agents.plan", `{"group":"agents","type":"chat","settings":{"thinking":"high"}}`)
	tlPut(t, st, core.KindOverride, "pin-t1", `{"tenant":"t-1","operation":"agents.plan","settings":{"model":"small-1"}}`)

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]core.InboxItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	for id, want := range map[string]string{
		"thinking_level:support.classify:small-1:low": "support.classify takes thinking level low from the project defaults, which small-1 does not take. " +
			"Calls are sent medium instead.",
		"thinking_level:override/pin-t1:small-1:high": "The override pin-t1 takes thinking level high from operation agents.plan, " +
			"which small-1 does not take. Calls are sent medium instead.",
	} {
		if got := byID[id].Title; got != want {
			t.Errorf("%s: title %q, want %q", id, got, want)
		}
	}
	if len(items) != 2 {
		t.Fatalf("items %+v, want two", items)
	}
}

// An item that folds a variant taking the level from above with one that sets it itself says the operation asks for
// it, whichever variant comes first: the level is not only inherited.
func TestThinkingLevelFoldAsksWhenOneVariantSetsTheLevel(t *testing.T) {
	st := tlProject(t)
	ctx := context.Background()
	tlPut(t, st, core.KindModel, "small-1", tlModel("low"))
	tlPut(t, st, core.KindSettings, "project", `{"defaults":{"thinking":"low"}}`)
	tlPut(t, st, core.KindGroup, "support", `{}`)
	// Variant a takes the project's low, variant b sets low itself; then small-1 loses low.
	tlPut(t, st, core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"thinking":"low"}}]}`)
	tlPut(t, st, core.KindModel, "small-1", tlModel("medium"))

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := "support.reply asks for thinking level low, which small-1 does not take. Calls are sent medium instead."
	if len(items) != 1 || items[0].Title != want {
		t.Fatalf("items %+v, want one titled %q", items, want)
	}
}

// A level a setting only inherits raises no item on a model with no thinking control: no level reaches that model
// whatever is asked, and the setting asks for nothing itself, so an embedding operation under project defaults that
// set a level is no task. A level the setting sets itself still raises one, and so does an inherited level on a model
// whose only level is none.
func TestThinkingLevelNoInheritedItemWithoutThinkingControl(t *testing.T) {
	st := tlProject(t)
	ctx := context.Background()
	tlPut(t, st, core.KindModel, "embed-1", `{"types":["embedding"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"embed-1"}]}]}`)
	tlPut(t, st, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
	tlPut(t, st, core.KindModel, "large-1", tlModel("low", "high"))
	tlPut(t, st, core.KindModel, "off-1", tlModel("none"))
	tlPut(t, st, core.KindSettings, "project", `{"defaults":{"thinking":"low"}}`)
	tlPut(t, st, core.KindGroup, "search", `{}`)
	tlPut(t, st, core.KindGroup, "support", `{}`)
	tlPut(t, st, core.KindOperation, "search.embed", `{"group":"search","type":"embedding","settings":{"model":"embed-1"}}`)
	tlPut(t, st, core.KindOperation, "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	tlPut(t, st, core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"high"}}`)
	tlPut(t, st, core.KindOperation, "agents.plan", `{"group":"support","type":"chat","settings":{"model":"off-1"}}`)
	// large-1 loses its levels: support.reply's own high is no longer sent.
	tlPut(t, st, core.KindModel, "large-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.ID] = it.Title
	}
	want := map[string]string{
		"thinking_level:support.reply:large-1:high": "support.reply asks for thinking level high, which large-1 does not take. " +
			"Calls are sent no thinking level instead.",
		"thinking_level:agents.plan:off-1:low": "agents.plan takes thinking level low from the project defaults, which off-1 does not take. " +
			"Calls are sent no thinking level instead.",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
}

// A variant that runs its own model with no thinking control and takes its operation's own level still raises an
// item: that level is the operation's, so the operation asks for it. So does an override with its own model that
// sets a level itself; one that only takes its operation's level raises none.
func TestThinkingLevelOperationsOwnLevelOnAVariantStillRaises(t *testing.T) {
	st := tlProject(t)
	ctx := context.Background()
	tlPut(t, st, core.KindModel, "small-1", tlModel("low"))
	tlPut(t, st, core.KindModel, "mid-1", tlModel("low"))
	tlPut(t, st, core.KindGroup, "support", `{}`)
	tlPut(t, st, core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"mid-1"}}]}`)
	tlPut(t, st, core.KindOverride, "pin-t1", `{"tenant":"t-1","operation":"support.reply","settings":{"model":"mid-1","thinking":"low"}}`)
	tlPut(t, st, core.KindOverride, "pin-t2", `{"tenant":"t-2","operation":"support.reply","settings":{"model":"mid-1"}}`)
	// mid-1 loses its levels.
	tlPut(t, st, core.KindModel, "mid-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"mid-1"}]}]}`)

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.ID] = it.Title
	}
	want := map[string]string{
		"thinking_level:support.reply:mid-1:low": "support.reply asks for thinking level low, which mid-1 does not take. " +
			"Calls are sent no thinking level instead.",
		"thinking_level:override/pin-t1:mid-1:low": "The override pin-t1 asks for thinking level low, which mid-1 does not take. " +
			"Calls are sent no thinking level instead.",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
}

// The variants of one operation fold into one item, and the item still tells all of them: each level their calls
// are sent, and the family one of them names.
func TestThinkingLevelFoldTellsEveryVariant(t *testing.T) {
	st := tlProject(t)
	ctx := context.Background()
	budgeted := func(levels, budgets string) string {
		return `{"types":["chat"],"capabilities":{"thinking_levels":` + levels + `,"thinking_budgets":` + budgets + `},` +
			`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`
	}
	tlPut(t, st, core.KindModel, "small-1", budgeted(`["low","medium","high"]`, `{"low":1000,"medium":4000,"high":8000}`))
	tlPut(t, st, core.KindFamily, "small", `{"catalog_family":"acme/small","current":"small-1"}`)
	tlPut(t, st, core.KindGroup, "agents", `{}`)
	// Variant a runs small-1 with no max_tokens; variant b runs it through family small with 2000 max_tokens, under
	// medium's budget, so once high is gone a calls are sent medium and b calls low.
	tlPut(t, st, core.KindOperation, "agents.plan", `{"group":"agents","type":"chat","settings":{"thinking":"high"},"variants":[
		{"name":"a","weight":50,"settings":{"model":"small-1"}},
		{"name":"b","weight":50,"settings":{"model":"small","max_tokens":2000}}]}`)
	tlPut(t, st, core.KindModel, "small-1", budgeted(`["low","medium"]`, `{"low":1000,"medium":4000}`))

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "thinking_level:agents.plan:small-1:high" {
		t.Fatalf("items %+v, want one for agents.plan", items)
	}
	plan := items[0]
	if want := "agents.plan asks for thinking level high, which small-1 does not take. Calls are sent medium or low instead."; plan.Title != want {
		t.Errorf("title %q, want %q", plan.Title, want)
	}
	if want := []core.InboxRef{{Kind: "operation", Name: "agents.plan"}, {Kind: "model", Name: "small-1"}, {Kind: "family", Name: "small"}}; !slices.Equal(plan.Touches, want) {
		t.Errorf("touches %v, want %v", plan.Touches, want)
	}
}

// What is not a mismatch is no item: a level the model takes, a deleted setting, a model with no thinking control
// asked none, an override that reaches several models, and a setting with no level.
func TestThinkingLevelKindLeavesTheRest(t *testing.T) {
	st := tlProject(t)
	ctx := context.Background()
	tlPut(t, st, core.KindModel, "small-1", tlModel("low", "high"))
	tlPut(t, st, core.KindModel, "embed-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"embed-1"}]}]}`)
	tlPut(t, st, core.KindGroup, "support", `{}`)
	tlPut(t, st, core.KindOperation, "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"}}`)
	tlPut(t, st, core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"high"}}`)
	tlPut(t, st, core.KindOperation, "search.embed", `{"group":"support","type":"chat","settings":{"model":"embed-1","thinking":"none"}}`)
	tlPut(t, st, core.KindOperation, "agents.plan", `{"group":"support","type":"chat","settings":{"model":"small-1"},
		"variants":[{"name":"a","weight":50,"settings":{}},{"name":"b","weight":50,"settings":{}}]}`)
	tlPut(t, st, core.KindOverride, "pin-t1", `{"tenant":"t-1","operation":"agents.plan","settings":{"thinking":"high"}}`)
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: "support.reply", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	tlPut(t, st, core.KindModel, "small-1", tlModel("low", "medium"))

	items, err := thinkingLevelCollector(Deps{Store: st})(ctx, "demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if items != nil {
		t.Fatalf("items %+v, want none", items)
	}
}
