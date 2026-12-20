// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// gatewayPricing is the setup of the tests below: acme/small-1 as models.dev left it, at 1 / 4 on provider acme and
// on the gateway's provider; vendor fake-a bound to provider acme and a vendor named for the gateway bound to its
// provider; model small-1 routed to fake-a, then to the gateway's vendor; and the gateway's source on, reading a
// list at where whose one entry, acme/small-1, run prices.
type gatewayPricing struct {
	e     *dbEnv
	kind  string // openrouter or vercel: the source, its offers' provider and its vendor
	where string // the list's location without its query, which may hold a mirror's token
	list  atomic.Pointer[string]
}

func newGatewayPricing(t *testing.T, kind string) *gatewayPricing {
	t.Helper()
	onlySteps(t)
	registerPass(10, "facts", factsPass)
	g := &gatewayPricing{e: newDBEnv(t, config.Config{}), kind: kind}
	e, ctx := g.e, context.Background()

	run, err := e.st.StartRun(ctx, "modelsdev", "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := core.Price{Input: 1, Output: 4, SourceURL: "https://example.com/models.json"}
	if _, err := e.st.ApplyBatch(ctx, run, core.SourceBatch{
		Models: []core.CatalogModel{{ID: "acme/small-1", Lab: "acme", Name: "small-1", Status: "ga", Source: "modelsdev"}},
		Offers: []core.Offer{
			{Provider: "acme", ProviderModel: "small-1", ModelID: "acme/small-1", LinkedBy: "modelsdev", Price: p},
			{Provider: kind, ProviderModel: "acme/small-1", ModelID: "acme/small-1", LinkedBy: "modelsdev", Price: p},
		}}, nil); err != nil {
		t.Fatal(err)
	}
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"https://fake-a.example.com/v1","catalog":{"provider":"acme","list":"off"}}`)
	factsPut(t, e, core.KindVendor, kind,
		`{"adapter":"openai","base_url":"https://`+kind+`.example.com/v1","catalog":{"provider":"`+kind+`","list":"off"}}`)
	factsPut(t, e, core.KindModel, "small-1", `{"catalog":"acme/small-1","types":["chat"],"price":{"input":1,"output":4,"source":"catalog"},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"`+kind+`","vendor_model":"acme/small-1"}]}]}`)
	// Prices follow on their own: the project's price_change rule is auto.
	factsPut(t, e, core.KindSettings, "project", `{"catalog":{"upstream":{"price_change":"auto"}}}`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(*g.list.Load()))
	}))
	t.Cleanup(srv.Close)
	g.where = srv.URL + "/models"
	e.put(t, "demo", kind, `{"kind": "`+kind+`", "enabled": true, "location": "`+g.where+`?key=mirror-token"}`)
	return g
}

// run sets the list's price of acme/small-1, in USD per token as the gateway gives it (invented numbers), runs the
// source a day after the last run and answers the run.
func (g *gatewayPricing) run(t *testing.T, input, output string) core.CatalogRun {
	t.Helper()
	body := `{"data": [{"id": "acme/small-1", "pricing": {"prompt": "` + input + `", "completion": "` + output + `"}}]}`
	if g.kind == "vercel" {
		body = `{"object": "list", "data": [{"id": "acme/small-1", "pricing": {"input": "` + input + `", "output": "` + output + `"}}]}`
	}
	g.list.Store(&body)
	g.e.clock.Add(24 * time.Hour)
	rr, err := g.e.s.Run(context.Background(), g.kind, "", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return rr.Run
}

// entries is model small-1's price and the prices of its fake-a entry and its gateway entry.
func (g *gatewayPricing) entries(t *testing.T) (model core.Price, fakeA, gateway *core.Price) {
	t.Helper()
	m, _ := factsModel(t, g.e, "small-1")
	return m.Price, m.Route[0].Vendors[0].Price, m.Route[1].Vendors[0].Price
}

// offer is the stored offer acme/small-1 of the gateway's provider.
func (g *gatewayPricing) offer(t *testing.T) core.Offer {
	t.Helper()
	offers, err := g.e.st.OffersFor(context.Background(), g.kind, "acme/small-1")
	if err != nil || len(offers) != 1 {
		t.Fatalf("%s offers %+v %v, want one", g.kind, offers, err)
	}
	return offers[0]
}

// OpenRouter's own list prices calls sent through a vendor bound to provider openrouter, and no other vendor's: a
// model routed to fake-a and to openrouter takes OpenRouter's new price on its openrouter entry only.
func TestOpenRouterPricesOnlyItsOwnVendor(t *testing.T) {
	g := newGatewayPricing(t, "openrouter")
	if r := g.run(t, "0.0000012", "0.0000048"); r.Status != "ok" {
		t.Fatalf("openrouter run: %+v", r)
	}
	model, fakeA, or := g.entries(t)
	if model.Input != 1 || model.Output != 4 {
		t.Errorf("model price %+v, want 1 / 4 kept", model)
	}
	if fakeA != nil {
		t.Errorf("fake-a entry price %+v, want none: it bills at the model's price", fakeA)
	}
	if or == nil || or.Input != 1.2 || or.Output != 4.8 || or.Source != "catalog" {
		t.Errorf("openrouter entry price %+v, want OpenRouter's 1.2 / 4.8, following the catalog", or)
	}
}

// A price OpenRouter writes says where it was read, the list's location without its query, and on what day, so
// the model write's reason and the price.changed notice name OpenRouter's list, not models.dev's file.
func TestOpenRouterPriceNamesItsList(t *testing.T) {
	g := newGatewayPricing(t, "openrouter")
	if r := g.run(t, "0.0000012", "0.0000048"); r.Status != "ok" {
		t.Fatalf("openrouter run: %+v", r)
	}
	day := g.e.clock.Now().UTC().Format(time.DateOnly)
	if p := g.offer(t).Price; p.Source != "listing" || p.SourceURL != g.where || p.AsOf != day {
		t.Errorf("openrouter offer price %+v, want source listing, read at %s on %s", p, g.where, day)
	}
	if _, _, or := g.entries(t); or == nil || or.SourceURL != g.where {
		t.Errorf("openrouter entry price %+v, want read at %s", or, g.where)
	}
	if r, want := factsLastReason(t, g.e, "small-1"), "catalog facts from "+g.where+": openrouter input $1.00 -> $1.20, output $4.00 -> $4.80"; r != want {
		t.Errorf("reason %q, want %q", r, want)
	}
	if ns := factsNotices(t, g.e, "price.changed"); len(ns) != 1 || factsData(t, ns[0]).SourceURL != g.where {
		t.Errorf("price.changed notices %+v, want one read at %s", ns, g.where)
	}
}

// The guards on OpenRouter's prices: the first time, a price more than 25% off models.dev's stops the run; once
// OpenRouter has priced its offer, a move of a third goes through and one of more than 3x stops the run, and the
// entry keeps the price it had.
func TestOpenRouterPriceGuards(t *testing.T) {
	g := newGatewayPricing(t, "openrouter")
	if r := g.run(t, "0.0000013", "0.0000052"); r.Status != "guarded" {
		t.Fatalf("a first price 30%% off models.dev's: run %+v, want guarded", r)
	}
	if p := g.offer(t).Price; p.Input != 1 || p.Source != "" {
		t.Errorf("after the guarded run: offer price %+v, want models.dev's 1 kept", p)
	}
	if r := g.run(t, "0.0000012", "0.0000048"); r.Status != "ok" {
		t.Fatalf("a first price 20%% off models.dev's: run %+v, want ok", r)
	}
	if r := g.run(t, "0.0000016", "0.0000064"); r.Status != "ok" {
		t.Fatalf("a move of a third: run %+v, want ok", r)
	}
	if _, _, or := g.entries(t); or == nil || or.Input != 1.6 || or.Output != 6.4 {
		t.Errorf("after a move of a third: openrouter entry price %+v, want 1.6 / 6.4", or)
	}
	if r := g.run(t, "0.000005", "0.00002"); r.Status != "guarded" {
		t.Fatalf("a move of more than 3x: run %+v, want guarded", r)
	}
	if _, _, or := g.entries(t); or == nil || or.Input != 1.6 || or.Output != 6.4 {
		t.Errorf("after the guarded run: openrouter entry price %+v, want 1.6 / 6.4 kept", or)
	}
}

// Vercel stays a cross-check: its run writes no price, so a vendor bound to provider vercel keeps its bill.
func TestVercelWritesNoPrice(t *testing.T) {
	g := newGatewayPricing(t, "vercel")
	if r := g.run(t, "0.0000012", "0.0000048"); r.Status != "ok" {
		t.Fatalf("vercel run: %+v", r)
	}
	if p := g.offer(t).Price; p.Input != 1 || p.Output != 4 || p.Source != "" || p.SourceURL != "https://example.com/models.json" {
		t.Errorf("vercel offer price %+v, want models.dev's 1 / 4 kept", p)
	}
	if _, fakeA, v := g.entries(t); fakeA != nil || v != nil {
		t.Errorf("entry prices fake-a %+v, vercel %+v: want none, both bill at the model's price", fakeA, v)
	}
	if n := len(factsNotices(t, g.e, "price.changed")); n != 0 {
		t.Errorf("%d price.changed notices, want none", n)
	}
}
