// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// heldFile writes file (demo.yaml when "") with n models acme/swift-h0 to acme/swift-h<n-1>, one offer each at demo-a,
// priced input 1, output 4 unless prices names the offer's index ({input, output}).
func heldFile(t *testing.T, e *dbEnv, file, sourceURL string, n int, prices map[int][2]float64) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "version: 1\nsource_url: %s\nmodels:\n", sourceURL)
	for i := range n {
		p, ok := prices[i]
		if !ok {
			p = [2]float64{1, 4}
		}
		fmt.Fprintf(&b, "  - id: acme/swift-h%d\n    release_date: \"2026-01-15\"\n    status: ga\n    input_modalities: [text]\n"+
			"    output_modalities: [text]\n    offers:\n      - provider: demo-a\n        id: swift-h%d\n"+
			"        price: {input: %s, output: %s}\n        context_window: 128000\n        max_output: 8192\n", i, i, guardNum(p[0]), guardNum(p[1]))
	}
	if err := os.WriteFile(filepath.Join(e.dir, cmp.Or(file, "demo.yaml")), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

const heldURL = "https://example.com/acme/catalog"

// heldRun runs source a minute after the last run.
func heldRun(t *testing.T, e *dbEnv, source string, opts RunOptions) RunResult {
	t.Helper()
	e.clock.Add(time.Minute)
	rr, err := e.s.Run(context.Background(), source, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	return rr
}

// heldPriceOf is the stored price of demo-a/<model>.
func heldPriceOf(t *testing.T, e *dbEnv, model string) core.Price {
	t.Helper()
	offers, err := e.st.OffersFor(context.Background(), "demo-a", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range offers {
		if o.ProviderModel == model {
			return o.Price
		}
	}
	t.Fatalf("no offer demo-a/%s", model)
	return core.Price{}
}

// heldItems is the server's guard items with status, by subject.
func heldItems(t *testing.T, e *dbEnv, status string) map[string]core.ReviewItem {
	t.Helper()
	items, err := e.st.ListReview(context.Background(), core.ReviewQuery{Status: status, Kind: "guard", All: true})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.ReviewItem{}
	for _, it := range items {
		out[it.Subject] = it
	}
	return out
}

// heldNotices is the rendered catalog.guarded notices of rr.
func heldNotices(rr RunResult) []string {
	var out []string
	for _, n := range rr.Notices {
		if n.Type == "catalog.guarded" {
			out = append(out, renderGuarded(n))
		}
	}
	return out
}

// heldDemo runs demo once on 20 offers at input 1, output 4: its first good run.
func heldDemo(t *testing.T) *dbEnv {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	heldFile(t, e, "", heldURL, 20, nil)
	if rr := heldRun(t, e, "demo", RunOptions{}); rr.Run.Status != "ok" {
		t.Fatalf("first run: %+v", rr.Run)
	}
	return e
}

const heldH3 = "offer demo-a/swift-h3 price.input would change from 1 to 10: more than 3x"

// One refused price of twenty holds that price: the run writes the rest and ends ok, the offer keeps its stored price,
// and one guard item and one catalog.guarded notice say so.
func TestHeldPriceHoldsOnlyThatPrice(t *testing.T) {
	e := heldDemo(t)
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 5: {1.5, 4}})
	rr := heldRun(t, e, "demo", RunOptions{})
	if r := rr.Run; r.Status != "ok" || r.Error != "" || r.Counts["prices_held"] != 1 || r.Counts["offers_changed"] != 1 {
		t.Fatalf("run %+v, want ok, 1 price held and swift-h5's price written", r)
	}
	if p := heldPriceOf(t, e, "swift-h3"); p.Input != 1 || p.Output != 4 {
		t.Errorf("swift-h3 price %+v, want 1 / 4 kept", p)
	}
	if p := heldPriceOf(t, e, "swift-h5"); p.Input != 1.5 {
		t.Errorf("swift-h5 price %+v, want 1.5 written", p)
	}
	items := heldItems(t, e, "open")
	it, ok := items["demo:offer:demo-a/swift-h3 price"]
	if len(items) != 1 || !ok {
		t.Fatalf("open guard items %v, want the held price alone", items)
	}
	var d struct {
		RunID  int64      `json:"run_id"`
		Source string     `json:"source"`
		Guard  string     `json:"guard"`
		Text   string     `json:"text"`
		Scope  string     `json:"scope"`
		Offer  string     `json:"offer"`
		Stored core.Price `json:"stored"`
		Price  core.Price `json:"price"`
	}
	if err := json.Unmarshal(it.Details, &d); err != nil || d.RunID != rr.Run.ID || d.Source != "demo" || d.Guard != "price" ||
		d.Text != heldH3 || d.Scope != "price" || d.Offer != "demo-a/swift-h3" || d.Stored.Input != 1 || d.Price.Input != 10 || d.Price.Output != 4 {
		t.Errorf("details %+v %v", d, err)
	}
	want := fmt.Sprintf("Catalog source demo held 1 price: run %d wrote the rest of its batch, and each held offer keeps its stored price.\n"+
		"- %s\n"+
		"Each held price is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, writes that price.",
		rr.Run.ID, heldH3)
	if got := heldNotices(rr); len(got) != 1 || got[0] != want {
		t.Errorf("catalog.guarded notices %q, want\n%s", got, want)
	}

	// A dry run says the same in its counts and opens nothing.
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 7: {1.2, 4}})
	dry := heldRun(t, e, "demo", RunOptions{DryRun: true})
	if dry.Run.Status != "dry_run" || dry.Run.Counts["prices_held"] != 1 || len(heldItems(t, e, "open")) != 1 || len(heldNotices(dry)) != 0 {
		t.Errorf("dry run %+v", dry.Run)
	}
}

