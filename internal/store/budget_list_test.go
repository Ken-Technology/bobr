// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// blPut writes budget name of project demo with the spec js as admin, and returns the spec with its defaults.
func blPut(t *testing.T, st *store.PG, name, js string) core.BudgetSpec {
	t.Helper()
	in := core.PutObject{Project: "demo", Kind: core.KindBudget, Name: name, Spec: json.RawMessage(js), Reason: "test", Actor: "admin", ActorKind: "key"}
	if _, _, err := st.Put(context.Background(), in); err != nil {
		t.Fatalf("put budget %s: %v", name, err)
	}
	return budgetSpec(t, js)
}

// blDelete deletes budget name of project demo.
func blDelete(t *testing.T, st *store.PG, name string) {
	t.Helper()
	in := core.PutObject{Project: "demo", Kind: core.KindBudget, Name: name, Delete: true, Reason: "test", Actor: "admin", ActorKind: "key"}
	if _, _, err := st.Put(context.Background(), in); err != nil {
		t.Fatalf("delete budget %s: %v", name, err)
	}
}

// blDef writes the budget_defs row of the spec's current definition: counted, or still being recounted.
func blDef(t *testing.T, st *store.PG, name string, spec core.BudgetSpec, counted bool) {
	t.Helper()
	var countedAt *time.Time
	if counted {
		at := time.Now().UTC()
		countedAt = &at
	}
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO budget_defs (project, budget, def_hash, counted_at) VALUES ('demo', $1, $2, $3)`,
		name, spec.CountHash(), countedAt); err != nil {
		t.Fatal(err)
	}
}

// blSpend writes budget_spend rows of the spec's current definition in the window that starts at window: spent by bucket.
func blSpend(t *testing.T, st *store.PG, name string, spec core.BudgetSpec, window time.Time, spent map[string]float64) {
	t.Helper()
	var buckets []string
	var amounts []float64
	for b, s := range spent {
		buckets, amounts = append(buckets, b), append(amounts, s)
	}
	if _, err := st.Pool().Exec(context.Background(), `
		INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent)
		SELECT 'demo', $1, $2, $3, b, s FROM unnest($4::text[], $5::float8[]) AS t(b, s)`,
		name, spec.CountHash(), window, buckets, amounts); err != nil {
		t.Fatal(err)
	}
}

// blWant is what a test expects of one BudgetStatus.
type blWant struct {
	state              core.BudgetLevel
	spent, limit, used float64
	counts             map[core.BudgetLevel]int
}

// blCheck fails unless the status holds what want says, its def_hash is spec's, and it has no buckets.
func blCheck(t *testing.T, got core.BudgetStatus, spec core.BudgetSpec, want blWant) {
	t.Helper()
	if got.State != want.state || got.Spent != want.spent || got.Limit != want.limit || got.Used != want.used {
		t.Errorf("%s: state %s spent %g limit %g used %g, want %s %g %g %g", got.Name, got.State, got.Spent, got.Limit, got.Used,
			want.state, want.spent, want.limit, want.used)
	}
	if got.DefHash != spec.CountHash() {
		t.Errorf("%s: def_hash %s, want %s", got.Name, got.DefHash, spec.CountHash())
	}
	if !reflect.DeepEqual(got.BucketCounts, want.counts) {
		t.Errorf("%s: bucket_counts %v, want %v", got.Name, got.BucketCounts, want.counts)
	}
	if got.Buckets != nil || got.NextCursor != "" {
		t.Errorf("%s: the list answered buckets %v, cursor %q", got.Name, got.Buckets, got.NextCursor)
	}
	if !reflect.DeepEqual(got.Spec, spec) {
		t.Errorf("%s: spec %+v, want %+v (with defaults)", got.Name, got.Spec, spec)
	}
}

func TestListBudgetsStates(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	now := time.Now().UTC()

	if got, err := st.ListBudgets(ctx, "demo", now); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no budgets: %v %v, want an empty list", got, err)
	}

	type budget struct {
		name, spec string
		counted    *bool // nil: no budget_defs row
		spent      map[string]float64
		want       blWant
	}
	yes, no := true, false
	ok1 := map[core.BudgetLevel]int{core.BudgetLevelOK: 1}
	budgets := []budget{
		{"a-ok", `{"limit":5}`, &yes, nil, blWant{core.BudgetLevelOK, 0, 5, 0, ok1}},
		{"b-alert", `{"limit":5,"alert_at":[0.8,0.95]}`, &yes, map[string]float64{"": 4},
			blWant{core.BudgetLevelAlert, 4, 5, 0.8, map[core.BudgetLevel]int{core.BudgetLevelAlert: 1}}},
		{"c-exhausted", `{"limit":5}`, &yes, map[string]float64{"": 5},
			blWant{core.BudgetLevelExhausted, 5, 5, 1, map[core.BudgetLevel]int{core.BudgetLevelExhausted: 1}}},
		{"d-over", `{"limit":7}`, &yes, map[string]float64{"": 9},
			blWant{core.BudgetLevelOver, 9, 7, 9.0 / 7, map[core.BudgetLevel]int{core.BudgetLevelOver: 1}}},
		{"e-hard", `{"limit":7,"hard":true}`, &yes, map[string]float64{"": 9},
			blWant{core.BudgetLevelExhausted, 9, 7, 9.0 / 7, map[core.BudgetLevel]int{core.BudgetLevelExhausted: 1}}},
		{"f-no-def", `{"limit":5,"metric":"calls"}`, nil, map[string]float64{"": 1}, blWant{core.BudgetLevelCounting, 1, 5, 0.2, ok1}},
		{"g-uncounted", `{"limit":5,"window":"day"}`, &no, map[string]float64{"": 5},
			blWant{core.BudgetLevelCounting, 5, 5, 1, map[core.BudgetLevel]int{core.BudgetLevelExhausted: 1}}},
		{"h-total", `{"limit":5,"window":"total","starts_at":"2026-01-01T00:00:00Z"}`, &yes, map[string]float64{"": 1},
			blWant{core.BudgetLevelOK, 1, 5, 0.2, ok1}},
	}
	specs := map[string]core.BudgetSpec{}
	// Written in reverse, so the list's order is its own.
	for _, b := range slices.Backward(budgets) {
		spec := blPut(t, st, b.name, b.spec)
		specs[b.name] = spec
		if b.counted != nil {
			blDef(t, st, b.name, spec, *b.counted)
		}
		if b.spent != nil {
			start, _ := spec.WindowAt(now)
			blSpend(t, st, b.name, spec, start, b.spent)
		}
	}
	// A deleted budget, with spend and a counted definition, is not listed.
	gone := blPut(t, st, "i-deleted", `{"limit":5}`)
	blDef(t, st, "i-deleted", gone, true)
	start, _ := gone.WindowAt(now)
	blSpend(t, st, "i-deleted", gone, start, map[string]float64{"": 9})
	blDelete(t, st, "i-deleted")
	// A budget whose stored spec does not decode is left out, and hides no other.
	blPut(t, st, "j-poisoned", `{"limit":5}`)
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = '{"limit":"five"}' WHERE project = 'demo' AND kind = 'budget' AND name = 'j-poisoned'`); err != nil {
		t.Fatal(err)
	}

	got, err := st.ListBudgets(ctx, "demo", now)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, g := range got {
		names = append(names, g.Name)
	}
	if want := []string{"a-ok", "b-alert", "c-exhausted", "d-over", "e-hard", "f-no-def", "g-uncounted", "h-total"}; !slices.Equal(names, want) {
		t.Fatalf("listed %q, want %q", names, want)
	}
	for i, b := range budgets {
		blCheck(t, got[i], specs[b.name], b.want)
	}

	// The window: a month starts on the 1st and resets on the next; a day on its own; total never resets.
	monthStart, monthEnd := specs["a-ok"].WindowAt(now)
	if !got[0].WindowStart.Equal(monthStart) || got[0].ResetsAt == nil || !got[0].ResetsAt.Equal(monthEnd) {
		t.Errorf("a-ok: window %s, resets %v; want %s and %s", got[0].WindowStart, got[0].ResetsAt, monthStart, monthEnd)
	}
	dayStart, dayEnd := specs["g-uncounted"].WindowAt(now)
	if !got[6].WindowStart.Equal(dayStart) || got[6].ResetsAt == nil || !got[6].ResetsAt.Equal(dayEnd) {
		t.Errorf("g-uncounted: window %s, resets %v; want %s and %s", got[6].WindowStart, got[6].ResetsAt, dayStart, dayEnd)
	}
	if !got[7].WindowStart.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || got[7].ResetsAt != nil {
		t.Errorf("h-total: window %s, resets %v; want 2026-01-01 and none", got[7].WindowStart, got[7].ResetsAt)
	}

	// Another project sees none of them.
	newProject(t, st, "other")
	if other, err := st.ListBudgets(ctx, "other", now); err != nil || len(other) != 0 {
		t.Errorf("project other: %v %v, want no budgets", other, err)
	}
}

