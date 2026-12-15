// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
	"github.com/Ken-Technology/bobr/internal/store"
)

// whereUsedFixture is a clean registry in which every reference rule has a field to read. A budget with a switch_to
// may not match on vendors, so vendor-cap holds the vendor scope.
var whereUsedFixture = map[store.ObjKey]string{
	{Kind: core.KindVendor, Name: "fake-a"}:              `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`,
	{Kind: core.KindVendor, Name: "fake-b"}:              `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`,
	{Kind: core.KindRateLimit, Name: "entry-cap"}:        `{"rpm":60,"at":"entry"}`,
	{Kind: core.KindRateLimit, Name: "reply-rpm"}:        `{"match":{"model":["small-1"],"group":["support"],"operation":["support.reply"]},"rpm":5}`,
	{Kind: core.KindModel, Name: "small-1"}:              `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1","rate_limit":"entry-cap"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"b-1"}]}]}`,
	{Kind: core.KindModel, Name: "large-1"}:              `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-2"}]}]}`,
	{Kind: core.KindFamily, Name: "swift"}:               `{"catalog_family":"acme/swift","current":"large-1"}`,
	{Kind: core.KindSettings, Name: "project"}:           `{"defaults":{"model":"small-1","picks":{"models":[{"model":"large-1"}]}},"admin_only":["support"],"observability":{"channels":{"hook":{"type":"webhook","url":"http://127.0.0.1:9/hook"}}}}`,
	{Kind: core.KindGroup, Name: "support"}:              `{"settings":{"model":"small-1","vendors":["fake-b"],"prompt":{"name":"support/reply","label":"production"}}}`,
	{Kind: core.KindPrompt, Name: "support/reply"}:       `{"type":"text","text":"Hi {{name}}"}`,
	{Kind: core.KindPromptLabels, Name: "support/reply"}: `{"labels":{"production":1}}`,
	{Kind: core.KindOperation, Name: "support.reply"}:    `{"group":"support","type":"chat","budget_model":"small-1","settings":{"model":"swift"},"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"large-1","picks":{"models":[{"model":"small-1"}]}}}]}`,
	{Kind: core.KindOverride, Name: "t0"}:                `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1"}}`,
	{Kind: core.KindOverride, Name: "t1"}:                `{"tenant":"t1","group":"support","settings":{"max_tokens":10}}`,
	{Kind: core.KindExperiment, Name: "reply-ab"}:        `{"operation":"support.reply","control":"a","primary":{"metric":"cost_per_call"}}`,
	{Kind: core.KindBudget, Name: "team-cap"}:            `{"match":{"model":["small-1"],"group":["support"],"operation":["support.reply"]},"limit":10,"switch_to":"large-1","exempt":[{"models":["small-1"],"until":"2099-01-01T00:00:00Z"}]}`,
	{Kind: core.KindBudget, Name: "vendor-cap"}:          `{"match":{"vendor":["fake-a"]},"exclude":{"model":["large-1"],"group":["support"]},"limit":10}`,
	{Kind: core.KindRubric, Name: "helpful"}:             evalsRubric,
	{Kind: core.KindJudge, Name: "helpful"}:              `{"rubric":"helpful","kind":"classify","model":"small-1"}`,
	{Kind: core.KindJudge, Name: "panel"}:                `{"rubric":"helpful","kind":"classify","panel":["small-1","large-1"]}`,
	{Kind: core.KindSuite, Name: "reply-gold"}:           `{"operation":"support.reply","dataset":"support-gold","scorers":[{"name":"helpful","type":"judge","judge":"helpful"}]}`,
	{Kind: core.KindAlert, Name: "errors"}:               `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["hook"]}`,
}

// TestWhereUsedCoversEveryReferenceRule deletes each object of a clean registry in memory and checks that every use
// the store's reference rules and pick lists then report is one refs.Find lists.
func TestWhereUsedCoversEveryReferenceRule(t *testing.T) {
	// A new rule fails here until internal/refs reads its fields; then add its name.
	wantRules := []string{"modelVendorRule", "modelAliasRule", "settingsModelRule", "promptBindingRule", "vendorOrderRule",
		"operationGroupRule", "overrideTargetRule", "experimentRefs", "evalsRefRule", "budgetRefsRule", "rateLimitRefsRule",
		"entryRateLimitRule", "channelRule", "familyCurrentRule"}
	if got := store.RefRuleNames(); !slices.Equal(got, wantRules) {
		t.Fatalf("reference rules %q, want %q: teach internal/refs the new rule's fields, then update this list", got, wantRules)
	}

	objs := map[store.ObjKey]json.RawMessage{}
	all := refs.Objects{}
	for k, spec := range whereUsedFixture {
		if _, err := core.DecodeSpec(k.Kind, json.RawMessage(spec)); err != nil {
			t.Fatalf("fixture %v does not decode: %v", k, err)
		}
		objs[k] = json.RawMessage(spec)
		if all[k.Kind] == nil {
			all[k.Kind] = map[string]json.RawMessage{}
		}
		all[k.Kind][k.Name] = json.RawMessage(spec)
	}
	if p := store.RefProblems(objs); len(p) != 0 {
		t.Fatalf("the fixture must be clean: %+v", p)
	}

	checked := 0
	for x := range objs {
		without := maps.Clone(objs)
		delete(without, x)
		found := map[string]bool{}
		for _, r := range refs.Find(all, x.Kind, x.Name) {
			found[string(r.Kind)+" "+r.Name] = true
		}
		for _, p := range store.RefProblems(without) {
			if p.To != x {
				continue
			}
			checked++
			if !found[p.From.String()] {
				t.Errorf("deleting %v: %q, but refs.Find(%s, %s) does not list %v", x, p.Text, x.Kind, x.Name, p.From)
			}
		}
		if x.Kind != core.KindModel {
			continue
		}
		for _, line := range store.StillListed(without, []string{x.Name}) {
			_, lists, _ := strings.Cut(line, " is still listed in ")
			for _, l := range strings.Split(lists, ", ") {
				holder, _, _ := strings.Cut(l, ":")
				checked++
				if !found[holder] {
					t.Errorf("deleting %v: %q, but refs.Find does not list %s", x, line, holder)
				}
			}
		}
	}
	if checked < 25 {
		t.Fatalf("the oracle checked only %d uses: the fixture lost its references", checked)
	}
}