// The held price's item stays while the source reads the same value; another value replaces it; the price coming
// back closes it.
func TestHeldPriceItemFollowsTheValue(t *testing.T) {
	e := heldDemo(t)
	ctx := context.Background()
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}})
	heldRun(t, e, "demo", RunOptions{})
	before := heldItems(t, e, "open")["demo:offer:demo-a/swift-h3 price"]

	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 5: {2, 4}}) // another price moves, so the file differs
	same := heldRun(t, e, "demo", RunOptions{})
	after := heldItems(t, e, "open")["demo:offer:demo-a/swift-h3 price"]
	if same.Run.Status != "ok" || same.Run.Counts["prices_held"] != 1 || after.ID != before.ID || len(heldNotices(same)) != 0 {
		t.Fatalf("same value: run %+v, item %d (was %d), notices %v; want the item kept and no notice", same.Run, after.ID, before.ID, heldNotices(same))
	}

	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {20, 4}, 5: {2, 4}})
	other := heldRun(t, e, "demo", RunOptions{})
	closed, err := e.s.Item(ctx, "demo", before.ID)
	now := heldItems(t, e, "open")["demo:offer:demo-a/swift-h3 price"]
	if err != nil || closed.Status != "closed" || closed.ResolvedBy != "catalog" ||
		closed.Reason != fmt.Sprintf("run %d of source demo read another price", other.Run.ID) || now.ID == before.ID || len(heldNotices(other)) != 1 {
		t.Fatalf("another value: closed %+v %v, open %+v, notices %v", closed, err, now, heldNotices(other))
	}

	// The caller read the item before the run closed it: accepting it now writes nothing.
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: before.ID, Actor: "ana@example.com", ActorKind: "user"}
	if _, _, err := e.s.AcceptGuard(ctx, act, before); !errors.Is(err, core.ErrConflict) ||
		err.Error() != fmt.Sprintf("review item %d is already closed", before.ID) || heldPriceOf(t, e, "swift-h3").Input != 1 {
		t.Fatalf("accepting the closed item: %v, swift-h3 %+v", err, heldPriceOf(t, e, "swift-h3"))
	}

	heldFile(t, e, "", heldURL, 20, map[int][2]float64{5: {2, 4}})
	back := heldRun(t, e, "demo", RunOptions{})
	gone, err := e.s.Item(ctx, "demo", now.ID)
	if back.Run.Status != "ok" || back.Run.Counts["prices_held"] != 0 || len(heldItems(t, e, "open")) != 0 || err != nil ||
		gone.Status != "closed" || gone.Reason != fmt.Sprintf("run %d of source demo no longer finds it", back.Run.ID) {
		t.Fatalf("back to the stored price: run %+v, item %+v %v", back.Run, gone, err)
	}
}

// Accepting a held price writes that one price, as one catalog change under the run that held it, and runs nothing;
// a stored price that moved since refuses it.
func TestHeldPriceAccept(t *testing.T) {
	e := heldDemo(t)
	ctx := context.Background()
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}})
	held := heldRun(t, e, "demo", RunOptions{})
	it := heldItems(t, e, "open")["demo:offer:demo-a/swift-h3 price"]
	runs := e.count(t, "catalog_runs", "")
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: it.ID, Actor: "ana@example.com", ActorKind: "user", Reason: "the new price is right"}

	dry := act
	dry.DryRun = true
	if run, got, err := e.s.AcceptGuard(ctx, dry, it); err != nil || run.ID != 0 || got.Status != "accepted" || heldPriceOf(t, e, "swift-h3").Input != 1 {
		t.Fatalf("dry run: %+v %+v %v", run, got, err)
	}
	run, got, err := e.s.AcceptGuard(ctx, act, it)
	if err != nil || run.ID != 0 || got.Status != "accepted" || got.ResolvedBy != "ana@example.com" {
		t.Fatalf("accept: %+v %+v %v", run, got, err)
	}
	if p := heldPriceOf(t, e, "swift-h3"); p.Input != 10 || p.Output != 4 {
		t.Errorf("swift-h3 price %+v, want 10 / 4", p)
	}
	if n := e.count(t, "catalog_runs", ""); n != runs {
		t.Errorf("the accept made %d runs, want none", n-runs)
	}
	hist, err := e.st.History(ctx, core.HistoryQuery{RunID: held.Run.ID})
	if err != nil {
		t.Fatal(err)
	}
	var fields []string
	for _, c := range hist {
		if c.Subject == "offer:demo-a/swift-h3" {
			fields = append(fields, c.Field+" "+string(c.Before)+" "+string(c.After))
		}
	}
	if len(fields) != 1 || fields[0] != "price.input 1 10" {
		t.Errorf("history of swift-h3 under run %d: %v, want price.input 1 10", held.Run.ID, fields)
	}

	// A stored price that moved since the run held it: nothing is written and the item stays open. swift-h3 stays at
	// its accepted 10, so only swift-h4 moves.
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 4: {12, 4}})
	again := heldRun(t, e, "demo", RunOptions{})
	stale := heldItems(t, e, "open")["demo:offer:demo-a/swift-h4 price"]
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 4: {2, 4}})
	heldRun(t, e, "demo", RunOptions{SkipGuards: true}) // writes 2; a run that skips the guards closes nothing
	act.ID = stale.ID
	moved := fmt.Sprintf("the price of offer demo-a/swift-h4 changed since run %d held it; reject this item", again.Run.ID)
	dryStale := act
	dryStale.DryRun = true
	if _, _, err := e.s.AcceptGuard(ctx, dryStale, stale); !errors.Is(err, core.ErrConflict) || err.Error() != moved {
		t.Fatalf("a dry run of a moved price: %v, want the conflict the accept answers", err)
	}
	_, _, err = e.s.AcceptGuard(ctx, act, stale)
	if !errors.Is(err, core.ErrConflict) || err.Error() != moved {
		t.Fatalf("a moved price: %v", err)
	}
	if p := heldPriceOf(t, e, "swift-h4"); p.Input != 2 {
		t.Errorf("swift-h4 price %+v, want 2 kept", p)
	}
	if got, _ := e.s.Item(ctx, "demo", stale.ID); got.Status != "open" {
		t.Errorf("the refused item is %s, want open", got.Status)
	}
}

