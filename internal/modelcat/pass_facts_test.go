// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// factsSourceURL is the source_url of the demo catalogs, and factsAsOf the date of the test clock: the file source's
// as_of when the file gives none.
const (
	factsSourceURL = "https://example.com/acme/catalog"
	factsAsOf      = "2026-11-20"
)

// factsEnv is a dbEnv whose catalog file is demo-v3, with pass 10 the only pass and the basic gates and the build
// gate the only gates, so a step another file adds does not change what these tests see. Project demo has vendor
// fake-a (bound to demo-a), vendor fake-b (bound to demo-b) and vendor fake-m (bound to demo-a, its prices manual).
// The project's price_change and limits_change rules are auto.
func factsEnv(t *testing.T) *dbEnv {
	t.Helper()
	onlyGates(t, basicAndBuild)
	onlySteps(t)
	registerPass(10, "facts", factsPass)
	e := newDBEnv(t, config.Config{})
	factsFile(t, e, "demo-v3.yaml")
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off"}}`)
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-b","list":"off"}}`)
	factsPut(t, e, core.KindVendor, "fake-m",
		`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off","prices":"manual"}}`)
	// The tests written before upstream rules see prices and limits follow on their own: the project's price_change
	// and limits_change rules are auto. A test of another rule writes its own.
	factsPut(t, e, core.KindSettings, "project", `{"catalog":{"upstream":{"price_change":"auto","limits_change":"auto"}}}`)
	return e
}

// factsFile makes a demo catalog the file the source reads.
func factsFile(t *testing.T, e *dbEnv, name string) {
	t.Helper()
	factsWriteFile(t, e, demoFile(t, name))
}

