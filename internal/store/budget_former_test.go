// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// formerRow is a trusted row on vendor fake-a with the given model and operation.
func formerRow(model, op string, cost float64, at time.Time) core.CallRow {
	r := countRow("fake-a", "", cost, at)
	r.Model, r.Operation = model, op
	return r
}

// putRenamed puts the objects the rows' current names name, so a budget may name them: model small-2 and operation
// support.answer. Nothing renames here: the budgets carry former_names as written.
func putRenamed(t *testing.T, st *store.PG) {
	t.Helper()
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindModel, "small-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-2"}]}]}`},
		{core.KindOperation, "support.answer", `{"group":"support","type":"chat","settings":{"model":"small-2"}}`},
	} {
		in := core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(context.Background(), in); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
}

func TestBudgetCountsFormerNames(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	putRenamed(t, st)
	now := time.Now().UTC()
	// Rows from before the rename (small-1, support.reply) and after it (small-2, support.answer).
	if _, err := st.InsertCalls(ctx, []core.CallRow{
		formerRow("small-1", "support.reply", 1, now), formerRow("small-2", "support.answer", 2, now), formerRow("large-1", "agents.plan", 4, now),
	}); err != nil {
		t.Fatal(err)
	}
	flat := explainPut(t, st, "demo", "small", `{"match":{"model":["small-2"]},"former_names":{"model":{"small-1":"small-2"}},"limit":100}`)
	split := explainPut(t, st, "demo", "by-op", `{"split_by":["operation"],"former_names":{"operation":{"support.reply":"support.answer"}},"limit":100}`)
	both := explainPut(t, st, "demo", "by-model-op", `{"split_by":["model","operation"],"former_names":{"model":{"small-1":"small-2"},"operation":{"support.reply":"support.answer"}},"limit":100}`)
	others := explainPut(t, st, "demo", "others", `{"exclude":{"model":["small-2"]},"former_names":{"model":{"small-1":"small-2"}},"limit":100}`)
	specs := map[string]core.BudgetSpec{"small": flat, "by-op": split, "by-model-op": both, "others": others}
	for name, spec := range specs {
		if err := st.Recount(ctx, "demo", name, spec, now); err != nil {
			t.Fatalf("recount %s: %v", name, err)
		}
	}
	if r := explainRead(t, st, "small", flat, now); math.Abs(r.Ledger-3) > 1e-9 {
		t.Fatalf("small counts %g, want 3 (1 under small-1 and 2 under small-2)", r.Ledger)
	}
	if r := explainRead(t, st, "others", others, now); math.Abs(r.Ledger-4) > 1e-9 {
		t.Fatalf("others counts %g, want 4: an excluded model's former name is excluded too", r.Ledger)
	}
	r := explainRead(t, st, "by-op", split, now)
	if math.Abs(r.LedgerBuckets["operation=support.answer"]-3) > 1e-9 || r.LedgerBuckets["operation=support.reply"] != 0 {
		t.Fatalf("buckets %v, want support.answer 3 and no support.reply bucket", r.LedgerBuckets)
	}
	if r := explainRead(t, st, "by-model-op", both, now); fmt.Sprint(r.LedgerBuckets) != "map[model=large-1,operation=agents.plan:4 model=small-2,operation=support.answer:3]" {
		t.Fatalf("two mapped dimensions: buckets %v", r.LedgerBuckets)
	}
	// A new row under the former name is counted live, the same way.
	if _, err := st.InsertCalls(ctx, []core.CallRow{formerRow("small-1", "support.reply", 8, now)}); err != nil {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "small", flat, now); math.Abs(r.Ledger-11) > 1e-9 {
		t.Fatalf("after a new old-name row: %g, want 11", r.Ledger)
	}
	if r := explainRead(t, st, "by-op", split, now); math.Abs(r.LedgerBuckets["operation=support.answer"]-11) > 1e-9 || len(r.LedgerBuckets) != 2 {
		t.Fatalf("after a new old-name row: buckets %v, want support.answer 11", r.LedgerBuckets)
	}

	// The SQL explain prints maps the bucket column with the former names written out, runs, and agrees.
	for _, name := range []string{"small", "by-op", "by-model-op"} {
		start, _ := specs[name].WindowAt(now)
		_, sql, err := st.LedgerSum(ctx, "demo", specs[name], start)
		if err != nil {
			t.Fatalf("%s: LedgerSum: %v", name, err)
		}
		if strings.Contains(sql, "$") {
			t.Errorf("%s: the printed SQL holds a placeholder:\n%s", name, sql)
		}
		var got float64
		if err := st.Pool().QueryRow(ctx, sql).Scan(&got); err != nil {
			t.Fatalf("%s: the printed SQL does not run: %v\n%s", name, err, sql)
		}
		if want := explainRead(t, st, name, specs[name], now).Ledger; math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: the printed SQL gives %g, the ledger %g\n%s", name, got, want, sql)
		}
	}
	start, _ := split.WindowAt(now)
	_, sql, _ := st.LedgerSum(ctx, "demo", split, start)
	if !strings.Contains(sql, `array_position(ARRAY['support.reply']::text[], operation)`) {
		t.Errorf("the printed SQL does not map the operation column:\n%s", sql)
	}

	// A preview of an unsaved spec buckets the same way. It reads the rows started before the time it is given.
	p, err := st.PreviewBudget(ctx, "demo", split, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range p.Windows[0].Buckets {
		names = append(names, fmt.Sprintf("%s=%g", b.Bucket, b.Spent))
	}
	if got := strings.Join(names, " "); got != "operation=agents.plan=4 operation=support.answer=11" {
		t.Fatalf("preview buckets %s", got)
	}
}

// A former name kept in the match list of a hand-written spec counts nothing: its rows count as the current name,
// which the match does not name. The counter and the ledger agree on it, and on an exempt entry that names the
// current model.
func TestBudgetFormerNamesAgree(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	putRenamed(t, st)
	now := time.Now().UTC()
	if _, err := st.InsertCalls(ctx, []core.CallRow{formerRow("small-1", "support.reply", 1, now), formerRow("small-2", "support.reply", 2, now)}); err != nil {
		t.Fatal(err)
	}
	until := now.Add(time.Hour).Format(time.RFC3339)
	for name, c := range map[string]struct {
		spec string
		want float64
	}{
		"stale":  {`{"match":{"model":["small-1"]},"former_names":{"model":{"small-1":"small-2"}},"limit":100}`, 0},
		"both":   {`{"match":{"model":["small-1","small-2"]},"former_names":{"model":{"small-1":"small-2"}},"limit":100}`, 3},
		"exempt": {`{"exempt":[{"models":["small-2"],"until":"` + until + `"}],"former_names":{"model":{"small-1":"small-2"}},"limit":100}`, 0},
	} {
		spec := explainPut(t, st, "demo", name, c.spec)
		if err := st.Recount(ctx, "demo", name, spec, now); err != nil {
			t.Fatal(err)
		}
		if r := explainRead(t, st, name, spec, now); math.Abs(r.Ledger-c.want) > 1e-9 {
			t.Errorf("%s counts %g, want %g", name, r.Ledger, c.want)
		}
	}
}

func TestSpendFormerNames(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	now := time.Now().UTC()
	if _, err := st.InsertCalls(ctx, []core.CallRow{
		formerRow("small-1", "support.reply", 1, now), formerRow("small-2", "support.answer", 2, now), formerRow("large-1", "agents.plan", 4, now),
	}); err != nil {
		t.Fatal(err)
	}
	keys := func(rows []core.SpendRow) string {
		var out []string
		for _, r := range rows {
			if !r.Total {
				out = append(out, fmt.Sprintf("%s=%g/%d", r.Key, r.CostUSD, r.Calls))
			}
		}
		return strings.Join(out, " ")
	}
	former := core.FormerNames{core.KindModel: {"small-1": "small-2"}, core.KindOperation: {"support.reply": "support.answer"}}

	rows, err := st.Spend(ctx, "demo", core.SpendFilter{By: "model", FormerNames: former})
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(rows); got != "large-1=4/1 small-2=3/2" {
		t.Fatalf("by model: %s, want small-1 summed into small-2", got)
	}
	if total := rows[len(rows)-1]; !total.Total || math.Abs(total.CostUSD-7) > 1e-9 {
		t.Fatalf("total %+v, want 7", total)
	}
	// With no former names, each name keeps its row, as before.
	if rows, err = st.Spend(ctx, "demo", core.SpendFilter{By: "model"}); err != nil || keys(rows) != "large-1=4/1 small-1=1/1 small-2=2/1" {
		t.Fatalf("by model without former names: %s %v", keys(rows), err)
	}
	// An operation filter on the current name matches the former name's rows too.
	if rows, err = st.Spend(ctx, "demo", core.SpendFilter{By: "operation", Operation: "support.answer", FormerNames: former}); err != nil {
		t.Fatal(err)
	}
	if got := keys(rows); got != "support.answer=3/2" {
		t.Fatalf("by operation, filtered on support.answer: %s", got)
	}
	// The group filter and the vendor key follow too.
	byVendor := core.FormerNames{core.KindVendor: {"fake-a": "fake-c"}, core.KindGroup: {"support": "help"}}
	if rows, err = st.Spend(ctx, "demo", core.SpendFilter{By: "vendor", Group: "help", FormerNames: byVendor}); err != nil {
		t.Fatal(err)
	}
	if got := keys(rows); got != "fake-c=7/3" {
		t.Fatalf("by vendor, filtered on group help: %s", got)
	}
	// By group, named or by default, the group key follows too.
	for _, by := range []string{"group", ""} {
		if rows, err = st.Spend(ctx, "demo", core.SpendFilter{By: by, FormerNames: byVendor}); err != nil || keys(rows) != "help=7/3" {
			t.Fatalf("by %q: %s %v, want support summed into help", by, keys(rows), err)
		}
	}
	// A filter on the former name still finds only its own rows.
	if rows, err = st.Spend(ctx, "demo", core.SpendFilter{By: "operation", Operation: "support.reply", FormerNames: former}); err != nil || keys(rows) != "support.answer=1/1" {
		t.Fatalf("by operation, filtered on support.reply: %s %v", keys(rows), err)
	}
	// By a key no rename changes, the rows are as before.
	if rows, err = st.Spend(ctx, "demo", core.SpendFilter{By: "status", FormerNames: former}); err != nil || keys(rows) != "ok=7/3" {
		t.Fatalf("by status: %s %v", keys(rows), err)
	}
}

func TestCallsFilterFormerNames(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	now := time.Now().UTC()
	if _, err := st.InsertCalls(ctx, []core.CallRow{
		formerRow("small-1", "support.reply", 1, now), formerRow("small-2", "support.answer", 2, now.Add(time.Second)),
		formerRow("large-1", "agents.plan", 4, now),
	}); err != nil {
		t.Fatal(err)
	}
	former := core.FormerNames{core.KindModel: {"small-1": "small-2"}, core.KindOperation: {"support.reply": "support.answer"},
		core.KindVendor: {"fake-b": "fake-a"}, core.KindGroup: {"help": "support"}}
	list := func(f core.CallFilter) string {
		t.Helper()
		f.FormerNames = former
		rows, _, err := st.ListCalls(ctx, "demo", f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Operation+"/"+r.Model)
		}
		return strings.Join(out, " ")
	}
	// Each row shows the name it was written with.
	if got := list(core.CallFilter{Operation: "support.answer"}); got != "support.answer/small-2 support.reply/small-1" {
		t.Fatalf("operation support.answer: %s", got)
	}
	if got := list(core.CallFilter{Model: "small-2"}); got != "support.answer/small-2 support.reply/small-1" {
		t.Fatalf("model small-2: %s", got)
	}
	// A filter on the former name still finds only its own rows.
	if got := list(core.CallFilter{Operation: "support.reply"}); got != "support.reply/small-1" {
		t.Fatalf("operation support.reply: %s", got)
	}
	if got := list(core.CallFilter{Vendor: "fake-a", Group: "support"}); strings.Count(got, "/") != 3 {
		t.Fatalf("vendor fake-a, group support: %s", got)
	}
	if got := list(core.CallFilter{Model: "large-1"}); got != "agents.plan/large-1" {
		t.Fatalf("model large-1: %s", got)
	}
}

// The call list's vendor and group filters follow former names, each on its own: rows on two vendors and two
// groups, where fake-b and help are former names of fake-a and support.
func TestCallsFilterFormerVendorAndGroup(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	now := time.Now().UTC()
	onB := countRow("fake-b", "", 1, now)
	onHelp := countRow("fake-a", "", 2, now.Add(time.Second))
	onHelp.Group = "help"
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 4, now.Add(2*time.Second)), onB, onHelp}); err != nil {
		t.Fatal(err)
	}
	former := core.FormerNames{core.KindVendor: {"fake-b": "fake-a"}, core.KindGroup: {"help": "support"}}
	count := func(f core.CallFilter) int {
		t.Helper()
		rows, _, err := st.ListCalls(ctx, "demo", f)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	for _, c := range []struct {
		name string
		f    core.CallFilter
		want int
	}{
		{"vendor fake-a, no former names", core.CallFilter{Vendor: "fake-a"}, 2},
		{"vendor fake-a", core.CallFilter{Vendor: "fake-a", FormerNames: former}, 3},
		{"vendor fake-b, a former name", core.CallFilter{Vendor: "fake-b", FormerNames: former}, 1},
		{"group support, no former names", core.CallFilter{Group: "support"}, 2},
		{"group support", core.CallFilter{Group: "support", FormerNames: former}, 3},
		{"group help, a former name", core.CallFilter{Group: "help", FormerNames: former}, 1},
	} {
		if got := count(c.f); got != c.want {
			t.Errorf("%s: %d rows, want %d", c.name, got, c.want)
		}
	}
}

// A budget that gains former_names, as a rename will write them, is a new definition: its recount counts the rows
// written under the former name, and the old definition keeps its own count.
func TestBudgetGainsFormerNames(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	putRenamed(t, st)
	now := time.Now().UTC()
	if _, err := st.InsertCalls(ctx, []core.CallRow{formerRow("small-1", "support.reply", 1, now), formerRow("small-2", "support.reply", 2, now)}); err != nil {
		t.Fatal(err)
	}
	before := explainPut(t, st, "demo", "small", `{"match":{"model":["small-2"]},"split_by":["model"],"limit":100}`)
	if err := st.Recount(ctx, "demo", "small", before, now); err != nil {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "small", before, now); math.Abs(r.LedgerBuckets["model=small-2"]-2) > 1e-9 || len(r.LedgerBuckets) != 1 {
		t.Fatalf("before the rename: %v, want model=small-2 2", r.LedgerBuckets)
	}
	after := explainPut(t, st, "demo", "small", `{"match":{"model":["small-2"]},"split_by":["model"],"former_names":{"model":{"small-1":"small-2"}},"limit":100}`)
	if after.CountHash() == before.CountHash() {
		t.Fatal("gaining former_names kept the count definition")
	}
	if err := st.Recount(ctx, "demo", "small", after, now); err != nil {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "small", after, now); math.Abs(r.LedgerBuckets["model=small-2"]-3) > 1e-9 || len(r.LedgerBuckets) != 1 {
		t.Fatalf("after the rename: %v, want model=small-2 3", r.LedgerBuckets)
	}
	if r := explainRead(t, st, "small", before, now); math.Abs(r.Ledger-2) > 1e-9 {
		t.Fatalf("the old definition reads %g, want 2", r.Ledger)
	}
	defs, err := st.BudgetDefs(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]bool{}
	for _, d := range defs {
		hashes[d.DefHash] = true
	}
	if !hashes[before.CountHash()] || !hashes[after.CountHash()] {
		t.Fatalf("defs %+v, want both definitions of small", defs)
	}
}

// What must not change: a spec with no former_names prints the SQL it printed before (no mapping, the match as
// written); former names of one field leave another field's buckets alone; and spend by a kind with no former
// names keeps each name's row even when other kinds have some.
func TestFormerNamesLeaveTheRestAlone(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	putRenamed(t, st)
	now := time.Now().UTC()
	if _, err := st.InsertCalls(ctx, []core.CallRow{
		formerRow("small-1", "support.reply", 1, now), formerRow("small-2", "support.answer", 2, now), countRow("fake-b", "", 4, now),
	}); err != nil {
		t.Fatal(err)
	}
	plain := explainPut(t, st, "demo", "plain", `{"match":{"model":["small-2","small-1"]},"split_by":["operation"],"limit":100}`)
	start, _ := plain.WindowAt(now)
	_, sql, err := st.LedgerSum(ctx, "demo", plain, start)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sql, "array_position") || !strings.Contains(sql, "GROUP BY operation") ||
		!strings.Contains(sql, "model = ANY(ARRAY['small-1', 'small-2']::text[])") {
		t.Errorf("a spec with no former_names prints other SQL:\n%s", sql)
	}
	if err := st.Recount(ctx, "demo", "plain", plain, now); err != nil {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "plain", plain, now); fmt.Sprint(r.LedgerBuckets) != "map[operation=support.answer:2 operation=support.reply:5]" {
		t.Errorf("plain buckets %v", r.LedgerBuckets)
	}
	// Former model names and a split by vendor: the vendor buckets are as written, the model rows merged.
	byVendor := explainPut(t, st, "demo", "by-vendor", `{"match":{"model":["small-2"]},"split_by":["vendor"],"former_names":{"model":{"small-1":"small-2"}},"limit":100}`)
	if err := st.Recount(ctx, "demo", "by-vendor", byVendor, now); err != nil {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "by-vendor", byVendor, now); fmt.Sprint(r.LedgerBuckets) != "map[vendor=fake-a:3 vendor=fake-b:4]" {
		t.Errorf("by-vendor buckets %v", r.LedgerBuckets)
	}
	// Spend by model with former operation names only: every model keeps its own row.
	rows, err := st.Spend(ctx, "demo", core.SpendFilter{By: "model", FormerNames: core.FormerNames{core.KindOperation: {"support.reply": "support.answer"}}})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range rows {
		if !r.Total {
			keys = append(keys, fmt.Sprintf("%s=%g", r.Key, r.CostUSD))
		}
	}
	if got := strings.Join(keys, " "); got != "small-1=5 small-2=2" {
		t.Errorf("spend by model: %s, want small-1=5 small-2=2", got)
	}
}