// Over a tenth of the prices the run writes: the whole run is held, as before, and the notice says why.
func TestHeldPriceShareHoldsTheRun(t *testing.T) {
	e := heldDemo(t)
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{1: {10, 4}, 2: {10, 4}, 3: {10, 4}})
	rr := heldRun(t, e, "demo", RunOptions{})
	if rr.Run.Status != "guarded" || rr.Run.Counts["prices_held"] != 0 || heldPriceOf(t, e, "swift-h1").Input != 1 {
		t.Fatalf("3 of 20: run %+v, want guarded and nothing written", rr.Run)
	}
	items := heldItems(t, e, "open")
	for _, i := range []int{1, 2, 3} {
		it, ok := items[fmt.Sprintf("demo:offer:demo-a/swift-h%d price.input", i)]
		if !ok || !strings.Contains(string(it.Details), `"scope":"run"`) && !strings.Contains(string(it.Details), `"scope": "run"`) {
			t.Errorf("swift-h%d: item %+v, want a run item per price class", i, it)
		}
	}
	if len(items) != 3 {
		t.Errorf("open guard items %v, want 3", items)
	}
	if got := heldNotices(rr); len(got) != 1 || !strings.Contains(got[0], "wrote nothing") ||
		!strings.Contains(got[0], "\nThe price guards refused 3 of the 20 offer prices this run writes, more than a tenth, so they hold the whole run.\n") {
		t.Errorf("notice %q", got)
	}
}

// A price out of range is held as a move of more than 3x is.
func TestHeldPriceOutOfRange(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {900, 900}})
	heldRun(t, e, "demo", RunOptions{})
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {1200, 900}})
	rr := heldRun(t, e, "demo", RunOptions{})
	it := heldItems(t, e, "open")["demo:offer:demo-a/swift-h3 price"]
	if rr.Run.Status != "ok" || rr.Run.Counts["prices_held"] != 1 || heldPriceOf(t, e, "swift-h3").Input != 900 ||
		!strings.Contains(string(it.Details), "offer demo-a/swift-h3 price.input would change from 900 to 1200: outside 0.001 to 1000 USD per million tokens") {
		t.Fatalf("run %+v, item %+v", rr.Run, it)
	}
}

// A shrunk batch and a churning one still hold the whole run, with the refused prices among its problems.
func TestHeldPriceShrinkAndChurnHoldTheRun(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	heldFile(t, e, "", heldURL, 24, nil)
	heldRun(t, e, "demo", RunOptions{})
	heldFile(t, e, "", heldURL, 19, map[int][2]float64{3: {10, 4}})
	rr := heldRun(t, e, "demo", RunOptions{})
	items := heldItems(t, e, "open")
	if _, size := items["demo:size"]; rr.Run.Status != "guarded" || !size || e.count(t, "catalog_offers", "") != 24 {
		t.Fatalf("shrunk: run %+v, items %v", rr.Run, items)
	}
	if _, price := items["demo:offer:demo-a/swift-h3 price.input"]; !price {
		t.Errorf("shrunk: items %v, want the refused price among them", items)
	}

	withSteps(t)
	registerGuard(20, "churn", func(in guardInput) []guardProblem {
		if in.LastOK.ID == 0 {
			return nil
		}
		return []guardProblem{{Subject: "churn changed", Text: "the run would change 2 models and offers, more than 1 in one run of a public source"}}
	})
	registerGuard(30, "price", guardPrice)
	registerGuard(40, "disagree", guardDisagree)
	c := newDBEnv(t, config.Config{})
	heldFile(t, c, "", heldURL, 20, nil)
	heldRun(t, c, "demo", RunOptions{})
	heldFile(t, c, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 5: {1.5, 4}})
	rr = heldRun(t, c, "demo", RunOptions{})
	items = heldItems(t, c, "open")
	if _, churn := items["demo:churn changed"]; rr.Run.Status != "guarded" || !churn || heldPriceOf(t, c, "swift-h5").Input != 1 {
		t.Fatalf("churn: run %+v, items %v", rr.Run, items)
	}
	if _, price := items["demo:offer:demo-a/swift-h3 price.input"]; !price {
		t.Errorf("churn: items %v, want the refused price among them", items)
	}
}

// A price another source disagrees with by more than 25% is held as a refused price is.
func TestHeldPriceDisagreement(t *testing.T) {
	e := heldDemo(t)
	e.put(t, "demo", "mirror", `{"kind":"file","location":"mirror.yaml"}`)
	heldFile(t, e, "mirror.yaml", "https://example.com/acme/mirror", 20, map[int][2]float64{3: {2, 4}})
	rr := heldRun(t, e, "mirror", RunOptions{})
	it := heldItems(t, e, "open")["mirror:offer:demo-a/swift-h3 price"]
	if rr.Run.Status != "ok" || rr.Run.Counts["prices_held"] != 1 || heldPriceOf(t, e, "swift-h3").Input != 1 ||
		!strings.Contains(string(it.Details), `differs from the stored one by more than 25% on input (2 against 1)`) {
		t.Fatalf("run %+v, item %+v", rr.Run, it)
	}
}

