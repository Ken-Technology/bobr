// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func resolveSnap() *core.Snapshot {
	temp := 0.5
	route := func(vendor string) []core.Tier {
		return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: vendor, VendorModel: "m"}}}}
	}
	chat := []core.OperationType{core.TypeChat}
	return &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{Defaults: core.Settings{MaxTokens: 100, Thinking: core.ThinkingHigh}},
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1", KeyRef: "fake-a", KeyHeader: "api-key",
				Headers: map[string]string{"X-Team": "one"}, MaxTokensField: "max_completion_tokens"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://127.0.0.1:9902"},
			"fake-c": {Adapter: "openai", BaseURL: "http://127.0.0.1:9903/v1"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: append(route("fake-a"), route("fake-b")...)},
			"small-2": {Types: chat, Route: route("fake-a")},
			"small-3": {Types: chat, Route: route("fake-a")},
			"embed-1": {Types: []core.OperationType{core.TypeEmbedding}, Route: route("fake-a")},
		},
		ModelVersion: map[string]int64{"small-1": 1, "small-2": 4, "small-3": 1, "embed-1": 1},
		Groups: map[string]core.GroupSpec{
			"support": {Settings: core.Settings{Model: "small-1", MaxTokens: 200, Temperature: &temp}},
		},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Thinking: core.ThinkingLow}},
			"support.ab": {Group: "support", Type: core.TypeChat, Variants: []core.Variant{
				{Name: "a", Weight: 90}, {Name: "b", Weight: 10, Settings: core.Settings{Model: "small-2"}}, {Name: "off", Weight: 0}}},
			"support.pinned": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Vendors: []string{"fake-b", "fake-a"}}},
			"support.embed":  {Group: "support", Type: core.TypeEmbedding, Settings: core.Settings{Model: "embed-1"}},
		},
		// In name order, as LoadSnapshot gives them; the names differ from the rank order on purpose.
		Overrides: []core.OverrideSpec{
			{Entity: "e1", Operation: "support.reply", Settings: core.Settings{Model: "small-3"}},                            // rank 5
			{Tenant: "t1", Group: "support", Settings: core.Settings{Model: "small-2", MaxTokens: 300}},                      // rank 2
			{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{MaxTokens: 400}},                              // rank 3
			{Tenant: "t1", Entity: "e2", Operation: "support.reply", Settings: core.Settings{Thinking: core.ThinkingMedium}}, // rank 7
			{Tenant: "t9", Operation: "support.pinned", Settings: core.Settings{Vendors: []string{"fake-c"}}},                // fake-c is not in small-1's route
		},
	}
}

