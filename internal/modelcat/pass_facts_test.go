// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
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
// fake-a (bound to demo-a) and vendor fake-m (bound to demo-a, its prices manual).
func factsEnv(t *testing.T) *dbEnv {
	t.Helper()
	onlyGates(t, basicAndBuild)
	onlySteps(t)
	registerPass(10, "facts", factsPass)
	e := newDBEnv(t, config.Config{})
	factsFile(t, e, "demo-v3.yaml")
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off"}}`)
	factsPut(t, e, core.KindVendor, "fake-m",
		`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off","prices":"manual"}}`)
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
		c.Reason != "catalog facts from "+factsSourceURL+": model input $3 -> $2.4" {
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
	if err != nil || len(changes) != 1 || changes[0].Reason != "catalog facts from "+factsSourceURL+": fake-a input $3 -> $2.4" {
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

// A price with no source, source manual or source carried, and a price on a vendor whose catalog prices are
// manual, are never written; nor are the limits of a model with none of the catalog's prices.
func TestFactsLeavePeoplesPrices(t *testing.T) {
	e := factsEnv(t)
	people := map[string]string{
		"plain-3":   factsSwift3(`{"input":3,"output":12}`),
		"manual-3":  factsSwift3(`{"input":3,"output":12,"source":"manual"}`),
		"carried-3": factsSwift3(`{"input":3,"output":12,"source":"carried"}`),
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