func TestHoldPrices(t *testing.T) {
	stored := map[string]core.Offer{
		"demo-a/swift-1": guardOffer("demo-a/swift-1", core.Price{Input: 1, Output: 4, SourceURL: heldURL}),
		"demo-a/swift-2": guardOffer("demo-a/swift-2", core.Price{Input: 2, Output: 8, SourceURL: heldURL}),
		"demo-b/swift-3": guardOffer("demo-b/swift-3", core.Price{Input: 900, SourceURL: heldURL}),
		"demo-b/swift-4": guardOffer("demo-b/swift-4", core.Price{Input: 1, SourceURL: "https://example.com/other"}),
	}
	in := guardInput{Source: "demo", LastOK: lastGood(40, 4, 8), Stored: stored, Batch: core.SourceBatch{Offers: []core.Offer{
		guardOffer("demo-a/swift-1", core.Price{Input: 1, Output: 4, SourceURL: heldURL}),  // no change
		guardOffer("demo-a/swift-2", core.Price{Input: 20, Output: 8, SourceURL: heldURL}), // more than 3x
		guardOffer("demo-b/swift-3", core.Price{Input: 1200, SourceURL: heldURL}),          // out of range
		guardOffer("demo-b/swift-4", core.Price{Input: 1.1, SourceURL: heldURL}),           // within 25% of another source's
		guardOffer("demo-a/swift-9", core.Price{Input: 2000, SourceURL: heldURL}),          // a new offer, out of range
		guardOffer("demo-a/swift-8", core.Price{}),                                         // no token price
	}}}
	held, written := holdPrices(in)
	if written != 5 || len(held) != 3 || held["demo-a/swift-2"] == nil || held["demo-b/swift-3"] == nil || held["demo-a/swift-9"] == nil {
		t.Fatalf("held %v of %d", held, written)
	}
	if h := held["demo-a/swift-2"]; h.Stored.Input != 2 || h.Price.Input != 20 || len(h.Problems) != 1 || h.Problems[0].guard != "price" {
		t.Errorf("swift-2: %+v", h)
	}
	if h := held["demo-a/swift-9"]; !h.Stored.IsZero() || h.Price.Input != 2000 {
		t.Errorf("swift-9: %+v, want no stored price", h)
	}
	kept := keepHeld(in.Batch, held)
	if kept.Offers[1].Price.Input != 2 || !kept.Offers[4].Price.IsZero() || kept.Offers[3].Price.Input != 1.1 || in.Batch.Offers[1].Price.Input != 20 {
		t.Errorf("keepHeld: %+v (the batch read: %+v)", kept.Offers, in.Batch.Offers)
	}

	// The write keeps the first offer of a key: a later one the guards refuse is not held, so the run's guards, which
	// read the whole batch, hold the whole run.
	dup := in
	dup.Batch.Offers = append(slices.Clone(in.Batch.Offers), guardOffer("demo-a/swift-1", core.Price{Input: 100, Output: 4, SourceURL: heldURL}))
	if held, written := holdPrices(dup); written != 5 || len(held) != 3 || held["demo-a/swift-1"] != nil {
		t.Errorf("a refused later offer of a key: held %v of %d, want swift-1 not held", held, written)
	}

	// An attach-only batch writes no price of these: nothing is held, and a disagreement only warns.
	in.Batch.AttachOnly = true
	if held, written := holdPrices(in); len(held) != 0 || written != 0 {
		t.Errorf("attach-only: held %v of %d, want none of 0", held, written)
	}
}

func TestHeldShare(t *testing.T) {
	for _, c := range []struct {
		held, written int
		whole         bool
	}{{0, 0, false}, {1, 10, false}, {1, 9, true}, {2, 20, false}, {3, 20, true}, {1, 1, true}} {
		if got := heldShare(c.held, c.written); got != c.whole {
			t.Errorf("heldShare(%d, %d) = %v, want %v", c.held, c.written, got, c.whole)
		}
	}
}

// The prices a held item holds are the same when only the day they were read (as_of) differs.
func TestSamePrices(t *testing.T) {
	details, _ := json.Marshal(map[string]any{"stored": core.Price{Input: 1, AsOf: "2026-11-01"}, "price": core.Price{Input: 10, AsOf: "2026-11-01"}})
	if !samePrices(details, &heldPrice{Stored: core.Price{Input: 1, AsOf: "2026-11-02"}, Price: core.Price{Input: 10, AsOf: "2026-11-02"}}) {
		t.Error("as_of alone: not the same, want the same")
	}
	if samePrices(details, &heldPrice{Stored: core.Price{Input: 1}, Price: core.Price{Input: 20}}) ||
		samePrices(details, &heldPrice{Stored: core.Price{Input: 2}, Price: core.Price{Input: 10}}) {
		t.Error("another price read or stored: the same, want different")
	}
}

// A held offer whose stored price another writer moves while the run reads its batch: the run fails and writes
// nothing, so it never writes back the price it read before.
func TestHeldPriceStoredMoved(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	heldFile(t, e, "", heldURL, 20, nil)
	heldRun(t, e, "demo", RunOptions{})
	armed := true
	registerGuard(30, "price", func(in guardInput) []guardProblem {
		if armed && in.Diff.Changes == nil { // holdPrices' read, before the write
			armed = false
			was := in.Stored["demo-a/swift-h3"].Price
			moved := was
			moved.Input = 2
			if _, err := e.st.SetOfferPrice(context.Background(), 1, "demo-a", "swift-h3", was, moved); err != nil {
				t.Error(err)
			}
		}
		return guardPrice(in)
	})
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}, 5: {1.5, 4}})
	rr := heldRun(t, e, "demo", RunOptions{})
	if rr.Run.Status != "failed" || rr.Run.Error != "the stored price of offer demo-a/swift-h3 changed while the run read it; the next run reads it again" ||
		heldPriceOf(t, e, "swift-h3").Input != 2 || heldPriceOf(t, e, "swift-h5").Input != 1 || len(heldItems(t, e, "open")) != 0 {
		t.Fatalf("run %+v; swift-h3 %+v, swift-h5 %+v", rr.Run, heldPriceOf(t, e, "swift-h3"), heldPriceOf(t, e, "swift-h5"))
	}
}