func TestListBudgetsSplit(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	now := time.Now().UTC()

	spec := blPut(t, st, "per-tenant", `{"split_by":["tenant"],"limit":3}`)
	blDef(t, st, "per-tenant", spec, true)
	start, _ := spec.WindowAt(now)
	blSpend(t, st, "per-tenant", spec, start, map[string]float64{"tenant=a": 1, "tenant=b": 3, "tenant=c": 4})
	empty := blPut(t, st, "split-empty", `{"split_by":["tenant","vendor"],"limit":3}`)
	blDef(t, st, "split-empty", empty, true)

	got, err := st.ListBudgets(ctx, "demo", now)
	if err != nil || len(got) != 2 {
		t.Fatalf("list: %v %v", got, err)
	}
	blCheck(t, got[0], spec, blWant{core.BudgetLevelOver, 8, 3, 4.0 / 3,
		map[core.BudgetLevel]int{core.BudgetLevelOK: 1, core.BudgetLevelExhausted: 1, core.BudgetLevelOver: 1}})
	// A split budget with no spend has no bucket yet.
	blCheck(t, got[1], empty, blWant{core.BudgetLevelOK, 0, 3, 0, map[core.BudgetLevel]int{}})

	// An exception raises tenant=c to 10: the same definition, so the same counts, and its state is what LimitFor says.
	raised := blPut(t, st, "per-tenant", `{"split_by":["tenant"],"limit":3,"bucket_limits":{"c":10}}`)
	if raised.CountHash() != spec.CountHash() || raised.LimitFor("tenant=c") != 10 {
		t.Fatalf("the exception changed the definition, or LimitFor reads %g", raised.LimitFor("tenant=c"))
	}
	got, err = st.ListBudgets(ctx, "demo", now)
	if err != nil {
		t.Fatal(err)
	}
	blCheck(t, got[0], raised, blWant{core.BudgetLevelExhausted, 8, 3, 1,
		map[core.BudgetLevel]int{core.BudgetLevelOK: 2, core.BudgetLevelExhausted: 1}})
	page, _, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "per-tenant", Bucket: "tenant=c", Now: now})
	if err != nil || len(page) != 1 {
		t.Fatalf("bucket tenant=c: %v %v", page, err)
	}
	if c := page[0]; c.Limit != raised.LimitFor("tenant=c") || c.State != core.BudgetLevelOK || c.Spent != 4 || c.Used != 0.4 || c.Remaining != 6 {
		t.Errorf("bucket tenant=c: %+v, want limit 10, state ok, spent 4, used 0.4, remaining 6", c)
	}
}

