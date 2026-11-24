// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budgetTestStore opens a store on a fresh migrated database with project demo holding vendors fake-a and fake-b,
// models small-1 (on fake-a) and small-2 (on fake-b), group support and operation support.reply on small-1. It
// closes the store when the test ends.
func budgetTestStore(t *testing.T) *PG {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn := freshDatabase(ctx, t)
	raw := os.Getenv("BOBR_TEST_DATABASE_URL")
	if raw == "" {
		raw = defaultTestDatabaseURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + conn.Config().Database
	st, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`},
		{core.KindModel, "small-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"b-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
	} {
		if _, _, err := st.Put(ctx, budgetPut(o.kind, o.name, o.spec)); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	return st
}

// budgetPut is a write of one object of project demo; spec "" deletes it.
func budgetPut(kind core.Kind, name, spec string) core.PutObject {
	in := core.PutObject{Project: "demo", Kind: kind, Name: name, Reason: "test", Actor: "admin", ActorKind: "key"}
	if spec == "" {
		in.Delete = true
	} else {
		in.Spec = json.RawMessage(spec)
	}
	return in
}

// refusedWith fails unless err is kind and its text holds every want.
func refusedWith(t *testing.T, what string, err error, kind error, want ...string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: got %v, want %v", what, err, kind)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Fatalf("%s: %q does not hold %q", what, err, w)
		}
	}
}

func TestBudgetRefsRule(t *testing.T) {
	ctx := context.Background()
	st := budgetTestStore(t)
	put := func(kind core.Kind, name, spec string) error {
		_, _, err := st.Put(ctx, budgetPut(kind, name, spec))
		return err
	}

	err := put(core.KindBudget, "nope", `{"match":{"vendor":["no-such-vendor"]},"limit":1}`)
	refusedWith(t, "a missing vendor", err, core.ErrInvalid, "budget nope names vendor no-such-vendor, which does not exist")
	dry := budgetPut(core.KindBudget, "nope", `{"match":{"group":["nogroup"]},"limit":1}`)
	dry.DryRun = true
	_, _, err = st.Put(ctx, dry)
	refusedWith(t, "a dry run on a missing group", err, core.ErrInvalid, "budget nope names group nogroup, which does not exist")
	err = put(core.KindBudget, "nope", `{"exclude":{"model":["no-such-model"],"group":["nogroup"],"operation":["x.y"]},"limit":1}`)
	refusedWith(t, "missing names in exclude", err, core.ErrInvalid,
		"budget nope names group nogroup, which does not exist", "budget nope names model no-such-model, which does not exist",
		"budget nope names operation x.y, which does not exist")
	err = put(core.KindBudget, "nope", `{"match":{"group":["support"]},"limit":1,"switch_to":"no-such-model"}`)
	refusedWith(t, "a missing switch_to", err, core.ErrInvalid, "budget nope names model no-such-model, which does not exist")
	err = put(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},"budget_model":"no-such-model"}`)
	refusedWith(t, "a missing budget_model", err, core.ErrInvalid,
		"operation support.reply names model no-such-model as its budget_model, which does not exist")

	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindBudget, "unsorted-cap", `{"match":{"group":["unsorted"]},"limit":1}`},
		{core.KindBudget, "fake-a-monthly", `{"match":{"vendor":["fake-a"],"model":["small-1"],"group":["support"],"operation":["support.reply"]},"limit":100}`},
		{core.KindBudget, "support-monthly", `{"match":{"group":["support"]},"exclude":{"tenant":["t-free"]},"limit":50,"switch_to":"small-2","notify":["ops-hook"]}`},
		{core.KindOperation, "support.cheap", `{"group":"support","type":"chat","settings":{"model":"small-2"},"budget_model":"small-1"}`},
	} {
		if err := put(o.kind, o.name, o.spec); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}

	// Deleting what a budget or a budget_model names is a conflict that names the users.
	err = put(core.KindVendor, "fake-a", "")
	refusedWith(t, "delete vendor fake-a", err, core.ErrConflict, "vendor fake-a is still used by budget fake-a-monthly")
	err = put(core.KindModel, "small-1", "")
	refusedWith(t, "delete model small-1", err, core.ErrConflict, "operation support.cheap")
	err = put(core.KindModel, "small-2", "")
	refusedWith(t, "delete model small-2", err, core.ErrConflict, "budget support-monthly")
	err = put(core.KindGroup, "support", "")
	refusedWith(t, "delete group support", err, core.ErrConflict, "budget fake-a-monthly, budget support-monthly")
	err = put(core.KindOperation, "support.reply", "")
	refusedWith(t, "delete operation support.reply", err, core.ErrConflict, "operation support.reply is still used by budget fake-a-monthly")

	// Deleting the budget first frees what it named.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		budgetPut(core.KindBudget, "fake-a-monthly", ""), budgetPut(core.KindOperation, "support.reply", ""),
	}); err != nil {
		t.Fatalf("delete a budget and the operation it named: %v", err)
	}
}