// heldGuardItem opens a server guard item with details.
func heldGuardItem(t *testing.T, e *dbEnv, subject, details string) core.ReviewItem {
	t.Helper()
	it, _, err := e.st.AddReview(context.Background(), core.ReviewItem{Kind: "guard", Subject: subject, Details: json.RawMessage(details),
		OpenedAt: e.clock.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// An ok run with its guards on closes every open guard item of its source it no longer finds: an earlier guarded
// run's, and one stored before items had a scope. A run that skips its guards closes none, and another source's
// items stay open.
func TestGuardItemsCloseWhenNoLongerFound(t *testing.T) {
	e := heldDemo(t)
	ctx := context.Background()
	other := heldGuardItem(t, e, "mirror:size",
		`{"run_id":1,"source":"mirror","guard":"shrink","scope":"run","text":"the batch is empty: it has no models and no offers"}`)
	old := heldGuardItem(t, e, "demo:offer:demo-a/swift-h9 price.input",
		`{"run_id":1,"source":"demo","guard":"price","text":"offer demo-a/swift-h9 price.input would change from 1 to 10: more than 3x"}`)
	heldFile(t, e, "", heldURL, 10, nil) // half the offers of the last good run
	if rr := heldRun(t, e, "demo", RunOptions{}); rr.Run.Status != "guarded" {
		t.Fatalf("shrunk run %+v, want guarded", rr.Run)
	}
	size, ok := heldItems(t, e, "open")["demo:size"]
	if !ok {
		t.Fatal("no open demo:size item")
	}
	status := func(id int64) core.ReviewItem {
		t.Helper()
		it, err := e.s.Item(ctx, "", id)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	if rr := heldRun(t, e, "demo", RunOptions{SkipGuards: true}); rr.Run.Status != "ok" {
		t.Fatalf("a run that skips its guards: %+v", rr.Run)
	}
	for _, id := range []int64{size.ID, old.ID, other.ID} {
		if it := status(id); it.Status != "open" {
			t.Errorf("after a run that skips its guards: item %s is %s, want open", it.Subject, it.Status)
		}
	}
	heldFile(t, e, "", heldURL, 10, map[int][2]float64{5: {1.5, 4}}) // another file, so the source reads it
	rr := heldRun(t, e, "demo", RunOptions{})
	if rr.Run.Status != "ok" {
		t.Fatalf("the good run %+v", rr.Run)
	}
	reason := fmt.Sprintf("run %d of source demo no longer finds it", rr.Run.ID)
	for _, id := range []int64{size.ID, old.ID} {
		if it := status(id); it.Status != "closed" || it.ResolvedBy != "catalog" || it.Reason != reason {
			t.Errorf("item %s: %s by %q (%q), want closed by catalog: %s", it.Subject, it.Status, it.ResolvedBy, it.Reason, reason)
		}
	}
	if it := status(other.ID); it.Status != "open" {
		t.Errorf("another source's item is %s, want open", it.Status)
	}
}

// A guard item stored before items had a scope holds a run, not a price: accepting it runs its source again with the
// guards skipped, as before.
func TestGuardItemWithoutScopeRunsItsSource(t *testing.T) {
	e := heldDemo(t)
	it := heldGuardItem(t, e, "demo:offer:demo-a/swift-h3 price.input",
		`{"run_id":1,"source":"demo","guard":"price","text":"offer demo-a/swift-h3 price.input would change from 1 to 10: more than 3x"}`)
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}})
	e.clock.Add(time.Minute)
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: it.ID, Actor: "ana@example.com", ActorKind: "user", Reason: "the new price is right"}
	run, got, err := e.s.AcceptGuard(context.Background(), act, it)
	if err != nil || run.ID == 0 || run.Status != "ok" || got.Status != "accepted" || heldPriceOf(t, e, "swift-h3").Input != 10 {
		t.Fatalf("accept: run %+v, item %+v, %v; swift-h3 %+v", run, got, err, heldPriceOf(t, e, "swift-h3"))
	}
}

// A gateway's list prices its own provider's offers in an attach-only batch: a price the guards refuse there is held
// as any other, the item holds it marked source listing as the write would mark it, and accepting it writes it so.
func TestHeldPriceAttachOnlyPricing(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	run, err := e.st.StartRun(ctx, "modelsdev", "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	var batch core.SourceBatch
	for i := range 12 {
		id := fmt.Sprintf("acme/swift-h%d", i)
		batch.Models = append(batch.Models, core.CatalogModel{ID: id, Lab: "acme", Name: fmt.Sprintf("swift-h%d", i), Status: "ga", Source: "modelsdev"})
		batch.Offers = append(batch.Offers, core.Offer{Provider: "openrouter", ProviderModel: id, ModelID: id, LinkedBy: "modelsdev",
			Price: core.Price{Input: 1, Output: 4, SourceURL: "https://example.com/models.json"}})
	}
	if _, err := e.st.ApplyBatch(ctx, run, batch, nil); err != nil {
		t.Fatal(err)
	}
	var list strings.Builder
	list.WriteString(`{"data": [`)
	for i := range 12 {
		in, out := "0.0000012", "0.0000048" // 20% over models.dev's: within 25%
		if i == 3 {
			in, out = "0.000005", "0.00002" // 5x models.dev's
		}
		if i > 0 {
			list.WriteString(", ")
		}
		fmt.Fprintf(&list, `{"id": "acme/swift-h%d", "pricing": {"prompt": "%s", "completion": "%s"}}`, i, in, out)
	}
	list.WriteString("]}")
	body := list.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	t.Cleanup(srv.Close)
	e.put(t, "demo", "openrouter", `{"kind": "openrouter", "enabled": true, "location": "`+srv.URL+`/models"}`)

	price := func(model string) core.Price {
		t.Helper()
		offers, err := e.st.OffersFor(ctx, "openrouter", model)
		if err != nil || len(offers) != 1 {
			t.Fatalf("openrouter offers of %s: %+v %v", model, offers, err)
		}
		return offers[0].Price
	}
	rr := heldRun(t, e, "openrouter", RunOptions{})
	if rr.Run.Status != "ok" || rr.Run.Counts["prices_held"] != 1 {
		t.Fatalf("run %+v, want ok with 1 price held", rr.Run)
	}
	if p := price("acme/swift-h3"); p.Input != 1 || p.Source != "" {
		t.Errorf("swift-h3 price %+v, want models.dev's 1 kept", p)
	}
	if p := price("acme/swift-h4"); p.Input != 1.2 || p.Source != "listing" {
		t.Errorf("swift-h4 price %+v, want the list's 1.2, source listing", p)
	}
	it, ok := heldItems(t, e, "open")["openrouter:offer:openrouter/acme/swift-h3 price"]
	var d struct {
		Guard  string     `json:"guard"`
		Offer  string     `json:"offer"`
		Stored core.Price `json:"stored"`
		Price  core.Price `json:"price"`
	}
	if !ok || json.Unmarshal(it.Details, &d) != nil || d.Guard != "disagree" || d.Offer != "openrouter/acme/swift-h3" ||
		d.Stored.Input != 1 || d.Price.Input != 5 || d.Price.Output != 20 || d.Price.Source != "listing" {
		t.Fatalf("held item %+v: %+v", it, d)
	}
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: it.ID, Actor: "ana@example.com", ActorKind: "user", Reason: "the list is right"}
	if run, got, err := e.s.AcceptGuard(ctx, act, it); err != nil || run.ID != 0 || got.Status != "accepted" {
		t.Fatalf("accept: %+v %+v %v", run, got, err)
	}
	if p := price("acme/swift-h3"); p.Input != 5 || p.Output != 20 || p.Source != "listing" {
		t.Errorf("swift-h3 price after the accept %+v, want the list's 5 / 20, source listing", p)
	}
}