func TestResolveFrom(t *testing.T) {
	snap := resolveSnap()
	in := func(op, tenant, entity string) core.ResolveInput {
		return core.ResolveInput{Project: "demo", Operation: op, Type: core.TypeChat, Tenant: tenant, Entity: entity}
	}

	// The order: defaults, then group, then operation.
	res, err := registry.ResolveFrom(snap, in("support.reply", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if res.Group != "support" || res.Variant != core.DefaultVariant || res.ModelName != "small-1" || res.ModelVersion != 1 ||
		res.Settings.Model != "small-1" || res.Settings.MaxTokens != 200 || res.Settings.Thinking != core.ThinkingLow ||
		res.Settings.Temperature == nil || *res.Settings.Temperature != 0.5 {
		t.Fatalf("resolved = %+v", res)
	}
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(res.ConfigHash) {
		t.Fatalf("config hash %q", res.ConfigHash)
	}
	// Vendors: the two the route names, endpoint fields only.
	if len(res.Vendors) != 2 || res.Vendors["fake-a"] != (core.VendorEndpoint{Adapter: "openai",
		BaseURL: "http://127.0.0.1:9901/v1", KeyHeader: "api-key", MaxTokensField: "max_completion_tokens"}) ||
		res.Vendors["fake-b"] != (core.VendorEndpoint{Adapter: "anthropic", BaseURL: "http://127.0.0.1:9902"}) {
		t.Fatalf("vendors = %+v", res.Vendors)
	}

	// Overrides apply from the widest to the narrowest.
	for _, c := range []struct {
		tenant, entity, model string
		maxTokens             int
		thinking              core.ThinkingLevel
	}{
		{"t1", "", "small-2", 400, core.ThinkingLow},      // tenant on the group, then tenant on the operation
		{"t1", "e1", "small-3", 400, core.ThinkingLow},    // ... then entity on the operation
		{"t2", "e1", "small-3", 200, core.ThinkingLow},    // entity on the operation only
		{"t1", "e2", "small-2", 400, core.ThinkingMedium}, // ... then tenant and entity on the operation
		{"t2", "", "small-1", 200, core.ThinkingLow},      // nothing matches
	} {
		res, err := registry.ResolveFrom(snap, in("support.reply", c.tenant, c.entity))
		if err != nil {
			t.Fatal(err)
		}
		if res.ModelName != c.model || res.Settings.MaxTokens != c.maxTokens || res.Settings.Thinking != c.thinking {
			t.Errorf("tenant %q entity %q: model %s, max tokens %d, thinking %s; want %s, %d, %s", c.tenant, c.entity,
				res.ModelName, res.Settings.MaxTokens, res.Settings.Thinking, c.model, c.maxTokens, c.thinking)
		}
	}

	// The same input gives the same hash; a different config gives another.
	a, _ := registry.ResolveFrom(snap, in("support.reply", "t2", ""))
	b, _ := registry.ResolveFrom(snap, in("support.reply", "t2", ""))
	c, _ := registry.ResolveFrom(snap, in("support.reply", "t1", ""))
	if a.ConfigHash != b.ConfigHash || a.ConfigHash == c.ConfigHash {
		t.Fatalf("hashes %s %s %s", a.ConfigHash, b.ConfigHash, c.ConfigHash)
	}

	// A vendor order: the route is those vendors of the model's route, in that order, one per tier.
	res, err = registry.ResolveFrom(snap, in("support.pinned", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, tier := range res.Model.Route {
		if len(tier.Vendors) != 1 {
			t.Fatalf("a tier of the vendor order holds %d vendors", len(tier.Vendors))
		}
		order = append(order, tier.Vendors[0].Vendor)
	}
	if !slices.Equal(order, []string{"fake-b", "fake-a"}) || len(res.Vendors) != 2 {
		t.Fatalf("support.pinned: route %v, vendors %v", order, res.Vendors)
	}
	if first := snap.Models["small-1"].Route[0].Vendors[0].Vendor; first != "fake-a" {
		t.Fatalf("the snapshot's route was changed: %s is first", first)
	}

	// Variants: a unit keeps its variant, the weights hold roughly, and weight 0 is never picked.
	countB := 0
	for i := 0; i < 1000; i++ {
		x := in("support.ab", "", "")
		x.UnitKey = fmt.Sprintf("u%d", i)
		r1, err := registry.ResolveFrom(snap, x)
		if err != nil {
			t.Fatal(err)
		}
		r2, _ := registry.ResolveFrom(snap, x)
		if r1.Variant != r2.Variant || r1.Variant == "off" {
			t.Fatalf("unit %s got %s then %s", x.UnitKey, r1.Variant, r2.Variant)
		}
		if r1.Variant == "b" {
			countB++
			if r1.ModelName != "small-2" {
				t.Fatalf("variant b runs %s, want small-2", r1.ModelName)
			}
		}
	}
	if countB < 50 || countB > 150 {
		t.Fatalf("variant b picked %d times in 1000 at weight 10 of 100", countB)
	}
	// No unit key: picked per call, so both appear.
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		r, _ := registry.ResolveFrom(snap, in("support.ab", "", ""))
		seen[r.Variant] = true
	}
	if !seen["a"] || !seen["b"] || seen["off"] {
		t.Fatalf("200 calls without a unit key picked %v", seen)
	}
	// A ramp: raising b's weight moves units into b only, never between a and c.
	ramp := func(weightB int) *core.Snapshot {
		s := *snap
		s.Operations = map[string]core.OperationSpec{"support.ramp": {Group: "support", Type: core.TypeChat,
			Variants: []core.Variant{{Name: "a", Weight: 50}, {Name: "b", Weight: weightB}, {Name: "c", Weight: 50}}}}
		return &s
	}
	before, after, moved := ramp(10), ramp(20), 0
	for i := 0; i < 1000; i++ {
		x := in("support.ramp", "", "")
		x.UnitKey = fmt.Sprintf("u%d", i)
		r1, _ := registry.ResolveFrom(before, x)
		r2, _ := registry.ResolveFrom(after, x)
		if r1.Variant != r2.Variant {
			if r2.Variant != "b" {
				t.Fatalf("unit %s moved from %s to %s when only b's weight changed", x.UnitKey, r1.Variant, r2.Variant)
			}
			moved++
		}
	}
	if moved == 0 {
		t.Fatal("raising b's weight from 10 to 20 moved no unit into b")
	}

	// An unknown operation: unsorted, the caller's model, project defaults.
	x := in("support.triage", "", "")
	x.RequestedModel = "small-1"
	res, err = registry.ResolveFrom(snap, x)
	if err != nil {
		t.Fatal(err)
	}
	if res.Group != core.UnsortedGroup || res.Variant != core.DefaultVariant || res.ModelName != "small-1" ||
		res.Settings.MaxTokens != 100 || res.Settings.Thinking != core.ThinkingHigh || res.Sensitive {
		t.Fatalf("unknown operation resolved to %+v", res)
	}

	// An operation of another type resolves on its own type.
	if _, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "support.embed", Type: core.TypeEmbedding}); err != nil {
		t.Fatalf("support.embed as embedding: %v", err)
	}

	// Errors.
	for _, c := range []struct {
		in   core.ResolveInput
		want error
	}{
		{core.ResolveInput{Project: "demo"}, core.ErrInvalid}, // no operation, no model
		{core.ResolveInput{Project: "demo", Operation: "Support Reply", RequestedModel: "small-1"}, core.ErrInvalid},
		{core.ResolveInput{Project: "demo", Operation: "support.triage"}, core.ErrInvalid}, // unknown, no model
		{core.ResolveInput{Project: "demo", Operation: "support.triage", RequestedModel: "nope"}, core.ErrNotFound},
		{core.ResolveInput{Project: "demo", Operation: "support.embed"}, core.ErrInvalid},                // an embedding operation, asked as chat
		{core.ResolveInput{Project: "demo", Operation: "support.pinned", Tenant: "t9"}, core.ErrInvalid}, // a vendor the route lacks
		{core.ResolveInput{Project: "demo", Operation: "support.triage", Type: core.TypeEmbedding, RequestedModel: "small-1"},
			core.ErrInvalid}, // small-1 serves chat only
	} {
		_, err := registry.ResolveFrom(snap, c.in)
		if !errors.Is(err, c.want) {
			t.Errorf("%+v: error %v, want %v", c.in, err, c.want)
		}
		// Only an operation that sets no model, called with none, is ErrNoModel: the cache planner expects those.
		if noModel := c.in.Operation == "support.triage" && c.in.RequestedModel == ""; errors.Is(err, core.ErrNoModel) != noModel {
			t.Errorf("%+v: error %v, ErrNoModel %v, want %v", c.in, err, !noModel, noModel)
		}
	}
	// A bad operation name is refused naming the operation, not the header: a route's query or the native
	// body may carry it.
	_, err = registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: " bad name", RequestedModel: "small-1"})
	if msg := fmt.Sprint(err); !strings.HasPrefix(msg, "operation must be 1-128 characters of a-z") ||
		strings.Contains(msg, core.HeaderOperation) {
		t.Errorf("a bad operation name: %v, want the rule naming operation and no header", err)
	}
}

