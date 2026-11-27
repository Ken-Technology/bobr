// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// estimateRow is a trusted ok gateway row of project on (support.reply, small-1, vendor), started at at and
// costing cost.
func estimateRow(project, vendor string, cost float64, at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: project, StartedAt: at, Operation: "support.reply", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: "ok",
		CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
}

func TestRecentTryCosts(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	since := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return since.Add(time.Duration(i) * time.Minute) }

	var rows []core.CallRow
	// Key demo/fake-a: 250 tries, the i-th costing i and started at minute i.
	for i := 1; i <= 250; i++ {
		rows = append(rows, estimateRow("demo", "fake-a", float64(i), at(i)))
	}
	// Key other/fake-b, in another project: 3 tries, the first with every token count set, and an error
	// server_error try, which was sent and is kept.
	first := estimateRow("other", "fake-b", 0.5, at(10))
	first.Usage = core.Usage{InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 4, CacheWriteLongTokens: 8, ReasoningTokens: 16, OutputTokens: 32}
	serverErr := estimateRow("other", "fake-b", 0.25, at(20))
	serverErr.Status, serverErr.ErrorKind = "error", core.ErrServer
	rows = append(rows, first, serverErr, estimateRow("other", "fake-b", 0.75, at(30)))

	// Left out, each on key other/fake-b, which would hold 4 or more tries if one were kept.
	old := estimateRow("other", "fake-b", 9, since.Add(-time.Second))
	untrusted := estimateRow("other", "fake-b", 9, at(40))
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	refused := estimateRow("other", "fake-b", 9, at(41))
	refused.Status, refused.ErrorKind = "refused", core.ErrRefused
	// A response-cache hit reached no vendor: the gateway writes it with none, and it would add the key other/.
	hit := estimateRow("other", "", 0, at(46))
	hit.VendorModel, hit.CacheStatus, hit.CacheHitOf = "", core.CacheHit, first.CallID
	rows = append(rows, old, untrusted, refused, hit)
	for i, kind := range []core.ErrorKind{core.ErrBudget, core.ErrLimited, core.ErrCircuitOpen, core.ErrPrivacy} {
		r := estimateRow("other", "fake-b", 9, at(42+i))
		r.Status, r.ErrorKind = "error", kind
		rows = append(rows, r)
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}

	got, err := st.RecentTryCosts(ctx, since, 200)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string][]core.TryCost{}
	for i, c := range got {
		if i > 0 && c.StartedAt.Before(got[i-1].StartedAt) {
			t.Fatalf("try %d started at %v, before try %d at %v: want oldest first", i, c.StartedAt, i-1, got[i-1].StartedAt)
		}
		if c.Operation != "support.reply" || c.Model != "small-1" {
			t.Errorf("try %d: %+v, want operation support.reply, model small-1", i, c)
		}
		byKey[c.Project+"/"+c.Vendor] = append(byKey[c.Project+"/"+c.Vendor], c)
	}
	if len(byKey) != 2 {
		t.Fatalf("%d keys %v, want demo/fake-a and other/fake-b: the cache hit is left out", len(byKey), byKey)
	}

	a := byKey["demo/fake-a"]
	if len(a) != 200 {
		t.Fatalf("demo/fake-a: %d tries, want the newest 200", len(a))
	}
	for i, c := range a {
		want := float64(51 + i) // tries 51 to 250, oldest first
		if c.CostUSD != want || !c.StartedAt.Equal(at(51+i)) || c.Tokens != 0 {
			t.Fatalf("demo/fake-a try %d: %+v, want cost %g at %v with 0 tokens", i, c, want, at(51+i))
		}
	}

	b := byKey["other/fake-b"]
	if len(b) != 3 {
		t.Fatalf("other/fake-b: %d tries %+v, want 3: the old, untrusted, refused, budget, limited, circuit_open and privacy rows are left out", len(b), b)
	}
	for i, want := range []struct {
		cost   float64
		tokens int64
	}{{0.5, 63}, {0.25, 0}, {0.75, 0}} {
		if b[i].CostUSD != want.cost || b[i].Tokens != want.tokens {
			t.Errorf("other/fake-b try %d: cost %g, tokens %d; want %g, %d", i, b[i].CostUSD, b[i].Tokens, want.cost, want.tokens)
		}
	}

	// perKey cuts every key, and since leaves out what started before it.
	got, err = st.RecentTryCosts(ctx, at(249), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Project != "demo" || got[0].CostUSD != 250 {
		t.Errorf("since minute 249, 1 per key: %+v, want demo's try of 250 alone", got)
	}
}

// The seed reads each project's rows through an index that starts with project, never the whole ledger:
// with sequential scans off, every scan of calls in its plan holds project = in its index condition.
func TestRecentTryCostsReadsOneProjectAtATime(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := tx.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+store.RecentTryCostsSQL, time.Now(), 200).Scan(&out); err != nil {
		t.Fatal(err)
	}
	var plan []struct{ Plan map[string]any }
	if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan) != 1 {
		t.Fatalf("plan %s: %v", out, err)
	}
	scans := 0
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if n["Relation Name"] == "calls" {
			scans++
			cond, _ := n["Index Cond"].(string)
			if cond == "" {
				cond, _ = n["Recheck Cond"].(string) // a bitmap heap scan
			}
			if !strings.Contains(cond, "project = ") {
				t.Errorf("%v on calls with condition %q, want one holding project =\n%s", n["Node Type"], cond, out)
			}
		}
		children, _ := n["Plans"].([]any)
		for _, c := range children {
			if m, ok := c.(map[string]any); ok {
				walk(m)
			}
		}
	}
	walk(plan[0].Plan)
	if scans == 0 {
		t.Errorf("the plan reads no calls:\n%s", out)
	}
}