// Accepting a held price waits for no run: while its source runs, it answers conflict, writes nothing and leaves the
// item open.
func TestHeldPriceAcceptWhileTheSourceRuns(t *testing.T) {
	e := heldDemo(t)
	ctx := context.Background()
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}})
	heldRun(t, e, "demo", RunOptions{})
	it := heldItems(t, e, "open")["demo:offer:demo-a/swift-h3 price"]
	unlock, free, err := e.st.TryLock(ctx, "catalog.source:demo")
	if err != nil || !free {
		t.Fatalf("lock: %v %v", free, err)
	}
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: it.ID, Actor: "ana@example.com", ActorKind: "user", Reason: "the new price is right"}
	_, _, err = e.s.AcceptGuard(ctx, act, it)
	unlock()
	if !errors.Is(err, core.ErrConflict) || err.Error() != "source demo is running; try again when its run ends" {
		t.Fatalf("accept while demo runs: %v, want a conflict", err)
	}
	if p := heldPriceOf(t, e, "swift-h3"); p.Input != 1 {
		t.Errorf("swift-h3 price %+v, want 1 kept", p)
	}
	if got, err := e.s.Item(ctx, "", it.ID); err != nil || got.Status != "open" {
		t.Errorf("the item is %s (%v), want open", got.Status, err)
	}
}

// heldHistory is the history of offer demo-a/<model> under run runID, one "field before after" each.
func heldHistory(t *testing.T, e *dbEnv, runID int64, model string) []string {
	t.Helper()
	hist, err := e.st.History(context.Background(), core.HistoryQuery{RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range hist {
		if c.Subject == "offer:demo-a/"+model {
			out = append(out, c.Field+" "+string(c.Before)+" "+string(c.After))
		}
	}
	return out
}

// heldWhole prices a 20-offer file so that the guards refuse 3 prices, swift-h3's 10 among them: more than a tenth,
// so they hold the whole run.
var heldWhole = map[int][2]float64{1: {10, 4}, 2: {10, 4}, 3: {10, 4}}

// heldRelease runs demo three times: its first good run on 20 offers at input 1, output 4; a run that holds the price
// of swift-h3 (input 1 to 10) and writes the rest; and a run of a file with n offers priced as guard (heldFile) that
// holds the whole run. It answers the run that held the price, the held price's item, and the oldest open item that
// holds the run: the one the inbox's release accepts.
func heldRelease(t *testing.T, n int, guard map[int][2]float64) (*dbEnv, RunResult, core.ReviewItem, core.ReviewItem) {
	t.Helper()
	e := heldDemo(t)
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}})
	held := heldRun(t, e, "demo", RunOptions{})
	heldFile(t, e, "", heldURL, n, guard)
	if rr := heldRun(t, e, "demo", RunOptions{}); rr.Run.Status != "guarded" {
		t.Fatalf("the run that holds demo: %+v, want guarded", rr.Run)
	}
	var price, hold core.ReviewItem
	for _, it := range heldItems(t, e, "open") {
		switch {
		case heldScope(it):
			price = it
		case hold.ID == 0 || it.ID < hold.ID:
			hold = it
		}
	}
	if price.Subject != "demo:offer:demo-a/swift-h3 price" || hold.ID == 0 {
		t.Fatalf("open guard items: held price %+v, hold %+v", price, hold)
	}
	return e, held, price, hold
}

// heldAccept accepts hold as ana a minute later, as the inbox's release does; dry makes it a dry run.
func heldAccept(t *testing.T, e *dbEnv, hold core.ReviewItem, dry bool) core.CatalogRun {
	t.Helper()
	e.clock.Add(time.Minute)
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: hold.ID, Actor: "ana@example.com", ActorKind: "user",
		Reason: "released from the inbox", DryRun: dry}
	run, got, err := e.s.AcceptGuard(context.Background(), act, hold)
	if err != nil || got.Status != "accepted" {
		t.Fatalf("release: run %+v, item %+v, %v", run, got, err)
	}
	return run
}

// A release whose run reads the held price again writes it with the rest of its batch: the held price's item is
// accepted and nothing more is written, so the offer has one history line for it, under the release's run. An item
// that names no held price has nothing to write: it is closed, never accepted.
func TestReleaseAcceptsAHeldPriceItsRunWrote(t *testing.T) {
	e, held, price, hold := heldRelease(t, 20, heldWhole)
	ctx := context.Background()
	odd := heldGuardItem(t, e, "demo:offer:demo-a/swift-h9 price", `{"source":"demo","guard":"price","scope":"price"}`)
	run := heldAccept(t, e, hold, false)
	if run.Status != "ok" {
		t.Fatalf("the release's run %+v, want ok", run)
	}
	if got, err := e.s.Item(ctx, "", price.ID); err != nil || got.Status != "accepted" || got.ResolvedBy != "ana@example.com" {
		t.Fatalf("held price item %+v %v, want accepted by ana@example.com", got, err)
	}
	if p := heldPriceOf(t, e, "swift-h3"); p.Input != 10 || p.Output != 4 {
		t.Errorf("swift-h3 price %+v, want 10 / 4", p)
	}
	if h := heldHistory(t, e, run.ID, "swift-h3"); !slices.Equal(h, []string{"price.input 1 10"}) {
		t.Errorf("history of swift-h3 under the release's run: %v, want price.input 1 10", h)
	}
	if h := heldHistory(t, e, held.Run.ID, "swift-h3"); len(h) != 0 {
		t.Errorf("history of swift-h3 under the run that held it: %v, want none: the price is written once", h)
	}
	if got, err := e.s.Item(ctx, "", odd.ID); err != nil || got.Status != "closed" || got.ResolvedBy != "catalog" ||
		got.Reason != "it names no held price, so nothing was written" {
		t.Errorf("an item that names no held price: %+v %v, want closed by catalog", got, err)
	}
}