// ResolveFrom fails closed on the objects the snapshot skipped because they do not decode: a call to such an
// operation is refused, and while a group, override or settings object is skipped, every call is sensitive.
func TestResolveFromFailsClosedOnSkippedObjects(t *testing.T) {
	in := core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat}
	if res, err := registry.ResolveFrom(resolveSnap(), in); err != nil || res.Sensitive {
		t.Fatalf("nothing skipped: sensitive %v, %v", res != nil && res.Sensitive, err)
	}

	snap := resolveSnap()
	delete(snap.Operations, "support.reply")
	snap.SkippedNames = map[core.Kind][]string{core.KindOperation: {"support.reply"}}
	_, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "support.reply", RequestedModel: "small-1"})
	if !errors.Is(err, core.ErrUnreadable) || err.Error() != "operation support.reply is stored in a form this server cannot read" {
		t.Fatalf("a call to a skipped operation: %v", err)
	}
	if res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "billing.new", RequestedModel: "small-1"}); err != nil || res.Sensitive {
		t.Fatalf("another operation while one is skipped: %+v %v", res, err)
	}

	for _, kind := range []core.Kind{core.KindGroup, core.KindOverride, core.KindSettings} {
		snap := resolveSnap()
		snap.SkippedNames = map[core.Kind][]string{kind: {"x"}}
		for _, in := range []core.ResolveInput{in, {Project: "demo", Operation: "billing.new", RequestedModel: "small-1"}} {
			if res, err := registry.ResolveFrom(snap, in); err != nil || !res.Sensitive {
				t.Errorf("%s skipped, operation %s: %+v %v; want sensitive", kind, in.Operation, res, err)
			}
		}
	}
}

