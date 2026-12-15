// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// OpenRouter's own list prices calls sent through a vendor bound to provider openrouter, and no other vendor's: a
// model routed to fake-a and to openrouter takes OpenRouter's new price on its openrouter entry only.
func TestOpenRouterPricesOnlyItsOwnVendor(t *testing.T) {
	onlySteps(t)
	registerPass(10, "facts", factsPass)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()

	// The catalog as models.dev left it: acme/small-1 at 1 / 4 on provider acme and on provider openrouter.
	run, err := e.st.StartRun(ctx, "modelsdev", "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := core.Price{Input: 1, Output: 4, SourceURL: "https://example.com/models.json"}
	if _, err := e.st.ApplyBatch(ctx, run, core.SourceBatch{
		Models: []core.CatalogModel{{ID: "acme/small-1", Lab: "acme", Name: "small-1", Status: "ga", Source: "modelsdev"}},
		Offers: []core.Offer{
			{Provider: "acme", ProviderModel: "small-1", ModelID: "acme/small-1", LinkedBy: "modelsdev", Price: p},
			{Provider: "openrouter", ProviderModel: "acme/small-1", ModelID: "acme/small-1", LinkedBy: "modelsdev", Price: p},
		}}, nil); err != nil {
		t.Fatal(err)
	}
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"https://fake-a.example.com/v1","catalog":{"provider":"acme","list":"off"}}`)
	factsPut(t, e, core.KindVendor, "openrouter",
		`{"adapter":"openai","base_url":"https://openrouter.example.com/v1","catalog":{"provider":"openrouter","list":"off"}}`)
	factsPut(t, e, core.KindModel, "small-1", `{"catalog":"acme/small-1","types":["chat"],"price":{"input":1,"output":4,"source":"catalog"},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"openrouter","vendor_model":"acme/small-1"}]}]}`)

	// OpenRouter now asks 1.2 / 4.8 (invented numbers, USD per token in its list).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data": [{"id": "acme/small-1", "pricing": {"prompt": "0.0000012", "completion": "0.0000048"}}]}`))
	}))
	t.Cleanup(srv.Close)
	e.put(t, "demo", "openrouter", `{"kind": "openrouter", "enabled": true, "location": "`+srv.URL+`/models"}`)
	rr, err := e.s.Run(ctx, "openrouter", "", RunOptions{})
	if err != nil || rr.Run.Status != "ok" {
		t.Fatalf("openrouter run: %+v %v", rr.Run, err)
	}

	m, _ := factsModel(t, e, "small-1")
	if m.Price.Input != 1 || m.Price.Output != 4 {
		t.Errorf("model price %+v, want 1 / 4 kept", m.Price)
	}
	if rv := m.Route[0].Vendors[0]; rv.Price != nil {
		t.Errorf("fake-a entry price %+v, want none: it bills at the model's price", rv.Price)
	}
	if rv := m.Route[1].Vendors[0]; rv.Price == nil || rv.Price.Input != 1.2 || rv.Price.Output != 4.8 || rv.Price.Source != "catalog" {
		t.Errorf("openrouter entry price %+v, want OpenRouter's 1.2 / 4.8, following the catalog", rv.Price)
	}
}
