// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// halfPrice is the demo's flex and batch price: half of small-1's sync price.
var halfPrice = core.Price{Input: 0.5, Output: 2}

// accountSnap is a snapshot of model small-1 as the batch demo has it: 1 and 4 USD per million input and output
// tokens; tier 0 fake-a on sync, flex and batch, tier 1 fake-b on sync and batch; flex and batch at half price.
func accountSnap() *core.Snapshot {
	half := func() *core.Price { p := halfPrice; return &p }
	m := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 4},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{
				{Vendor: "fake-a", VendorModel: "s1"},
				{Vendor: "fake-a", VendorModel: "s1", Lane: core.LaneFlex, ServiceTier: "flex", Price: half()},
				{Vendor: "fake-a", VendorModel: "s1-batch", Lane: core.LaneBatch, Price: half()},
			}},
			{Vendors: []core.RouteVendor{
				{Vendor: "fake-b", VendorModel: "small-one"},
				{Vendor: "fake-b", VendorModel: "small-one", Lane: core.LaneBatch, Price: half()},
			}},
		}}
	return &core.Snapshot{Project: "p1", Models: map[string]core.ModelSpec{"small-1": m}}
}

// accountRes is a resolve of small-1 whose Model is snap's model.
func accountRes(snap *core.Snapshot) *core.Resolved {
	return &core.Resolved{Operation: "support.summarize", Type: core.TypeChat, ModelName: "small-1", Model: snap.Models["small-1"]}
}

// accountTick is a round that prices with pricing.Pricer.
func accountTick() *Tick { return &Tick{Parts: api.Parts{Pricer: pricing.Pricer{}}} }

// million is 1,000,000 input and 1,000,000 output tokens: 5.00 USD at small-1's sync price, 2.50 at half.
var million = core.Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}

// fakeBSync gives fake-b's sync entry a price of its own, 2 and 8: the million then costs 10.00 there.
func fakeBSync(snap *core.Snapshot) {
	m := snap.Models["small-1"]
	m.Route[1].Vendors[0].Price = &core.Price{Input: 2, Output: 8}
	snap.Models["small-1"] = m
}

func wantSync(t *testing.T, what string, got float64, ok bool, want float64, wantOK bool) {
	t.Helper()
	if got != want || ok != wantOK {
		t.Errorf("%s: %v %v, want %v %v", what, got, ok, want, wantOK)
	}
}

// fake-a's attempts are priced at fake-a's sync entry, which bills at the model's price: 5.00. The answer
// depends only on the vendor, not on the lane the attempt ran on. A money rule.
func TestAccountFakeA(t *testing.T) {
	snap := accountSnap()
	got, ok := syncAccountant{}.SyncEquivalent(accountTick(), accountRes(snap), "fake-a", million)
	wantSync(t, "fake-a", got, ok, 5, true)
}

// fake-b's attempts are priced at fake-b's own sync entry, not the route's first: its price of 2 and 8 makes
// the million 10.00. A money rule.
func TestAccountOtherVendorsSyncEntry(t *testing.T) {
	snap := accountSnap()
	fakeBSync(snap)
	got, ok := syncAccountant{}.SyncEquivalent(accountTick(), accountRes(snap), "fake-b", million)
	wantSync(t, "fake-b", got, ok, 10, true)
}

// A vendor with no sync entry of its own (fake-c, batch only) is priced at the route's first sync entry,
// fake-a's: 5.00. With settings that name the vendors [fake-b], the first sync entry is fake-b's: 10.00.
// A money rule.
func TestAccountFirstSyncEntryFallback(t *testing.T) {
	snap := accountSnap()
	fakeBSync(snap)
	m := snap.Models["small-1"]
	p := halfPrice
	m.Route[1].Vendors = append(m.Route[1].Vendors, core.RouteVendor{Vendor: "fake-c", VendorModel: "c1", Lane: core.LaneBatch, Price: &p})
	snap.Models["small-1"] = m
	res := accountRes(snap)
	got, ok := syncAccountant{}.SyncEquivalent(accountTick(), res, "fake-c", million)
	wantSync(t, "fake-c", got, ok, 5, true)

	res.Settings.Vendors = []string{"fake-b"}
	got, ok = syncAccountant{}.SyncEquivalent(accountTick(), res, "fake-c", million)
	wantSync(t, "fake-c with vendors [fake-b]", got, ok, 10, true)
}