// TestBudgetRefsRuleTexts checks the rule on its own: one problem per missing name, stable texts, an object that
// does not decode skipped, and a model name looked up in every kind of modelNameKinds.
func TestBudgetRefsRuleTexts(t *testing.T) {
	b, b2 := objKey{core.KindBudget, "b1"}, objKey{core.KindBudget, "b2"}
	objs := map[objKey]json.RawMessage{
		b:                            json.RawMessage(`{"match":{"vendor":["v2","v1"],"group":["unsorted"]},"exclude":{"model":["m9"]},"limit":1}`),
		b2:                           json.RawMessage(`{"match":{"group":["unsorted"]},"limit":1,"switch_to":"m9"}`),
		{core.KindBudget, "bad"}:     json.RawMessage(`{"match":{"vendor":["v9"]},"limit":1,"limits":2}`),
		{core.KindOperation, "o1"}:   json.RawMessage(`{"group":"unsorted","type":"chat","budget_model":"m8"}`),
		{core.KindOperation, "o2"}:   json.RawMessage(`{"group":"unsorted","type":"chat"}`),
		{core.KindVendor, "v1"}:      json.RawMessage(`{}`),
		{core.KindSettings, "other"}: json.RawMessage(`{}`),
	}
	got := budgetRefsRule(objs)
	// A missing model name is one problem per kind of modelNameKinds, in its order, all with one text.
	missingModel := func(from objKey, name, text string) []refProblem {
		var out []refProblem
		for _, kind := range modelNameKinds {
			out = append(out, refProblem{from, objKey{kind, name}, text})
		}
		return out
	}
	want := []refProblem{{b, objKey{core.KindVendor, "v2"}, "budget b1 names vendor v2, which does not exist"}}
	want = append(want, missingModel(b, "m9", "budget b1 names model m9, which does not exist")...)
	want = append(want, missingModel(b2, "m9", "budget b2 names model m9, which does not exist")...)
	want = append(want, missingModel(objKey{core.KindOperation, "o1"}, "m8",
		"operation o1 names model m8 as its budget_model, which does not exist")...)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n got  %+v\n want %+v", got, want)
	}

	const alias core.Kind = "test-alias"
	old := modelNameKinds
	modelNameKinds = append([]core.Kind{core.KindModel}, alias)
	t.Cleanup(func() { modelNameKinds = old })
	objs[objKey{alias, "m9"}] = json.RawMessage(`{}`)
	got = budgetRefsRule(objs)
	if len(got) != 3 || got[0].To != (objKey{core.KindVendor, "v2"}) || got[1].To != (objKey{core.KindModel, "m8"}) || got[2].To != (objKey{alias, "m8"}) {
		t.Fatalf("with test-alias m9: problems %+v, want vendor v2, then m8 to each model kind", got)
	}
}

// TestBudgetCap checks the cap on budgets per project, lowered to 2 for the test. Not parallel: it changes maxBudgets.
func TestBudgetCap(t *testing.T) {
	old := maxBudgets
	maxBudgets = 2
	t.Cleanup(func() { maxBudgets = old })
	ctx := context.Background()
	st := budgetTestStore(t)
	budget := func(name, limit string) core.PutObject {
		return budgetPut(core.KindBudget, name, `{"match":{"group":["support"]},"limit":`+limit+`}`)
	}
	for _, name := range []string{"b1", "b2"} {
		if _, _, err := st.Put(ctx, budget(name, "10")); err != nil {
			t.Fatalf("put %s: %v", name, err)
		}
	}
	const capText = "project demo would have 3 budgets; a project may have at most 2"
	_, _, err := st.Put(ctx, budget("b3", "10"))
	refusedWith(t, "a third budget", err, core.ErrInvalid, capText)
	dry := budget("b3", "10")
	dry.DryRun = true
	_, _, err = st.Put(ctx, dry)
	refusedWith(t, "a dry run of a third budget", err, core.ErrInvalid, capText)
	if _, _, err := st.Put(ctx, budget("b1", "20")); err != nil {
		t.Fatalf("replace budget b1: %v", err)
	}
	_, _, err = st.PutMany(ctx, []core.PutObject{budget("b3", "10"), budget("b4", "10")})
	refusedWith(t, "two new budgets in one batch", err, core.ErrInvalid, "project demo would have 4 budgets; a project may have at most 2")
	if _, _, err := st.PutMany(ctx, []core.PutObject{budgetPut(core.KindBudget, "b1", ""), budget("b3", "10")}); err != nil {
		t.Fatalf("delete one budget and add another in one batch: %v", err)
	}
	if _, _, err := st.Put(ctx, budgetPut(core.KindGroup, "billing", `{}`)); err != nil {
		t.Fatalf("a write of another kind at the cap: %v", err)
	}
	objs, err := st.ListObjects(ctx, "demo", core.KindBudget)
	if err != nil || len(objs) != 2 || objs[0].Name != "b2" || objs[1].Name != "b3" {
		t.Fatalf("budgets after the writes: %+v %v", objs, err)
	}

	// A project already above the cap, as one with a lowered cap is, may still replace or delete a budget.
	maxBudgets = 1
	if _, _, err := st.Put(ctx, budget("b2", "30")); err != nil {
		t.Fatalf("replace a budget above the cap: %v", err)
	}
	if _, _, err := st.Put(ctx, budgetPut(core.KindBudget, "b3", "")); err != nil {
		t.Fatalf("delete a budget above the cap: %v", err)
	}

	// With no budget among the puts the cap reads nothing: a nil transaction is never touched.
	if err := st.checkBudgetCap(ctx, nil, []core.PutObject{budgetPut(core.KindGroup, "billing", `{}`)}); err != nil {
		t.Fatalf("a put of another kind: %v", err)
	}
}