// A release whose run ends not_modified read what held the price (the file is again the one that held it): the
// price is written as accepting its item alone writes it, one history line under the run that held it, and the item
// is accepted. A dry run writes nothing and leaves the item open.
func TestReleaseWritesAHeldPriceAsAcceptingItDoes(t *testing.T) {
	e, held, price, hold := heldRelease(t, 20, heldWhole)
	ctx := context.Background()
	heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}}) // the file that held the price, byte for byte

	heldAccept(t, e, hold, true)
	if got, err := e.s.Item(ctx, "", price.ID); err != nil || got.Status != "open" || heldPriceOf(t, e, "swift-h3").Input != 1 {
		t.Fatalf("after a dry run: item %+v %v, swift-h3 %+v; want it open and the price kept", got, err, heldPriceOf(t, e, "swift-h3"))
	}

	run := heldAccept(t, e, hold, false)
	if run.Status != "not_modified" {
		t.Fatalf("the release's run %+v, want not_modified", run)
	}
	got, err := e.s.Item(ctx, "", price.ID)
	if err != nil || got.Status != "accepted" || got.ResolvedBy != "ana@example.com" || got.Reason != "released from the inbox" {
		t.Fatalf("held price item %+v %v, want accepted by ana@example.com", got, err)
	}
	if p := heldPriceOf(t, e, "swift-h3"); p.Input != 10 || p.Output != 4 {
		t.Errorf("swift-h3 price %+v, want 10 / 4", p)
	}
	if p := heldPriceOf(t, e, "swift-h1"); p.Input != 1 {
		t.Errorf("swift-h1 price %+v, want 1: a not_modified run writes nothing", p)
	}
	if h := heldHistory(t, e, held.Run.ID, "swift-h3"); !slices.Equal(h, []string{"price.input 1 10"}) {
		t.Errorf("history of swift-h3 under the run that held it: %v, want price.input 1 10, as an accept writes it", h)
	}
}

// A release never accepts a held price it cannot write: the item is closed by catalog with the reason, and the offer
// keeps what it has. Its run does not read the offer, or reads another price for it; or, when its run ends
// not_modified, the offer's stored price moved since, or the offer is gone.
func TestReleaseClosesAHeldPriceItCannotWrite(t *testing.T) {
	moveH3 := func(t *testing.T, e *dbEnv) {
		was := heldPriceOf(t, e, "swift-h3")
		moved := was
		moved.Input = 2
		if _, err := e.st.SetOfferPrice(context.Background(), 1, "demo-a", "swift-h3", was, moved); err != nil {
			t.Fatal(err)
		}
	}
	dropH3 := func(t *testing.T, e *dbEnv) {
		if _, err := e.st.Pool().Exec(context.Background(),
			`DELETE FROM catalog_offers WHERE provider = 'demo-a' AND provider_model = 'swift-h3'`); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		n      int                // offers in the file that holds the whole run, which the release reads
		guard  map[int][2]float64 // their prices, as heldFile takes them
		again  bool               // the release reads the file that held the price again: its run ends not_modified
		before func(t *testing.T, e *dbEnv)
		reason string  // %[1]d is the release's run, %[2]d the run that held the price
		input  float64 // swift-h3's input price after the release; 0: the offer is gone
	}{
		{name: "its run does not read the offer", n: 3, input: 1,
			reason: "run %[1]d of source demo does not read offer demo-a/swift-h3, so its held price was not written"},
		{name: "its run reads another price", n: 20, guard: map[int][2]float64{1: {10, 4}, 2: {10, 4}, 3: {20, 4}}, input: 20,
			reason: "run %[1]d of source demo read another price for offer demo-a/swift-h3, so its held price was not written"},
		{name: "the stored price moved", n: 20, guard: heldWhole, again: true, before: moveH3, input: 2,
			reason: "the price of offer demo-a/swift-h3 changed since run %[2]d held it, so its held price was not written"},
		{name: "the offer is gone", n: 20, guard: heldWhole, again: true, before: dropH3,
			reason: "offer demo-a/swift-h3 no longer exists, so its held price was not written"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, held, price, hold := heldRelease(t, c.n, c.guard)
			if c.again {
				heldFile(t, e, "", heldURL, 20, map[int][2]float64{3: {10, 4}})
			}
			if c.before != nil {
				c.before(t, e)
			}
			run := heldAccept(t, e, hold, false)
			want := c.reason
			if strings.Contains(want, "%") { // a reason without a run number takes no argument
				want = fmt.Sprintf(c.reason, run.ID, held.Run.ID)
			}
			got, err := e.s.Item(context.Background(), "", price.ID)
			if err != nil || got.Status != "closed" || got.ResolvedBy != "catalog" || got.Reason != want {
				t.Fatalf("held price item %+v %v, want closed by catalog: %s", got, err, want)
			}
			switch n := e.count(t, "catalog_offers", "provider_model = 'swift-h3'"); {
			case c.input == 0 && n != 0:
				t.Errorf("swift-h3 has %d offers, want none", n)
			case c.input != 0 && heldPriceOf(t, e, "swift-h3").Input != c.input:
				t.Errorf("swift-h3 price %+v, want input %v", heldPriceOf(t, e, "swift-h3"), c.input)
			}
		})
	}
}