// A skipped group, override or settings object still narrows the privacy requirement of each call it reaches,
// with the requirement LoadSnapshot read from it leniently: an override that does not decode cannot drop its
// tenant's region.
func TestResolveFromNarrowsWithSkippedPrivacy(t *testing.T) {
	need := func(snap *core.Snapshot, op, tenant string) string {
		t.Helper()
		res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: op, Type: core.TypeChat, Tenant: tenant,
			RequestedModel: "small-1"})
		if err != nil {
			t.Fatalf("%s for %q: %v", op, tenant, err)
		}
		return res.Settings.Privacy.String()
	}
	eu := &core.PrivacyNeed{Regions: []string{"eu"}}

	snap := resolveSnap()
	snap.SkippedNames = map[core.Kind][]string{core.KindOverride: {"eu-tenant"}}
	snap.SkippedPrivacy = []core.SkippedPrivacy{{Kind: core.KindOverride, Name: "eu-tenant", Match: core.OverrideSpec{Tenant: "t-eu"}, Need: eu}}
	if got := need(snap, "support.reply", "t-eu"); got != "region=eu" {
		t.Errorf("t-eu on support.reply with eu-tenant skipped: privacy %q, want region=eu", got)
	}
	if got := need(snap, "billing.new", "t-eu"); got != "region=eu" {
		t.Errorf("t-eu on a new operation with eu-tenant skipped: privacy %q, want region=eu", got)
	}
	if got := need(snap, "support.reply", "t1"); got != "" {
		t.Errorf("t1 on support.reply: privacy %q, want none", got)
	}

	// It narrows with what the decoded levels require, and never widens it.
	spec := snap.Operations["support.reply"]
	spec.Settings.Privacy = &core.PrivacyNeed{ZDR: true, Regions: []string{"eu-west-1"}}
	snap.Operations["support.reply"] = spec
	if got := need(snap, "support.reply", "t-eu"); got != "zdr, region=eu-west-1" {
		t.Errorf("support.reply's own zdr and eu-west-1 with the skipped eu: privacy %q", got)
	}

	// A group reaches the calls of its operations, the settings every call.
	snap = resolveSnap()
	snap.SkippedPrivacy = []core.SkippedPrivacy{{Kind: core.KindGroup, Name: "support", Need: &core.PrivacyNeed{ZDR: true}}}
	if got := need(snap, "support.reply", "t1"); got != "zdr" {
		t.Errorf("support.reply with group support skipped: privacy %q, want zdr", got)
	}
	if got := need(snap, "billing.new", "t1"); got != "" {
		t.Errorf("an operation of group unsorted with group support skipped: privacy %q, want none", got)
	}
	snap.SkippedPrivacy = []core.SkippedPrivacy{{Kind: core.KindSettings, Name: "project", Need: &core.PrivacyNeed{NoTraining: true}}}
	if got := need(snap, "billing.new", "t1"); got != "no-training" {
		t.Errorf("a new operation with the settings skipped: privacy %q, want no-training", got)
	}

	// One whose requirement could not be read narrows nothing here: SkippedPrivacy names it, and the tenancy
	// wrapper refuses the calls it reaches.
	snap.SkippedPrivacy = []core.SkippedPrivacy{{Kind: core.KindOverride, Name: "eu-tenant", Match: core.OverrideSpec{Tenant: "t-eu"}, Unreadable: true}}
	if got := need(snap, "support.reply", "t-eu"); got != "" {
		t.Errorf("an unreadable requirement: privacy %q, want none", got)
	}
}

// SkippedPrivacy names the first skipped object whose requirement could not be read and that reaches the call: a
// settings object every call, a group the calls of its operations, an override the calls its match matches, and
// an override whose match could not be read (an empty one) every call.
func TestSkippedPrivacyReach(t *testing.T) {
	unreadable := func(kind core.Kind, name string, match core.OverrideSpec) *core.Snapshot {
		return &core.Snapshot{SkippedPrivacy: []core.SkippedPrivacy{
			{Kind: core.KindOverride, Name: "a-region", Match: core.OverrideSpec{Tenant: "t-eu"}, Need: &core.PrivacyNeed{Regions: []string{"eu"}}},
			{Kind: kind, Name: name, Match: match, Unreadable: true},
		}}
	}
	for _, c := range []struct {
		snap                          *core.Snapshot
		operation, group, tenant, who string
		want                          string
	}{
		{unreadable(core.KindSettings, "project", core.OverrideSpec{}), "x.y", "unsorted", "t1", "", "settings project"},
		{unreadable(core.KindGroup, "support", core.OverrideSpec{}), "support.reply", "support", "t1", "", "group support"},
		{unreadable(core.KindGroup, "support", core.OverrideSpec{}), "billing.run", "billing", "t1", "", ""},
		{unreadable(core.KindOverride, "eu-tenant", core.OverrideSpec{Tenant: "t-eu"}), "support.reply", "support", "t-eu", "", "override eu-tenant"},
		{unreadable(core.KindOverride, "eu-tenant", core.OverrideSpec{Tenant: "t-eu"}), "support.reply", "support", "t1", "", ""},
		{unreadable(core.KindOverride, "eu-entity", core.OverrideSpec{Entity: "e1", Group: "billing"}), "billing.run", "billing", "t1", "e1", "override eu-entity"},
		{unreadable(core.KindOverride, "eu-entity", core.OverrideSpec{Entity: "e1", Group: "billing"}), "support.reply", "support", "t1", "e1", ""},
		{unreadable(core.KindOverride, "unknown", core.OverrideSpec{}), "support.reply", "support", "t1", "", "override unknown"},
	} {
		need, got := registry.SkippedPrivacy(c.snap, c.operation, c.group, c.tenant, c.who)
		if got != c.want {
			t.Errorf("%+v: unreadable %q, want %q", c.snap.SkippedPrivacy[1], got, c.want)
		}
		if want := map[bool]string{true: "region=eu", false: ""}[c.tenant == "t-eu"]; need.String() != want {
			t.Errorf("%+v for %s: need %q, want %q", c.snap.SkippedPrivacy[1], c.tenant, need.String(), want)
		}
	}
}