func TestBudgetBucketsPaging(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	now := time.Now().UTC()

	// 250 buckets with spends 0 to 124 twice, so equal shares sort by name; t001 has an exception of 0.5,
	// which puts it first.
	spec := blPut(t, st, "wide", `{"split_by":["tenant"],"limit":100,"bucket_limits":{"t001":0.5}}`)
	blDef(t, st, "wide", spec, true)
	start, _ := spec.WindowAt(now)
	spent := map[string]float64{}
	for i := range 250 {
		spent[fmt.Sprintf("tenant=t%03d", i)] = float64(i % 125)
	}
	blSpend(t, st, "wide", spec, start, spent)
	want := make([]string, 0, len(spent))
	for b := range spent {
		want = append(want, b)
	}
	slices.SortFunc(want, func(a, b string) int {
		return cmp.Or(cmp.Compare(spent[b]/spec.LimitFor(b), spent[a]/spec.LimitFor(a)), strings.Compare(a, b))
	})
	if want[0] != "tenant=t001" {
		t.Fatalf("the expected order starts with %s", want[0])
	}

	var got []core.BudgetBucket
	cursor := ""
	for page := range 3 {
		buckets, next, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "wide", Cursor: cursor, Limit: 100, Now: now})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		wantLen, wantNext := 100, next != ""
		if page == 2 {
			wantLen = 50
		}
		if len(buckets) != wantLen || wantNext != (page < 2) {
			t.Fatalf("page %d: %d buckets, next %q", page, len(buckets), next)
		}
		got, cursor = append(got, buckets...), next
	}
	var names []string
	for _, b := range got {
		names = append(names, b.Bucket)
	}
	if !slices.Equal(names, want) {
		t.Fatalf("the pages hold\n %q\nwant\n %q", names, want)
	}
	for _, b := range got {
		limit := spec.LimitFor(b.Bucket)
		state := core.BudgetLevelOK
		switch s := spent[b.Bucket]; {
		case s > limit:
			state = core.BudgetLevelOver
		case s == limit:
			state = core.BudgetLevelExhausted
		case s >= limit*0.8:
			state = core.BudgetLevelAlert
		}
		if b.Spent != spent[b.Bucket] || b.Limit != limit || b.Used != b.Spent/limit || b.Remaining != max(limit-b.Spent, 0) || b.State != state {
			t.Errorf("bucket %+v, want spent %g limit %g state %s", b, spent[b.Bucket], limit, state)
		}
	}

	// The default page is 100.
	if buckets, next, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "wide", Now: now}); err != nil || len(buckets) != 100 || next != "100" {
		t.Errorf("the default page: %d buckets, next %q, %v", len(buckets), next, err)
	}
	// One bucket by name, and one with no row: spend 0, state ok.
	for _, c := range []struct {
		bucket string
		want   core.BudgetBucket
	}{
		{"tenant=t001", core.BudgetBucket{Bucket: "tenant=t001", Spent: 1, Limit: 0.5, Used: 2, Remaining: 0, State: core.BudgetLevelOver}},
		{"tenant=t110", core.BudgetBucket{Bucket: "tenant=t110", Spent: 110, Limit: 100, Used: 1.1, Remaining: 0, State: core.BudgetLevelOver}},
		{"tenant=nobody", core.BudgetBucket{Bucket: "tenant=nobody", Spent: 0, Limit: 100, Used: 0, Remaining: 100, State: core.BudgetLevelOK}},
	} {
		buckets, next, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "wide", Bucket: c.bucket, Limit: 5, Now: now})
		if err != nil || next != "" || len(buckets) != 1 || !reflect.DeepEqual(buckets[0], c.want) {
			t.Errorf("bucket %s: %+v next %q %v, want %+v", c.bucket, buckets, next, err, c.want)
		}
	}
	// A cursor this store did not give, and a page above 1000, are refused.
	for _, f := range []core.BudgetBucketFilter{{Cursor: "abc"}, {Cursor: "-1"}, {Cursor: "1.5"}, {Limit: 1001}, {Limit: -1}} {
		f.Project, f.Budget, f.Now = "demo", "wide", now
		if _, _, err := st.BudgetBuckets(ctx, f); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("cursor %q, limit %d: %v, want core.ErrInvalid", f.Cursor, f.Limit, err)
		}
	}
	// A bucket the budget can never have is refused, not read as an empty one: another dimension, one too many,
	// any bucket of an unsplit budget, and a two-way split's dimensions out of core.BudgetDims order.
	blPut(t, st, "flat", `{"limit":5}`)
	blPut(t, st, "two", `{"split_by":["vendor","tenant"],"limit":5}`)
	for _, c := range []struct{ budget, bucket string }{
		{"wide", "vendor=fake-a"}, {"wide", "tenant=a,vendor=b"}, {"wide", "tenant"}, {"wide", "tenant=a,"},
		{"flat", "tenant=x"}, {"two", "vendor=b,tenant=a"}, {"two", "tenant=a"},
	} {
		_, _, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: c.budget, Bucket: c.bucket, Now: now})
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "budget "+c.budget+" ") {
			t.Errorf("budget %s, bucket %q: %v, want core.ErrInvalid naming the budget", c.budget, c.bucket, err)
		}
	}
	buckets, _, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "two", Bucket: "tenant=a,vendor=b", Now: now})
	if err != nil || len(buckets) != 1 || buckets[0].Spent != 0 || buckets[0].State != core.BudgetLevelOK {
		t.Errorf("budget two, bucket tenant=a,vendor=b: %+v %v, want one bucket at 0", buckets, err)
	}
	// A cursor past the end is an empty last page.
	if buckets, next, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "wide", Cursor: "300", Now: now}); err != nil || len(buckets) != 0 || next != "" {
		t.Errorf("past the end: %v %q %v", buckets, next, err)
	}
}