// No resolve, or a route with no sync entry, gives no sync equivalent.
func TestAccountNoSyncEntry(t *testing.T) {
	got, ok := syncAccountant{}.SyncEquivalent(accountTick(), nil, "fake-a", million)
	wantSync(t, "nil res", got, ok, 0, false)

	snap := accountSnap()
	m := snap.Models["small-1"]
	m.Route = []core.Tier{{Vendors: []core.RouteVendor{m.Route[0].Vendors[2]}}, {Vendors: []core.RouteVendor{m.Route[1].Vendors[1]}}}
	snap.Models["small-1"] = m
	got, ok = syncAccountant{}.SyncEquivalent(accountTick(), accountRes(snap), "fake-a", million)
	wantSync(t, "batch entries only", got, ok, 0, false)
}

// No usage is 0 at the sync price too.
func TestAccountNoUsage(t *testing.T) {
	got, ok := syncAccountant{}.SyncEquivalent(accountTick(), accountRes(accountSnap()), "fake-a", core.Usage{})
	wantSync(t, "no usage", got, ok, 0, true)
}

// The ledger function's rules for one attempt: no usage is 0; a sync attempt is its own; a batch attempt on an
// entry with no price is its own cost and unpriced; a priced one is the Accountant's answer, at its vendor's sync
// entry on the snapshot's model, also when the row's resolve narrowed the route to sync entries; and when the
// model or the attempt's entry left the registry, its own cost. A money rule.
func TestAttemptSyncUSD(t *testing.T) {
	snap := accountSnap()
	tk := prepTick(t, func(p *api.Parts) {
		p.Registry = registry.New(snapStore{snap: snap}, time.Hour, slog.New(slog.DiscardHandler))
	})
	tk.Env.Steps.Accountant = syncAccountant{}
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.summarize"}
	chunk := &core.BatchChunk{Lane: core.LaneBatch, Model: "small-1", Vendor: "fake-a", VendorModel: "s1-batch"}
	batchEntry := snap.Models["small-1"].Route[0].Vendors[2]
	// The resolve a row runs under holds only the sync route, as the resolver builds it.
	res := accountRes(snap)
	res.Model.Route = []core.Tier{{Vendors: []core.RouteVendor{snap.Models["small-1"].Route[0].Vendors[0]}}}
	attemptOf := func(rv core.RouteVendor, c *core.BatchChunk, u core.Usage) (attempt, core.CallRow) {
		a := attempt{Job: job, Res: res, Chunk: c, Target: core.Target{Route: rv}, Usage: u}
		return a, callRow(tk, a)
	}

	a, row := attemptOf(batchEntry, chunk, million)
	if row.CostUSD != 2.5 {
		t.Fatalf("the batch attempt costs %v, want 2.5", row.CostUSD)
	}
	usd, unpriced := attemptSyncUSD(tk, a, row)
	wantSync(t, "priced batch attempt", usd, unpriced, 5, false)

	a, row = attemptOf(batchEntry, chunk, core.Usage{})
	usd, unpriced = attemptSyncUSD(tk, a, row)
	wantSync(t, "no usage", usd, unpriced, 0, false)

	a, row = attemptOf(batchEntry, chunk, million)
	row.Lane, row.CostUSD = core.LaneSync, 4.75
	usd, unpriced = attemptSyncUSD(tk, a, row)
	wantSync(t, "sync attempt", usd, unpriced, 4.75, false)

	unpricedEntry := batchEntry
	unpricedEntry.Price = nil
	a, row = attemptOf(unpricedEntry, chunk, million)
	usd, unpriced = attemptSyncUSD(tk, a, row)
	wantSync(t, "unpriced batch entry", usd, unpriced, 5, true)

	gone := *chunk
	gone.Model = "small-0"
	a, row = attemptOf(batchEntry, &gone, million)
	row.CostUSD = 2.5
	usd, unpriced = attemptSyncUSD(tk, a, row)
	wantSync(t, "model gone", usd, unpriced, 2.5, false)

	gone = *chunk
	gone.Vendor = "fake-z"
	a, row = attemptOf(batchEntry, &gone, million)
	usd, unpriced = attemptSyncUSD(tk, a, row)
	wantSync(t, "entry gone", usd, unpriced, 2.5, false)
}
