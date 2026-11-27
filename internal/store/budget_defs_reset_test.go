// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestBudgetWriteResetsDefs: an object write deletes the budget_defs rows of a count definition a put brings
// in, and every row of a deleted budget; an edit that keeps the count definition, a dry run and the other
// budgets keep theirs.
func TestBudgetWriteResetsDefs(t *testing.T) {
	st := budgetTestStore(t)
	ctx := context.Background()
	now := time.Now()
	const (
		wide   = `{"split_by":["tenant"],"limit":10}`
		narrow = `{"match":{"tenant":["t1"]},"split_by":["tenant"],"limit":10}`
	)
	spec := func(js string) core.BudgetSpec {
		t.Helper()
		var s core.BudgetSpec
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		return s.Defaults()
	}
	put := func(in core.PutObject) {
		t.Helper()
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s: %v", in.Name, err)
		}
	}
	count := func(name, js string) {
		t.Helper()
		if err := st.Recount(ctx, "demo", name, spec(js), now); err != nil {
			t.Fatal(err)
		}
	}
	// defs reads counted_at by budget and definition; a definition with no row is absent.
	defs := func() map[[2]string]time.Time {
		t.Helper()
		all, err := st.BudgetDefs(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		out := map[[2]string]time.Time{}
		for _, d := range all {
			if d.CountedAt == nil {
				t.Fatalf("definition %s/%s is not counted", d.Budget, d.DefHash)
			}
			out[[2]string{d.Budget, d.DefHash}] = *d.CountedAt
		}
		return out
	}
	key := func(name, js string) [2]string { return [2]string{name, spec(js).CountHash()} }
	want := func(step string, keys ...[2]string) map[[2]string]time.Time {
		t.Helper()
		got := defs()
		if len(got) != len(keys) {
			t.Errorf("%s: definitions %v, want %v", step, got, keys)
		}
		for _, k := range keys {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: no row for %v; rows %v", step, k, got)
			}
		}
		return got
	}

	put(budgetPut(core.KindBudget, "b", wide))
	put(budgetPut(core.KindBudget, "other", wide))
	count("b", wide)
	count("other", wide)
	before := want("counted", key("b", wide), key("other", wide))

	// Edits that keep the count definition keep the row as it was counted.
	put(budgetPut(core.KindBudget, "b", `{"split_by":["tenant"],"limit":20}`))
	put(budgetPut(core.KindBudget, "b", `{"split_by":["tenant"],"limit":20,"bucket_limits":{"t-big":50}}`))
	after := want("after a limit and a bucket_limits edit", key("b", wide), key("other", wide))
	if !after[key("b", wide)].Equal(before[key("b", wide)]) {
		t.Errorf("a limit edit changed counted_at: %v, was %v", after[key("b", wide)], before[key("b", wide)])
	}

	// A new definition: its own row is the recount's to make; the old one stays until the definition comes back.
	put(budgetPut(core.KindBudget, "b", narrow))
	want("after a match edit", key("b", wide), key("other", wide))
	count("b", narrow)
	want("narrow counted", key("b", wide), key("b", narrow), key("other", wide))

	// A dry run of going back writes nothing.
	dry := budgetPut(core.KindBudget, "b", wide)
	dry.DryRun = true
	put(dry)
	want("after a dry run", key("b", wide), key("b", narrow), key("other", wide))

	// Going back deletes the row of the definition that comes back.
	put(budgetPut(core.KindBudget, "b", wide))
	want("after going back", key("b", narrow), key("other", wide))
	count("b", wide)

	// A delete in a batch deletes every row of that budget; the batch's other edit keeps its row.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		budgetPut(core.KindBudget, "b", ""),
		budgetPut(core.KindBudget, "other", `{"split_by":["tenant"],"limit":30}`),
	}); err != nil {
		t.Fatal(err)
	}
	want("after the delete", key("other", wide))

	// A budget created with a stale row of its definition (as one deleted before deletes reset it) loses it.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO budget_defs (project, budget, def_hash, counted_at) VALUES ('demo', 'b', $1, now())`,
		spec(wide).CountHash()); err != nil {
		t.Fatal(err)
	}
	put(budgetPut(core.KindBudget, "b", wide))
	want("after creating it again", key("other", wide))
}