// A release of an attach-only source compares the price it reads as its write stores it, marked source listing: the
// held price it reads again is the one its write gave the offer, so the item is accepted and nothing more is written.
func TestReleaseOfAnAttachOnlySourceAcceptsTheListingPriceItWrote(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	run, err := e.st.StartRun(ctx, "modelsdev", "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	var batch core.SourceBatch
	for i := range 12 {
		id := fmt.Sprintf("acme/swift-h%d", i)
		batch.Models = append(batch.Models, core.CatalogModel{ID: id, Lab: "acme", Name: fmt.Sprintf("swift-h%d", i), Status: "ga", Source: "modelsdev"})
		batch.Offers = append(batch.Offers, core.Offer{Provider: "openrouter", ProviderModel: id, ModelID: id, LinkedBy: "modelsdev",
			Price: core.Price{Input: 1, Output: 4, SourceURL: "https://example.com/models.json"}})
	}
	if _, err := e.st.ApplyBatch(ctx, run, batch, nil); err != nil {
		t.Fatal(err)
	}
	var list strings.Builder
	list.WriteString(`{"data": [`)
	for i := range 12 {
		in, out := "0.0000012", "0.0000048" // 20% over models.dev's: within 25%
		if i == 3 {
			in, out = "0.000005", "0.00002" // 5x models.dev's
		}
		if i > 0 {
			list.WriteString(", ")
		}
		fmt.Fprintf(&list, `{"id": "acme/swift-h%d", "pricing": {"prompt": "%s", "completion": "%s"}}`, i, in, out)
	}
	list.WriteString("]}")
	body := list.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	t.Cleanup(srv.Close)
	e.put(t, "demo", "openrouter", `{"kind": "openrouter", "enabled": true, "location": "`+srv.URL+`/models"}`)
	held := heldRun(t, e, "openrouter", RunOptions{})
	if held.Run.Status != "ok" || held.Run.Counts["prices_held"] != 1 {
		t.Fatalf("run %+v, want ok with 1 price held", held.Run)
	}
	price, ok := heldItems(t, e, "open")["openrouter:offer:openrouter/acme/swift-h3 price"]
	if !ok {
		t.Fatalf("no held price: %v", heldItems(t, e, "open"))
	}
	hold := heldGuardItem(t, e, "openrouter:size",
		`{"run_id":1,"source":"openrouter","guard":"shrink","scope":"run","text":"the batch is empty: it has no models and no offers"}`)
	release := heldAccept(t, e, hold, false)
	if release.Status != "ok" {
		t.Fatalf("the release's run %+v, want ok", release)
	}
	if got, err := e.s.Item(ctx, "", price.ID); err != nil || got.Status != "accepted" || got.ResolvedBy != "ana@example.com" {
		t.Fatalf("held price item %+v %v, want accepted by ana@example.com", got, err)
	}
	offers, err := e.st.OffersFor(ctx, "openrouter", "acme/swift-h3")
	if err != nil || len(offers) != 1 || offers[0].Price.Input != 5 || offers[0].Price.Output != 20 || offers[0].Price.Source != "listing" {
		t.Fatalf("swift-h3 %+v %v, want the list's 5 / 20, source listing", offers, err)
	}
	// The price is written once, by the release's run: nothing under the run that held it.
	for runID, want := range map[int64]bool{release.ID: true, held.Run.ID: false} {
		hist, err := e.st.History(ctx, core.HistoryQuery{RunID: runID})
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.ContainsFunc(hist, func(c core.CatalogChange) bool {
			return c.Subject == "offer:openrouter/acme/swift-h3" && c.Field == "price.input"
		}); got != want {
			t.Errorf("run %d has swift-h3's price.input change: %v, want %v", runID, got, want)
		}
	}
}

// A release whose run fails settles nothing: the held price's item stays open and the offer keeps its price. A good
// release later writes it, and never touches another source's held price.
func TestReleaseSettlesNothingWhenItsRunFails(t *testing.T) {
	e, _, price, hold := heldRelease(t, 20, heldWhole)
	ctx := context.Background()
	other := heldGuardItem(t, e, "mirror:offer:demo-a/swift-h5 price",
		`{"run_id":1,"source":"mirror","guard":"price","scope":"price","offer":"demo-a/swift-h5","stored":{"input":1,"output":4},"price":{"input":10,"output":4}}`)
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte("models: [not yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(time.Minute)
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: hold.ID, Actor: "ana@example.com", ActorKind: "user", Reason: "released from the inbox"}
	run, _, err := e.s.AcceptGuard(ctx, act, hold)
	if !errors.Is(err, core.ErrConflict) || run.Status != "failed" || !strings.HasSuffix(err.Error(), "; the item stays open") {
		t.Fatalf("a release whose run fails: run %+v, %v; want a conflict", run, err)
	}
	for _, id := range []int64{price.ID, hold.ID, other.ID} {
		if got, err := e.s.Item(ctx, "", id); err != nil || got.Status != "open" {
			t.Errorf("after the failed release item %d is %+v %v, want open", id, got, err)
		}
	}
	if p := heldPriceOf(t, e, "swift-h3"); p.Input != 1 {
		t.Errorf("swift-h3 price %+v after a failed release, want 1 kept", p)
	}

	heldFile(t, e, "", heldURL, 20, heldWhole)
	if run := heldAccept(t, e, hold, false); run.Status != "ok" {
		t.Fatalf("the good release %+v, want ok", run)
	}
	if got, err := e.s.Item(ctx, "", price.ID); err != nil || got.Status != "accepted" || heldPriceOf(t, e, "swift-h3").Input != 10 {
		t.Errorf("after the good release: item %+v %v, swift-h3 %+v; want accepted and 10", got, err, heldPriceOf(t, e, "swift-h3"))
	}
	if got, err := e.s.Item(ctx, "", other.ID); err != nil || got.Status != "open" {
		t.Errorf("another source's held price %+v %v, want open", got, err)
	}
	if p := heldPriceOf(t, e, "swift-h5"); p.Input != 1 {
		t.Errorf("swift-h5 price %+v, want 1: another source's held price is not written", p)
	}
}