// A live call never runs on a flex or batch entry: the resolved route holds the sync entries only, and a
// model whose only entry is a batch entry does not resolve.
func TestResolveFromKeepsSyncEntries(t *testing.T) {
	snap := resolveSnap()
	chat := []core.OperationType{core.TypeChat}
	sync := core.RouteVendor{Vendor: "fake-a", VendorModel: "m"}
	batch := core.RouteVendor{Vendor: "fake-a", VendorModel: "m", Lane: core.LaneBatch, Price: &core.Price{Input: 0.5, Output: 2}}
	snap.Models["lanes-1"] = core.ModelSpec{Types: chat, Route: []core.Tier{{Vendors: []core.RouteVendor{sync, batch}}}}
	snap.Models["batch-1"] = core.ModelSpec{Types: chat, Route: []core.Tier{{Vendors: []core.RouteVendor{batch}}}}

	res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "x.lanes", RequestedModel: "lanes-1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []core.Tier{{Vendors: []core.RouteVendor{sync}}}; !reflect.DeepEqual(res.Model.Route, want) {
		t.Fatalf("route = %+v, want the sync entry only", res.Model.Route)
	}
	if got := slices.Collect(maps.Keys(res.Vendors)); !slices.Equal(got, []string{"fake-a"}) {
		t.Fatalf("vendors = %v, want fake-a once", got)
	}
	if len(snap.Models["lanes-1"].Route[0].Vendors) != 2 {
		t.Fatal("ResolveFrom changed the snapshot's route")
	}

	_, err = registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "x.batch", RequestedModel: "batch-1"})
	if !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a batch-only model: %v, want ErrInvalid", err)
	}
}