func TestBudgetBucketsWindow(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	now := time.Now().UTC()

	spec := blPut(t, st, "monthly", `{"limit":5}`)
	blDef(t, st, "monthly", spec, true)
	start, _ := spec.WindowAt(now)
	previous, _ := spec.WindowAt(start.Add(-time.Nanosecond))
	blSpend(t, st, "monthly", spec, previous, map[string]float64{"": 4})
	blSpend(t, st, "monthly", spec, start, map[string]float64{"": 1})
	// A row of an older definition in the current window does not count either.
	old := budgetSpec(t, `{"limit":5,"metric":"tokens"}`)
	blSpend(t, st, "monthly", old, start, map[string]float64{"": 3})

	buckets, next, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "monthly", Now: now})
	if err != nil || next != "" || len(buckets) != 1 || buckets[0].Bucket != "" || buckets[0].Spent != 1 {
		t.Fatalf("this window: %+v %q %v, want one bucket at 1", buckets, next, err)
	}
	list, err := st.ListBudgets(ctx, "demo", now)
	if err != nil || len(list) != 1 || list[0].Spent != 1 {
		t.Fatalf("list: %+v %v, want spent 1", list, err)
	}
	// Asked at a time in the previous window, it reads that window.
	buckets, _, err = st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "monthly", Now: previous})
	if err != nil || len(buckets) != 1 || buckets[0].Spent != 4 {
		t.Fatalf("the previous window: %+v %v, want one bucket at 4", buckets, err)
	}

	// An unsplit budget with no row reads as its one bucket at 0.
	quiet := blPut(t, st, "quiet", `{"limit":2}`)
	blDef(t, st, "quiet", quiet, true)
	buckets, next, err = st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: "quiet", Now: now})
	want := []core.BudgetBucket{{Bucket: "", Spent: 0, Limit: 2, Used: 0, Remaining: 2, State: core.BudgetLevelOK}}
	if err != nil || next != "" || !reflect.DeepEqual(buckets, want) {
		t.Fatalf("a quiet budget: %+v %q %v, want %+v", buckets, next, err, want)
	}
}

func TestBudgetBucketsNotFound(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	blPut(t, st, "gone", `{"limit":5}`)
	blDelete(t, st, "gone")
	for _, name := range []string{"gone", "nope"} {
		_, _, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo", Budget: name, Now: time.Now()})
		if !errors.Is(err, core.ErrNotFound) || !strings.Contains(err.Error(), name) {
			t.Errorf("budget %s: %v, want core.ErrNotFound naming it", name, err)
		}
	}
}
