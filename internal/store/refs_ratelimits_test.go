// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRateLimitRefsRuleTexts checks the rule on its own: one problem per missing name, stable texts, group unsorted
// always there, an object that does not decode skipped, and a model name looked up in every kind of modelNameKinds.
func TestRateLimitRefsRuleTexts(t *testing.T) {
	r1, r2 := objKey{core.KindRateLimit, "r1"}, objKey{core.KindRateLimit, "r2"}
	objs := map[objKey]json.RawMessage{
		r1:                           json.RawMessage(`{"match":{"group":["unsorted","g9"],"operation":["o1"]},"exclude":{"model":["m9"]},"rpm":5}`),
		r2:                           json.RawMessage(`{"match":{"operation":["o9"],"model":["m1"],"tenant":["acme"]},"rpm":5}`),
		{core.KindRateLimit, "bad"}:  json.RawMessage(`{"match":{"group":["g8"]},"rpm":0}`),
		{core.KindOperation, "o1"}:   json.RawMessage(`{"group":"unsorted","type":"chat"}`),
		{core.KindModel, "m1"}:       json.RawMessage(`{}`),
		{core.KindSettings, "other"}: json.RawMessage(`{}`),
	}
	got := rateLimitRefsRule(objs)
	want := []refProblem{{r1, objKey{core.KindGroup, "g9"}, "rate limit r1 names group g9, which does not exist"}}
	for _, kind := range modelNameKinds {
		want = append(want, refProblem{r1, objKey{kind, "m9"}, "rate limit r1 names model m9, which does not exist"})
	}
	want = append(want, refProblem{r2, objKey{core.KindOperation, "o9"}, "rate limit r2 names operation o9, which does not exist"})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n got  %+v\n want %+v", got, want)
	}
}

// TestRateLimitCap checks the cap on rate limits per project, lowered to 2 for the test. Not parallel: it changes
// maxRateLimits.
func TestRateLimitCap(t *testing.T) {
	old := maxRateLimits
	maxRateLimits = 2
	t.Cleanup(func() { maxRateLimits = old })
	ctx := context.Background()
	st := budgetTestStore(t)
	limit := func(name, rpm string) core.PutObject {
		return budgetPut(core.KindRateLimit, name, `{"match":{"group":["support"]},"rpm":`+rpm+`}`)
	}
	for _, name := range []string{"r1", "r2"} {
		if _, _, err := st.Put(ctx, limit(name, "10")); err != nil {
			t.Fatalf("put %s: %v", name, err)
		}
	}
	const capText = "project demo would have 3 rate limits; a project may have at most 2 rate limits"
	_, _, err := st.Put(ctx, limit("r3", "10"))
	refusedWith(t, "a third rate limit", err, core.ErrInvalid, capText)
	dry := limit("r3", "10")
	dry.DryRun = true
	_, _, err = st.Put(ctx, dry)
	refusedWith(t, "a dry run of a third rate limit", err, core.ErrInvalid, capText)
	if _, _, err := st.Put(ctx, limit("r1", "20")); err != nil {
		t.Fatalf("replace rate limit r1: %v", err)
	}
	_, _, err = st.PutMany(ctx, []core.PutObject{limit("r3", "10"), limit("r4", "10")})
	refusedWith(t, "two new rate limits in one batch", err, core.ErrInvalid,
		"project demo would have 4 rate limits; a project may have at most 2 rate limits")
	if _, _, err := st.PutMany(ctx, []core.PutObject{budgetPut(core.KindRateLimit, "r1", ""), limit("r3", "10")}); err != nil {
		t.Fatalf("delete one rate limit and add another in one batch: %v", err)
	}
	// Budgets count apart: a budget is no rate limit.
	if _, _, err := st.Put(ctx, budgetPut(core.KindBudget, "b1", `{"limit":1}`)); err != nil {
		t.Fatalf("a budget at the rate limit cap: %v", err)
	}
	objs, err := st.ListObjects(ctx, "demo", core.KindRateLimit)
	if err != nil || len(objs) != 2 || objs[0].Name != "r2" || objs[1].Name != "r3" {
		t.Fatalf("rate limits after the writes: %+v %v", objs, err)
	}

	// Deleting what a rate limit names is refused as still used.
	_, _, err = st.Put(ctx, budgetPut(core.KindGroup, "support", ""))
	refusedWith(t, "delete group support", err, core.ErrConflict, "rate_limit r2")

	// A project already above the cap, as one with a lowered cap is, may still replace or delete a rate limit.
	maxRateLimits = 1
	if _, _, err := st.Put(ctx, limit("r2", "30")); err != nil {
		t.Fatalf("replace a rate limit above the cap: %v", err)
	}
	if _, _, err := st.Put(ctx, budgetPut(core.KindRateLimit, "r3", "")); err != nil {
		t.Fatalf("delete a rate limit above the cap: %v", err)
	}

	// With no rate limit among the puts the cap reads nothing: a nil transaction is never touched.
	if err := st.checkRateLimitCap(ctx, nil, []core.PutObject{budgetPut(core.KindGroup, "billing", `{}`)}); err != nil {
		t.Fatalf("a put of another kind: %v", err)
	}

	// The snapshot carries the live rate limits with their defaults.
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.RateLimits; len(got) != 1 || got["r2"].RPM != 30 || got["r2"].Mode != core.RateLimitEnforce ||
		got["r2"].NoTenant != core.RateLimitSkip {
		t.Fatalf("snapshot rate limits %+v", got)
	}
}

// TestEntryRateLimitRuleTexts checks the route entry rule on its own: an entry that names a missing rate limit, one
// that names a rate limit counting calls, one that names a rate limit at entry, and one that names a rate limit that
// does not decode, which exists and is left to its own check.
func TestEntryRateLimitRuleTexts(t *testing.T) {
	m1 := objKey{core.KindModel, "m1"}
	objs := map[objKey]json.RawMessage{
		m1: json.RawMessage(`{"types":["chat"],"route":[{"vendors":[
			{"vendor":"a","vendor_model":"x","rate_limit":"gone"},
			{"vendor":"b","vendor_model":"x","rate_limit":"calls"}]},
			{"vendors":[{"vendor":"c","vendor_model":"x","rate_limit":"tries"},
			{"vendor":"d","vendor_model":"x","rate_limit":"bad"},
			{"vendor":"e","vendor_model":"x"}]}]}`),
		{core.KindRateLimit, "calls"}: json.RawMessage(`{"rpm":5}`),
		{core.KindRateLimit, "tries"}: json.RawMessage(`{"rpm":5,"at":"entry"}`),
		{core.KindRateLimit, "bad"}:   json.RawMessage(`{"rpm":0,"at":"entry"}`),
	}
	got := entryRateLimitRule(objs)
	want := []refProblem{
		{m1, objKey{core.KindRateLimit, "gone"}, "model m1 route[0].vendors[0] names rate limit gone, which does not exist"},
		{m1, objKey{core.KindRateLimit, "calls"}, "model m1 route[0].vendors[1] names rate limit calls, which counts calls, " +
			"not tries at an entry: set its at to entry"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n got  %+v\n want %+v", got, want)
	}
}