// The config hash leaves out the experiment label and the SDK rule, and covers what a call sends.
func TestConfigHashLeavesOutLabels(t *testing.T) {
	res, err := registry.ResolveFrom(resolveSnap(), core.ResolveInput{Project: "demo", Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if got := registry.ConfigHash(res); got != res.ConfigHash || len(got) != 16 {
		t.Fatalf("ConfigHash = %q, ResolveFrom set %q", got, res.ConfigHash)
	}
	labeled := *res
	labeled.Experiment, labeled.NoDirectFallback = "e1", true
	if got := registry.ConfigHash(&labeled); got != res.ConfigHash {
		t.Fatalf("with an experiment and no direct fallback: %q, want %q", got, res.ConfigHash)
	}
	changed := *res
	changed.Settings.MaxTokens++
	if registry.ConfigHash(&changed) == res.ConfigHash {
		t.Fatal("a change to max_tokens kept the hash")
	}
}

// The eval gate belongs to the operation, not to a call: a gate in the resolved settings, such as the copy
// of the project defaults the resolver starts from, never changes the config hash.
func TestConfigHashIgnoresEvalGate(t *testing.T) {
	res, err := registry.ResolveFrom(resolveSnap(), core.ResolveInput{Project: "demo", Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	gated := *res
	gated.Settings.EvalGate = core.EvalGateRequired
	if got := registry.ConfigHash(&gated); got != res.ConfigHash {
		t.Fatalf("with eval_gate required: %q, want %q", got, res.ConfigHash)
	}
	snap := resolveSnap()
	snap.Settings.Defaults.EvalGate = core.EvalGateRequired
	fromDefaults, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if fromDefaults.ConfigHash != res.ConfigHash {
		t.Fatalf("with the project defaults' eval_gate: %q, want %q", fromDefaults.ConfigHash, res.ConfigHash)
	}
}

// Every override rank, each pair in both name orders: the narrower one always applies last.
func TestResolveOverrideRanks(t *testing.T) {
	snap := resolveSnap()
	snap.Overrides = nil
	// From the widest to the narrowest; each sets max tokens to its rank.
	ranked := []core.OverrideSpec{
		{Tenant: "t1", Group: "support"},
		{Tenant: "t1", Operation: "support.reply"},
		{Entity: "e1", Group: "support"},
		{Entity: "e1", Operation: "support.reply"},
		{Tenant: "t1", Entity: "e1", Group: "support"},
		{Tenant: "t1", Entity: "e1", Operation: "support.reply"},
	}
	for i := range ranked {
		ranked[i].Settings.MaxTokens = i + 2
	}
	in := core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat, Tenant: "t1", Entity: "e1"}
	for i := range ranked {
		for j := i + 1; j < len(ranked); j++ {
			for _, order := range [][]core.OverrideSpec{{ranked[i], ranked[j]}, {ranked[j], ranked[i]}} {
				s := *snap
				s.Overrides = order
				res, err := registry.ResolveFrom(&s, in)
				if err != nil {
					t.Fatal(err)
				}
				if res.Settings.MaxTokens != j+2 {
					t.Errorf("ranks %d and %d in order %+v: max tokens %d, want %d", i+2, j+2, order, res.Settings.MaxTokens, j+2)
				}
			}
		}
	}
	// The same rank merges in name order (the order of snap.Overrides): the later one wins.
	s := *snap
	s.Overrides = []core.OverrideSpec{
		{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{MaxTokens: 11}},
		{Tenant: "t1", Group: "support", Settings: core.Settings{MaxTokens: 99}},
		{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{MaxTokens: 12}},
	}
	if res, err := registry.ResolveFrom(&s, in); err != nil || res.Settings.MaxTokens != 12 {
		t.Fatalf("same rank: %+v %v", res, err)
	}
	if s.Overrides[1].Settings.MaxTokens != 99 {
		t.Fatal("ResolveFrom reordered the snapshot's overrides")
	}
	// An override that names an operation never matches a call that named none; one on unsorted matches it.
	s.Overrides = []core.OverrideSpec{
		{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{Model: "small-3"}},
		{Tenant: "t1", Group: core.UnsortedGroup, Settings: core.Settings{MaxTokens: 77}},
	}
	res, err := registry.ResolveFrom(&s, core.ResolveInput{Project: "demo", RequestedModel: "small-1", Tenant: "t1"})
	if err != nil || res.ModelName != "small-1" || res.Group != core.UnsortedGroup || res.Settings.MaxTokens != 77 || res.Operation != "" {
		t.Fatalf("no operation: %+v %v", res, err)
	}
}

// resolveFailingStore is a store whose every Put fails.
type resolveFailingStore struct{ core.Store }

func (resolveFailingStore) Put(context.Context, core.PutObject) (*core.Object, *core.Change, error) {
	return nil, nil, errors.New("the database is gone")
}

func TestResolverRegistersUnknownOperation(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_aaaaaaa"}
	if _, err := st.CreateProject(ctx, "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		{Project: "demo", Kind: core.KindVendor, Name: "fake-a", Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
			Reason: "test", Actor: "admin", ActorKind: "key"},
		{Project: "demo", Kind: core.KindModel, Name: "small-1",
			Spec:   json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`),
			Reason: "test", Actor: "admin", ActorKind: "key"},
		{Project: "demo", Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`), Reason: "test", Actor: "admin", ActorKind: "key"},
	}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	mem := registry.New(st, time.Hour, log)
	r := registry.NewResolver(st, mem, log)
	snap, err := mem.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	exists := func(name string) bool {
		t.Helper()
		_, err := st.GetObject(ctx, "demo", core.KindOperation, name)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	changes := func(name string) []core.Change {
		t.Helper()
		ch, err := st.ListChanges(ctx, "demo", core.KindOperation, name, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	triage := core.ResolveInput{Project: "demo", Operation: "support.triage", RequestedModel: "small-1", Type: core.TypeChat}

	res, err := r.Resolve(ctx, snap, triage)
	if err != nil || res.Group != core.UnsortedGroup || res.ModelName != "small-1" {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	obj, err := st.GetObject(ctx, "demo", core.KindOperation, "support.triage")
	if err != nil {
		t.Fatalf("support.triage was not registered: %v", err)
	}
	var got, want any
	_ = json.Unmarshal(obj.Spec, &got)
	_ = json.Unmarshal([]byte(`{"group":"unsorted","type":"chat"}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("registered spec = %s", obj.Spec)
	}
	ch := changes("support.triage")
	if len(ch) != 1 || ch[0].Actor != registry.RegisterActor || ch[0].ActorKind != "system" || ch[0].Reason != registry.RegisterReason {
		t.Fatalf("changes = %+v", ch)
	}
	if now, _ := mem.Snapshot("demo"); now.Operations["support.triage"].Group != core.UnsortedGroup {
		t.Fatal("the registry does not hold support.triage right after the call registered it")
	}
	// The registered operation resolves exactly like the unknown one did.
	now, _ := mem.Snapshot("demo")
	if again, err := registry.ResolveFrom(now, triage); err != nil || again.ConfigHash != res.ConfigHash {
		t.Fatalf("registered: %+v %v; unknown hash %s", again, err, res.ConfigHash)
	}

	// The same call on the old snapshot, which does not hold it: served, and nothing more is written.
	if _, err := r.Resolve(ctx, snap, triage); err != nil {
		t.Fatal(err)
	}
	if n := len(changes("support.triage")); n != 1 {
		t.Fatalf("%d changes after the second call, want 1", n)
	}

	// An operation sorted after the snapshot was taken: a call on the old snapshot only ever creates,
	// so it does not put the operation back under unsorted.
	sorted := json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: "support.sorted", Spec: sorted,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(ctx, snap, core.ResolveInput{Project: "demo", Operation: "support.sorted", RequestedModel: "small-1", Type: core.TypeChat}); err != nil {
		t.Fatal(err)
	}
	if obj, err := st.GetObject(ctx, "demo", core.KindOperation, "support.sorted"); err != nil || obj.Version != 1 {
		t.Fatalf("support.sorted after a call on the old snapshot: %+v %v", obj, err)
	} else {
		var got, want any
		_ = json.Unmarshal(obj.Spec, &got)
		_ = json.Unmarshal(sorted, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("support.sorted was rewritten: %s", obj.Spec)
		}
	}
	if n := len(changes("support.sorted")); n != 1 {
		t.Fatalf("%d changes of support.sorted, want 1", n)
	}

	// A caller that hangs up does not stop the write.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.Resolve(gone, snap, core.ResolveInput{Project: "demo", Operation: "support.gone", RequestedModel: "small-1"}); err != nil ||
		!exists("support.gone") {
		t.Fatalf("canceled caller: %v, registered %v", err, exists("support.gone"))
	}

	// A GET registers nothing; nor does a call that cannot be served.
	if _, err := r.Resolve(registry.WithoutRegistering(ctx), snap, core.ResolveInput{Project: "demo", Operation: "support.other", RequestedModel: "small-1"}); err != nil {
		t.Fatal(err)
	}
	if exists("support.other") {
		t.Fatal("WithoutRegistering registered support.other")
	}
	if _, err := r.Resolve(ctx, snap, core.ResolveInput{Project: "demo", Operation: "support.nomodel", RequestedModel: "nope"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown model: %v", err)
	}
	if exists("support.nomodel") {
		t.Fatal("a call that could not be served registered its operation")
	}

	// The cap: a project with MaxUnsorted unsorted operations serves a new one and registers nothing.
	capped := *snap
	capped.Operations = maps.Clone(snap.Operations)
	for i := range registry.MaxUnsorted {
		capped.Operations[fmt.Sprintf("u%d", i)] = core.OperationSpec{Group: core.UnsortedGroup, Type: core.TypeChat}
	}
	for range 2 {
		res, err := r.Resolve(ctx, &capped, core.ResolveInput{Project: "demo", Operation: "support.capped", RequestedModel: "small-1"})
		if err != nil || res.ModelName != "small-1" {
			t.Fatalf("capped: %+v %v", res, err)
		}
	}
	if exists("support.capped") {
		t.Fatal("support.capped was registered past the cap")
	}

	// A store that cannot write: the call is still served.
	broken := registry.NewResolver(resolveFailingStore{st}, mem, log)
	res, err = broken.Resolve(ctx, snap, core.ResolveInput{Project: "demo", Operation: "support.broken", RequestedModel: "small-1"})
	if err != nil || res.ModelName != "small-1" || res.Group != core.UnsortedGroup {
		t.Fatalf("failing store: %+v %v", res, err)
	}
}

// A named variant runs instead of a draw, even at weight 0; a name the operation does not have is 404.
func TestResolveNamedVariant(t *testing.T) {
	for _, c := range []struct {
		op, model, variant string
		fallback           bool
		wantVariant        string
		wantModel          string
		wantErr            error
		wantMsg            string
	}{
		{op: "support.ab", variant: "off", wantVariant: "off"},
		{op: "support.ab", variant: "b", wantVariant: "b", wantModel: "small-2"},
		{op: "support.ab", variant: "nope", wantErr: core.ErrNotFound, wantMsg: "operation support.ab has no variant nope"},
		{op: "support.reply", variant: core.DefaultVariant, wantVariant: core.DefaultVariant},
		{op: "support.reply", variant: "x", wantErr: core.ErrNotFound, wantMsg: "operation support.reply has no variant x"},
		{op: "support.new", model: "small-1", variant: core.DefaultVariant, wantErr: core.ErrNotFound,
			wantMsg: "operation support.new has no variant default"},
		{model: "small-1", variant: "a", wantErr: core.ErrInvalid, wantMsg: "name the operation to name a variant"},
		{op: "support.ab", variant: "a", fallback: true, wantErr: core.ErrInvalid, wantMsg: "fallback does not go with a named variant"},
	} {
		name := fmt.Sprintf("%s/%s/fallback=%v", c.op, c.variant, c.fallback)
		// Every unit draws the same named variant.
		for _, unit := range []string{"", "u1", "u2", "u3"} {
			res, err := registry.ResolveFrom(resolveSnap(), core.ResolveInput{Project: "demo", Operation: c.op, RequestedModel: c.model,
				Type: core.TypeChat, UnitKey: unit, Variant: c.variant, Fallback: c.fallback})
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) || err.Error() != c.wantMsg {
					t.Fatalf("%s: err = %v, want %v %q", name, err, c.wantErr, c.wantMsg)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if res.Variant != c.wantVariant || (c.wantModel != "" && res.ModelName != c.wantModel) {
				t.Fatalf("%s unit %q: variant %s model %s, want %s %s", name, unit, res.Variant, res.ModelName, c.wantVariant, c.wantModel)
			}
		}
	}
}

// Fallback never draws: it gives the variant the operation stands on, the same for every unit.
func TestResolveFallbackIsStable(t *testing.T) {
	snap := resolveSnap()
	snap.Operations["x.def"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Variants: []core.Variant{
		{Name: "b", Weight: 90}, {Name: core.DefaultVariant, Weight: 10}}}
	snap.Operations["x.nodef"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Variants: []core.Variant{
		{Name: core.DefaultVariant, Weight: 0}, {Name: "b", Weight: 50}, {Name: "c", Weight: 50}}}
	for op, want := range map[string]string{"support.ab": "a", "x.def": core.DefaultVariant, "x.nodef": "b", "support.reply": core.DefaultVariant} {
		for i := range 50 {
			unit := fmt.Sprintf("u%d", i)
			res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: op, Type: core.TypeChat, UnitKey: unit, Fallback: true})
			if err != nil {
				t.Fatalf("%s %s: %v", op, unit, err)
			}
			if res.Variant != want {
				t.Fatalf("%s %s: fallback variant %s, want %s", op, unit, res.Variant, want)
			}
		}
	}
}

// A group object named unsorted applies to an operation the registry does not know.
func TestResolveUnsortedGroup(t *testing.T) {
	snap := resolveSnap()
	snap.Groups[core.UnsortedGroup] = core.GroupSpec{Settings: core.Settings{MaxTokens: 33}}
	res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "x.unknown", RequestedModel: "small-1", Type: core.TypeChat})
	if err != nil {
		t.Fatal(err)
	}
	if res.Group != core.UnsortedGroup || res.ModelName != "small-1" || res.Settings.MaxTokens != 33 {
		t.Fatalf("unknown operation: group %s, model %s, max tokens %d; want unsorted, small-1, 33", res.Group, res.ModelName, res.Settings.MaxTokens)
	}
}

// An override's settings merge last, after the scope overrides, and the config hash covers them.
func TestResolveOverrideSettings(t *testing.T) {
	in := core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat, Tenant: "t1"}
	plain, err := registry.ResolveFrom(resolveSnap(), in)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Settings.MaxTokens != 400 {
		t.Fatalf("without an override: max_tokens %d, want 400 from the scope override", plain.Settings.MaxTokens)
	}
	in.Override = &core.Settings{MaxTokens: 50, Model: "small-3"}
	res, err := registry.ResolveFrom(resolveSnap(), in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Settings.MaxTokens != 50 || res.ModelName != "small-3" || res.Settings.Model != "small-3" {
		t.Fatalf("with an override: %+v", res)
	}
	if res.ConfigHash == plain.ConfigHash {
		t.Fatalf("the override kept the config hash %s", res.ConfigHash)
	}
	in.Override = &core.Settings{MaxTokens: -1}
	if _, err := registry.ResolveFrom(resolveSnap(), in); !errors.Is(err, core.ErrInvalid) || err.Error() != "settings.max_tokens: must be >= 0" {
		t.Fatalf("an invalid override: %v", err)
	}
}