func factsWriteFile(t *testing.T, e *dbEnv, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// factsPut writes an object of project demo as a person would.
func factsPut(t *testing.T, e *dbEnv, kind core.Kind, name, spec string) {
	t.Helper()
	if _, _, err := e.st.Put(context.Background(), core.PutObject{Project: "demo", Kind: kind, Name: name,
		Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
}

// factsRunOnce runs the file source a minute after the last run, with opts, and answers the run's result.
func factsRunOnce(t *testing.T, e *dbEnv, opts RunOptions) RunResult {
	t.Helper()
	e.clock.Add(time.Minute)
	rr, err := e.s.Run(context.Background(), "demo", "", opts)
	if err != nil {
		t.Fatal(err)
	}
	return rr
}

// factsRunOK is factsRunOnce, and fails the test unless the run ended ok.
func factsRunOK(t *testing.T, e *dbEnv) RunResult {
	t.Helper()
	rr := factsRunOnce(t, e, RunOptions{})
	if rr.Run.Status != "ok" {
		t.Fatalf("run %+v, want ok", rr.Run)
	}
	return rr
}

// factsModel reads a model of project demo: its spec and version.
func factsModel(t *testing.T, e *dbEnv, name string) (core.ModelSpec, int64) {
	t.Helper()
	obj, err := e.st.GetObject(context.Background(), "demo", core.KindModel, name)
	if err != nil {
		t.Fatalf("model %s: %v", name, err)
	}
	var m core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &m); err != nil {
		t.Fatal(err)
	}
	return m, obj.Version
}

// factsNotices is project demo's notices of one type, newest first.
func factsNotices(t *testing.T, e *dbEnv, typ string) []core.Notice {
	t.Helper()
	ns, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

// factsData decodes a price.changed notice's data.
func factsData(t *testing.T, n core.Notice) priceTextData {
	t.Helper()
	var d priceTextData
	if err := json.Unmarshal(n.Data, &d); err != nil {
		t.Fatalf("notice data %s: %v", n.Data, err)
	}
	return d
}

// factsSwift3 is a model of identity acme/swift-3 on fake-a, as a move builds it from demo-v3: the model's price is
// demo-a's offer, source catalog, and the limits are the offer's.
func factsSwift3(price string) string {
	return `{"catalog":"acme/swift-3","types":["chat"],"capabilities":{"context_window":128000,"max_output_tokens":8192},` +
		`"price":` + price + `,"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3"}]}]}`
}

// factsCatalogPrice is demo-a's swift-3 price in demo-v3 as a built model has it.
const factsCatalogPrice = `{"input":3,"output":12,"source":"catalog","source_url":"` + factsSourceURL + `","as_of":"` + factsAsOf + `"}`

// The workstream's step 11 in the package: a model built by a move with its prices from the catalog takes demo-a's
// lower input price for swift-3 in one audited write, and one price.changed notice says so.
func TestFactsFollowCatalogPrice(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	// Family swift on swift-2, which fake-a serves; fake-a lists swift-3 too, so demo-v3 moves the family to it.
	factsPut(t, e, core.KindModel, "swift-2", `{"catalog":"acme/swift-2","types":["chat"],"price":{"input":2,"output":8},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-2"}]}]}`)
	factsPut(t, e, core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-2","follow":"latest"}`)
	if _, err := e.st.PutListings(ctx, "demo", "fake-a", []core.Listing{
		{Project: "demo", Vendor: "fake-a", VendorModel: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer"},
		{Project: "demo", Vendor: "fake-a", VendorModel: "swift-3", ModelID: "acme/swift-3", MatchedBy: "offer"},
	}, now); err != nil {
		t.Fatal(err)
	}

	rr := factsRunOK(t, e)
	if len(rr.Moves) != 1 || rr.Moves[0].ToModel != "swift-3" {
		t.Fatalf("demo-v3 moves %+v, want one to swift-3", rr.Moves)
	}
	built, v1 := factsModel(t, e, "swift-3")
	if built.Price.Input != 3 || built.Price.Source != "catalog" || built.Price.SourceURL != factsSourceURL {
		t.Fatalf("the built swift-3's price %+v, want demo-a's offer, source catalog", built.Price)
	}
	if len(factsNotices(t, e, "price.changed")) != 0 {
		t.Fatal("a price.changed notice after the build")
	}

	factsFile(t, e, "demo-v4.yaml")
	rr = factsRunOK(t, e)
	m, v2 := factsModel(t, e, "swift-3")
	if v2 != v1+1 {
		t.Fatalf("swift-3 is version %d after demo-v4, want %d", v2, v1+1)
	}
	if want := (core.Price{Input: 2.4, Output: 12, Source: "catalog", SourceURL: factsSourceURL, AsOf: factsAsOf}); !reflect.DeepEqual(m.Price, want) {
		t.Errorf("swift-3's price %+v, want %+v", m.Price, want)
	}
	if m.Capabilities.ContextWindow != built.Capabilities.ContextWindow || m.Family != "swift" || m.Catalog != "acme/swift-3" ||
		len(m.Route) != 1 || m.Route[0].Vendors[0].VendorModel != "swift-3" || m.Route[0].Vendors[0].Price != nil {
		t.Errorf("swift-3 after demo-v4 %+v: only its price should change", m)
	}
	changes, err := e.st.ListChanges(ctx, "demo", core.KindModel, "swift-3", 0, 10)
	if err != nil || len(changes) != 2 {
		t.Fatalf("swift-3's changes %+v %v, want the build and the price", changes, err)
	}
	if c := changes[0]; c.Version != v2 || c.Actor != "catalog" || c.ActorKind != "system" ||
		c.Reason != "catalog facts from "+factsSourceURL+": model input $3.00 -> $2.40" {
		t.Errorf("the price change %+v", c)
	}

	notices := factsNotices(t, e, "price.changed")
	if len(notices) != 1 || notices[0].Subject != "model:swift-3" || len(rr.Notices) != 1 {
		t.Fatalf("price.changed notices %+v (run %+v), want one on model:swift-3", notices, rr.Notices)
	}
	d := factsData(t, notices[0])
	if d.Model != "swift-3" || d.Catalog != "acme/swift-3" || d.SourceURL != factsSourceURL || d.AsOf != factsAsOf ||
		!slices.Equal(d.Changes, []priceTextChange{{Where: "model", Field: "input", Before: 3, After: 2.4}}) ||
		d.Predicted.From != "swift-3" || d.Predicted.To != "swift-3" {
		t.Errorf("notice data %+v", d)
	}
	if !strings.HasPrefix(notices[0].Text, "swift-3's catalog prices changed (acme/swift-3).\nPrice per million tokens: input $3 -> $2.4.\n") {
		t.Errorf("notice text %q", notices[0].Text)
	}
}

// A route vendor's own catalog price follows its offer too, and the change names the vendor.
func TestFactsFollowVendorPrice(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", `{"catalog":"acme/swift-3","types":["chat"],`+
		`"capabilities":{"context_window":128000,"max_output_tokens":8192},"price":{"input":3,"output":12},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3","price":`+factsCatalogPrice+`}]}]}`)
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Route[0].Vendors[0].Price == nil || m.Route[0].Vendors[0].Price.Input != 2.4 || m.Price.Input != 3 || m.Price.Source != "" {
		t.Fatalf("swift-3 version %d: %+v, want fake-a's own price at input 2.4 and the model's price kept", v, m)
	}
	changes, err := e.st.ListChanges(ctx, "demo", core.KindModel, "swift-3", 0, 1)
	if err != nil || len(changes) != 1 || changes[0].Reason != "catalog facts from "+factsSourceURL+": fake-a input $3.00 -> $2.40" {
		t.Errorf("the change %+v %v", changes, err)
	}
	notices := factsNotices(t, e, "price.changed")
	if len(notices) != 1 || !slices.Equal(factsData(t, notices[0]).Changes, []priceTextChange{{Where: "fake-a", Field: "input", Before: 3, After: 2.4}}) {
		t.Fatalf("notices %+v", notices)
	}
	if !strings.Contains(notices[0].Text, "\nPrice per million tokens on fake-a: input $3 -> $2.4.\n") {
		t.Errorf("notice text %q", notices[0].Text)
	}
}

// A price with no source or source manual, and a price on a vendor whose catalog prices are
// manual, are never written; nor are the limits of a model with none of the catalog's prices.
func TestFactsLeavePeoplesPrices(t *testing.T) {
	e := factsEnv(t)
	people := map[string]string{
		"plain-3":  factsSwift3(`{"input":3,"output":12}`),
		"manual-3": factsSwift3(`{"input":3,"output":12,"source":"manual"}`),
		"bound-3": `{"catalog":"acme/swift-3","types":["chat"],"capabilities":{"context_window":128000,"max_output_tokens":8192},` +
			`"price":` + factsCatalogPrice + `,"route":[{"vendors":[{"vendor":"fake-m","vendor_model":"swift-3"}]}]}`,
		"small-3": `{"catalog":"acme/swift-3","types":["chat"],"capabilities":{"context_window":32000,"max_output_tokens":2048},` +
			`"price":{"input":3,"output":12,"source":"manual"},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3"}]}]}`,
	}
	for name, spec := range people {
		factsPut(t, e, core.KindModel, name, spec)
	}
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	for name := range people {
		if m, v := factsModel(t, e, name); v != 1 || m.Price.Input != 3 {
			t.Errorf("%s is version %d at input %v after demo-v4, want version 1 at 3", name, v, m.Price.Input)
		}
	}
	if m, _ := factsModel(t, e, "small-3"); m.Capabilities.ContextWindow != 32000 || m.Capabilities.MaxOutputTokens != 2048 {
		t.Errorf("small-3's limits %+v, want a person's kept", m.Capabilities)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 0 {
		t.Errorf("notices %+v, want none", n)
	}
}

// A run that changes no price writes nothing: the same file again, and a new fetch of the same prices on a later
// day (a new fetched_at and as_of alone).
func TestFactsQuietRun(t *testing.T) {
	e := factsEnv(t)
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsRunOK(t, e) // demo-v3: swift-3's price is the catalog's already
	if _, v := factsModel(t, e, "swift-3"); v != 1 {
		t.Fatalf("swift-3 is version %d after demo-v3, want 1", v)
	}
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	if rr := factsRunOnce(t, e, RunOptions{}); rr.Run.Status != "not_modified" {
		t.Fatalf("demo-v4 again: %+v, want not_modified", rr.Run)
	}
	e.clock.Add(24 * time.Hour)
	factsWriteFile(t, e, append(demoFile(t, "demo-v4.yaml"), []byte("# the same prices, fetched a day later\n")...))
	factsRunOK(t, e)
	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 2.4 || m.Price.AsOf != factsAsOf {
		t.Errorf("swift-3 is version %d with price %+v, want version 2 from the first demo-v4 run", v, m.Price)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 1 {
		t.Errorf("%d price.changed notices, want 1", len(n))
	}
}

// A dry run and a guarded run change no model; the pass itself does nothing for a run that did not end ok.
func TestFactsOnlyAfterOK(t *testing.T) {
	e := factsEnv(t)
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsRunOK(t, e)
	factsFile(t, e, "demo-v4.yaml")
	if rr := factsRunOnce(t, e, RunOptions{DryRun: true}); rr.Run.Status != "dry_run" {
		t.Fatalf("dry run %+v", rr.Run)
	}
	saved := guards
	t.Cleanup(func() { guards = saved })
	guards = slices.Clone(guards)
	registerGuard(10, "facts-test", func(guardInput) []guardProblem {
		return []guardProblem{{Subject: "source:demo", Text: "the test guard trips on every batch."}}
	})
	if rr := factsRunOnce(t, e, RunOptions{}); rr.Run.Status != "guarded" {
		t.Fatalf("guarded run %+v", rr.Run)
	}
	if _, v := factsModel(t, e, "swift-3"); v != 1 {
		t.Fatalf("swift-3 is version %d after a dry run and a guarded run, want 1", v)
	}

	// Without the guard the run is ok and the offers say 2.4 now.
	guards = saved
	factsRunOK(t, e)
	if m, v := factsModel(t, e, "swift-3"); v != 2 || m.Price.Input != 2.4 {
		t.Fatalf("after an ok run swift-3 is version %d at %v, want 2 at 2.4", v, m.Price.Input)
	}

	// The pass itself writes nothing for a run that did not end ok, or a dry run, and writes for an ok one.
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice)) // a person sets 3 again: version 3
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"guarded", "failed", "dry_run", "not_modified", "running"} {
		if err := factsPass(ctx, e.s, "demo", &RunResult{Run: core.CatalogRun{Status: status}}, RunOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := factsPass(ctx, e.s, "demo", &RunResult{Run: core.CatalogRun{Status: "ok"}}, RunOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, v := factsModel(t, e, "swift-3"); v != 3 {
		t.Fatalf("swift-3 is version %d after passes of runs that were not ok, want 3", v)
	}
	// A price applied once is stored and never applied again; forget it, so the pass of an ok run writes again.
	stored, err := e.st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Kinds: []string{core.InboxPriceChange}})
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored price items %+v %v, want the one the ok run applied", stored, err)
	}
	if err := e.st.DeleteInboxItems(ctx, "demo", []string{stored[0].ID}); err != nil {
		t.Fatal(err)
	}
	if err := factsPass(ctx, e.s, "demo", &RunResult{Run: core.CatalogRun{Status: "ok"}}, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if m, v := factsModel(t, e, "swift-3"); v != 4 || m.Price.Input != 2.4 {
		t.Errorf("swift-3 is version %d at %v after the pass of an ok run, want 4 at 2.4", v, m.Price.Input)
	}
}

// A change of the catalog's context window moves the limit of a model with a catalog price, with no notice; a
// model with only manual prices keeps its limits.
func TestFactsLimits(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsPut(t, e, core.KindModel, "manual-3", factsSwift3(`{"input":3,"output":12,"source":"manual"}`))
	factsRunOK(t, e)
	factsWriteFile(t, e, []byte(strings.ReplaceAll(string(demoFile(t, "demo-v3.yaml")), "context_window: 128000", "context_window: 200000")))
	factsRunOK(t, e)
	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Capabilities.ContextWindow != 200000 || m.Capabilities.MaxOutputTokens != 8192 || m.Price.Input != 3 {
		t.Fatalf("swift-3 version %d: %+v, want the context window at 200000 and nothing else changed", v, m)
	}
	changes, err := e.st.ListChanges(ctx, "demo", core.KindModel, "swift-3", 0, 1)
	if err != nil || len(changes) != 1 || changes[0].Actor != "catalog" || changes[0].ActorKind != "system" ||
		changes[0].Reason != "catalog facts from "+factsSourceURL+": context window 128000 -> 200000" {
		t.Errorf("the change %+v %v", changes, err)
	}
	if m, v := factsModel(t, e, "manual-3"); v != 1 || m.Capabilities.ContextWindow != 128000 {
		t.Errorf("manual-3 version %d with limits %+v, want version 1 at 128000", v, m.Capabilities)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 0 {
		t.Errorf("a limits change sent %+v", n)
	}
}

// factsRow is one production row of swift-3 on fake-a: 12 input and 10 output tokens.
func factsRow(at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply",
		Group: "support", Variant: "default", Type: core.TypeChat, Model: "swift-3", ModelVersion: 1, Vendor: "fake-a",
		VendorModel: "swift-3", Status: "ok", Usage: core.Usage{InputTokens: 12, OutputTokens: 10}, CostUSD: 0.000156,
		CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway, Payer: core.PayerOperator}
}

// The notice's expected monthly change prices the model's production rows of the last 30 days at the old and the
// new price, scaled to 30 days: 20 calls over 1 day of 12 input tokens each, 0.6 cheaper per million, is -$0.00432
// a month. Rows of a run, failed rows and rows on a tenant's key are left out. With no rows the change is unknown.
func TestFactsEstimate(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsPut(t, e, core.KindModel, "quiet-3", factsSwift3(factsCatalogPrice))
	start := e.clock.Now().Add(-12 * time.Hour)
	var rows []core.CallRow
	for i := range 20 {
		rows = append(rows, factsRow(start.Add(time.Duration(i)*time.Minute)))
	}
	tagged, failed, tenant := factsRow(start), factsRow(start), factsRow(start)
	tagged.Run = "eval-1"
	failed.Status, failed.ErrorKind = "error", core.ErrTimeout
	tenant.Payer = core.PayerTenant
	rows = append(rows, tagged, failed, tenant)
	if _, err := e.st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)

	by := map[string]priceTextData{}
	for _, n := range factsNotices(t, e, "price.changed") {
		by[n.Subject] = factsData(t, n)
	}
	p := by["model:swift-3"].Predicted
	if p.DeltaMonthlyUSD == nil || math.Abs(*p.DeltaMonthlyUSD-(-0.00432)) > 1e-9 || p.DeltaPercent == nil ||
		math.Abs(*p.DeltaPercent-(-4.615384615)) > 1e-6 || p.Calls != 20 || p.Days != 1 || p.TenantCalls != 1 ||
		p.Basis != "20 calls over 1 day on 1 operation; 1 tenant-paid call left out" {
		t.Errorf("swift-3's estimate %+v", p)
	}
	q := by["model:quiet-3"].Predicted
	if q.Unknown != "monthly change unknown: no calls in 30 days" || q.DeltaMonthlyUSD != nil || q.DeltaPercent != nil {
		t.Errorf("quiet-3's estimate %+v, want unknown with no calls", q)
	}
	var raw struct {
		Predicted map[string]any `json:"predicted"`
	}
	for _, n := range factsNotices(t, e, "price.changed") {
		if n.Subject == "model:quiet-3" {
			if err := json.Unmarshal(n.Data, &raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	if v, ok := raw.Predicted["delta_monthly_usd"]; !ok || v != nil {
		t.Errorf("quiet-3's delta_monthly_usd is %v, want null", v)
	}
}

// factsRoute is a route of one vendor per tier, each serving swift-3 with no price of its own.
func factsRoute(vendors ...string) string {
	tiers := make([]string, len(vendors))
	for i, v := range vendors {
		tiers[i] = `{"vendors":[{"vendor":"` + v + `","vendor_model":"swift-3"}]}`
	}
	return `[` + strings.Join(tiers, ",") + `]`
}

// factsLastReason is the reason of a model's newest change.
func factsLastReason(t *testing.T, e *dbEnv, name string) string {
	t.Helper()
	changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, name, 0, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("%s's changes %+v %v", name, changes, err)
	}
	return changes[0].Reason
}

// A move builds swift-3 on fake-a and fake-b with the model's price demo-a's and no price on fake-b, whose offer is
// the same. demo-v4 lowers demo-a's input only: the model's price follows demo-a, and fake-b, which was billed at the
// model's price, keeps demo-b's 3 as its own; the notice gives the one change.
func TestFactsSharedModelPrice(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-2", `{"catalog":"acme/swift-2","types":["chat"],"price":{"input":2,"output":8},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-2"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"swift-2"}]}]}`)
	factsPut(t, e, core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-2","follow":"latest"}`)
	for _, vendor := range []string{"fake-a", "fake-b"} {
		if _, err := e.st.PutListings(ctx, "demo", vendor, []core.Listing{
			{Project: "demo", Vendor: vendor, VendorModel: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer"},
			{Project: "demo", Vendor: vendor, VendorModel: "swift-3", ModelID: "acme/swift-3", MatchedBy: "offer"},
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	if rr := factsRunOK(t, e); len(rr.Moves) != 1 || rr.Moves[0].ToModel != "swift-3" {
		t.Fatalf("demo-v3 moves %+v, want one to swift-3", rr.Moves)
	}
	built, v1 := factsModel(t, e, "swift-3")
	if built.Price.Input != 3 || built.Price.Source != "catalog" || len(built.Route) != 2 ||
		built.Route[0].Vendors[0].Price != nil || built.Route[1].Vendors[0].Vendor != "fake-b" || built.Route[1].Vendors[0].Price != nil {
		t.Fatalf("the built swift-3 %+v, want the model's price demo-a's and no price on fake-a or fake-b", built)
	}

	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	m, v2 := factsModel(t, e, "swift-3")
	if v2 != v1+1 || m.Price.Input != 2.4 || m.Price.Source != "catalog" || m.Route[0].Vendors[0].Price != nil {
		t.Fatalf("swift-3 version %d: %+v, want the model's price at input 2.4 and fake-a billed at it", v2, m)
	}
	if p := m.Route[1].Vendors[0].Price; p == nil || p.Input != 3 || p.Output != 12 || p.Source != "catalog" || p.SourceURL != factsSourceURL {
		t.Fatalf("fake-b's price %+v, want demo-b's input 3 as its own", p)
	}
	if r := factsLastReason(t, e, "swift-3"); r != "catalog facts from "+factsSourceURL+": model input $3.00 -> $2.40; fake-b keeps its price" {
		t.Errorf("the reason %q", r)
	}
	notices := factsNotices(t, e, "price.changed")
	if len(notices) != 1 || !slices.Equal(factsData(t, notices[0]).Changes, []priceTextChange{{Where: "model", Field: "input", Before: 3, After: 2.4}}) {
		t.Fatalf("notices %+v, want one with the model's input", notices)
	}
}

// A catalog that changes only demo-b's price changes fake-b's bill, though fake-b had no price of its own, and the
// notice names fake-b.
func TestFactsOtherVendorPrice(t *testing.T) {
	e := factsEnv(t)
	factsPut(t, e, core.KindModel, "swift-3", `{"catalog":"acme/swift-3","types":["chat"],`+
		`"capabilities":{"context_window":128000,"max_output_tokens":8192},"price":`+factsCatalogPrice+`,"route":`+factsRoute("fake-a", "fake-b")+`}`)
	// demo-v3 with demo-b's swift-3 input at 3.3: the last swift-3 price before swift-4 is demo-b's.
	v3 := string(demoFile(t, "demo-v3.yaml"))
	cut := strings.Index(v3, "- id: acme/swift-4")
	at := strings.LastIndex(v3[:cut], "price: {input: 3, output: 12}")
	factsWriteFile(t, e, []byte(v3[:at]+"price: {input: 3.3, output: 12}"+v3[at+len("price: {input: 3, output: 12}"):]))
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 3 || m.Route[0].Vendors[0].Price != nil {
		t.Fatalf("swift-3 version %d: %+v, want the model's price kept and fake-a billed at it", v, m)
	}
	if p := m.Route[1].Vendors[0].Price; p == nil || p.Input != 3.3 || p.Source != "catalog" {
		t.Fatalf("fake-b's price %+v, want demo-b's input 3.3", p)
	}
	if r := factsLastReason(t, e, "swift-3"); r != "catalog facts from "+factsSourceURL+": fake-b input $3.00 -> $3.30" {
		t.Errorf("the reason %q", r)
	}
	notices := factsNotices(t, e, "price.changed")
	if len(notices) != 1 || !slices.Equal(factsData(t, notices[0]).Changes, []priceTextChange{{Where: "fake-b", Field: "input", Before: 3, After: 3.3}}) {
		t.Fatalf("notices %+v, want one naming fake-b", notices)
	}
	if !strings.Contains(notices[0].Text, "\nPrice per million tokens on fake-b: input $3 -> $3.3.\n") {
		t.Errorf("notice text %q", notices[0].Text)
	}
}

// A vendor the catalog never writes (its prices manual, or not bound) that was billed at the model's catalog price
// keeps that bill when the model's price follows another vendor's offer.
func TestFactsUnwrittenVendorsKeepTheirBill(t *testing.T) {
	e := factsEnv(t)
	factsPut(t, e, core.KindVendor, "fake-u", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	factsPut(t, e, core.KindModel, "swift-3", `{"catalog":"acme/swift-3","types":["chat"],`+
		`"capabilities":{"context_window":128000,"max_output_tokens":8192},"price":`+factsCatalogPrice+`,"route":`+factsRoute("fake-a", "fake-m", "fake-u")+`}`)
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 2.4 || m.Route[0].Vendors[0].Price != nil {
		t.Fatalf("swift-3 version %d: %+v, want the model's price at 2.4", v, m)
	}
	want := core.Price{Input: 3, Output: 12, Source: "catalog", SourceURL: factsSourceURL, AsOf: factsAsOf}
	for _, tier := range m.Route[1:] {
		if rv := tier.Vendors[0]; rv.Price == nil || !reflect.DeepEqual(*rv.Price, want) {
			t.Errorf("%s's price %+v, want the model's old price %+v", rv.Vendor, rv.Price, want)
		}
	}
	if r := factsLastReason(t, e, "swift-3"); r != "catalog facts from "+factsSourceURL+": model input $3.00 -> $2.40; fake-m keeps its price; fake-u keeps its price" {
		t.Errorf("the reason %q", r)
	}
	notices := factsNotices(t, e, "price.changed")
	if len(notices) != 1 || !slices.Equal(factsData(t, notices[0]).Changes, []priceTextChange{{Where: "model", Field: "input", Before: 3, After: 2.4}}) {
		t.Fatalf("notices %+v, want one with the model's input only", notices)
	}
}

// A price a listing set (source listing) follows the listing, and with no source URL the reason names the vendor's
// base URL, where its list came from.
func TestFactsListingPrice(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsPut(t, e, core.KindVendor, "fake-l", `{"adapter":"openai","base_url":"http://127.0.0.1:9/fake-l/v1","catalog":{"provider":"demo-l","list":"off"}}`)
	if _, err := e.st.PutListings(ctx, "demo", "fake-l", []core.Listing{{Project: "demo", Vendor: "fake-l", VendorModel: "swift-3",
		ModelID: "acme/swift-3", MatchedBy: "person", Facts: json.RawMessage(`{"price":{"input":2,"output":9}}`)}}, now); err != nil {
		t.Fatal(err)
	}
	factsPut(t, e, core.KindModel, "listed-3", `{"catalog":"acme/swift-3","types":["chat"],`+
		`"capabilities":{"context_window":128000,"max_output_tokens":8192},"price":{"input":2.5,"output":9,"source":"listing"},"route":`+factsRoute("fake-l")+`}`)
	factsRunOK(t, e)

	m, v := factsModel(t, e, "listed-3")
	if want := (core.Price{Input: 2, Output: 9, Source: "listing"}); v != 2 || !reflect.DeepEqual(m.Price, want) {
		t.Fatalf("listed-3 version %d at %+v, want %+v", v, m.Price, want)
	}
	if r := factsLastReason(t, e, "listed-3"); r != "catalog facts from http://127.0.0.1:9/fake-l/v1: model input $2.50 -> $2.00" {
		t.Errorf("the reason %q", r)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 1 || n[0].Subject != "model:listed-3" {
		t.Errorf("notices %+v, want one on listed-3", n)
	}
}

// factsHookStore is a store whose GetObject of a model runs after on the model's name once it has read it.
type factsHookStore struct {
	core.Store
	after func(name string) error
}

func (h factsHookStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := h.Store.GetObject(ctx, project, kind, name)
	if err == nil && kind == core.KindModel {
		err = h.after(name)
	}
	return obj, err
}

// factsThree are models a-3, b-3 and c-3 at demo-v3's price, with demo-v4's offers read, the snapshot fresh and the
// pass's store hooked.
func factsThree(t *testing.T, after func(name string) error) *dbEnv {
	t.Helper()
	e := factsEnv(t)
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	for _, name := range []string{"a-3", "b-3", "c-3"} {
		factsPut(t, e, core.KindModel, name, factsSwift3(factsCatalogPrice))
	}
	if err := e.s.registry.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	e.s.store = factsHookStore{Store: e.st, after: after}
	return e
}

// An error on one model does not stop the others, and a model a person wrote while the pass read it is skipped,
// with no notice, until the next run.
func TestFactsErrorAndConflict(t *testing.T) {
	var e *dbEnv
	e = factsThree(t, func(name string) error {
		switch name {
		case "a-3":
			return errors.New("the test's store fails")
		case "b-3":
			factsPut(t, e, core.KindModel, "b-3", factsSwift3(`{"input":5,"output":12,"source":"manual"}`))
		}
		return nil
	})
	rr := &RunResult{Run: core.CatalogRun{Status: "ok"}}
	if err := factsPass(context.Background(), e.s, "demo", rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if m, v := factsModel(t, e, "a-3"); v != 1 || m.Price.Input != 3 {
		t.Errorf("a-3 is version %d at %v, want 1 at 3: its read failed", v, m.Price.Input)
	}
	if m, v := factsModel(t, e, "b-3"); v != 2 || m.Price.Input != 5 || m.Price.Source != "manual" {
		t.Errorf("b-3 is version %d at %+v, want the person's version 2", v, m.Price)
	}
	if m, v := factsModel(t, e, "c-3"); v != 2 || m.Price.Input != 2.4 {
		t.Errorf("c-3 is version %d at %v, want 2 at 2.4", v, m.Price.Input)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 1 || n[0].Subject != "model:c-3" || len(rr.Notices) != 1 {
		t.Errorf("notices %+v (run %+v), want one on c-3", n, rr.Notices)
	}
}

// A pass whose context ends stops at the next model, with no warning for each model left, and says why.
func TestFactsStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := factsThree(t, func(name string) error {
		if name == "a-3" {
			cancel()
		}
		return nil
	})
	var logs bytes.Buffer
	e.s.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if err := factsPass(ctx, e.s, "demo", &RunResult{Run: core.CatalogRun{Status: "ok"}}, RunOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("the pass answered %v, want context canceled", err)
	}
	if out := logs.String(); strings.Contains(out, "model=b-3") || strings.Contains(out, "model=c-3") {
		t.Errorf("the pass went on after its context ended:\n%s", out)
	}
	for _, name := range []string{"b-3", "c-3"} {
		if _, v := factsModel(t, e, name); v != 1 {
			t.Errorf("%s is version %d, want 1", name, v)
		}
	}
}

// The reason names the first source URL and how many more, and is cut to 500 characters; a unit kind change is a
// change the notice gives.
func TestFactsReason(t *testing.T) {
	var w factsWrite
	w.price("model", "https://example.com/a", core.Price{Input: 3}, core.Price{Input: 2.4})
	w.price("fake-b", "https://example.com/b", core.Price{Output: 12}, core.Price{Output: 10})
	w.price("fake-c", "https://example.com/c", core.Price{Input: 1, Source: "catalog"}, core.Price{Input: 1, Source: "listing"})
	w.price("fake-d", "https://example.com/a", core.Price{CacheRead: 0}, core.Price{CacheRead: 0.3})
	want := "catalog facts from https://example.com/a and 2 more: model input $3.00 -> $2.40; fake-b output $12.00 -> $10.00; " +
		"fake-c source catalog -> listing; fake-d cache read unset -> $0.30"
	if got := w.reason(); got != want {
		t.Errorf("reason %q\nwant %q", got, want)
	}

	var long factsWrite
	for range 40 {
		long.price("fake-é", "https://example.com/a", core.Price{Input: 3}, core.Price{Input: 2.4})
	}
	if got := []rune(long.reason()); len(got) != factsReasonMax || !strings.HasPrefix(string(got), "catalog facts from https://example.com/a: fake-é input") {
		t.Errorf("a long reason has %d characters: %q", len(got), string(got))
	}

	var kind factsWrite
	kind.price("fake-a", "", core.Price{PerUnit: 0.01, UnitKind: "image"}, core.Price{PerUnit: 0.01, UnitKind: "second"})
	if want := []priceTextChange{{Where: "fake-a", Field: "unit_kind", BeforeKind: "image", AfterKind: "second"}}; !slices.Equal(kind.changes, want) {
		t.Errorf("a unit kind change records %+v, want %+v", kind.changes, want)
	}
	if !slices.Equal(kind.parts, []string{"fake-a unit kind image -> second"}) {
		t.Errorf("a unit kind change says %q", kind.parts)
	}
}

// A model stored with a retry_ms past the write bound, as an older bobr let a person set, still follows the catalog's
// price: the facts pass carries the stored value unchanged, which the store takes.
func TestFactsFollowCatalogPriceWithOldRetryMS(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", `{"catalog":"acme/swift-3","types":["chat"],`+
		`"capabilities":{"context_window":128000,"max_output_tokens":8192},"price":`+factsCatalogPrice+`,`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3","on":{"server_error":"retry"},"retry_ms":200000}]}]}`)
	if _, err := e.st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,retry_ms}', '300000')
		WHERE project = 'demo' AND kind = 'model' AND name = 'swift-3'`); err != nil {
		t.Fatal(err)
	}
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 2.4 || m.Route[0].Vendors[0].RetryMS != 300_000 {
		t.Fatalf("swift-3 version %d: input price %v, retry_ms %d; want version 2, the catalog's 2.4, retry_ms 300000 kept",
			v, m.Price.Input, m.Route[0].Vendors[0].RetryMS)
	}
}
