// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// pricerClock is a clock a test moves, so a second sync of a source is not refused for running within a minute.
type pricerClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *pricerClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *pricerClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// pricerDemoFile makes a demo catalog of testdata/catalog the file dir/demo.yaml.
func pricerDemoFile(t *testing.T, dir, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// pricerModelVersion is a model's version in project demo.
func pricerModelVersion(t *testing.T, srv *servertest.Server, name string) int64 {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindModel, name)
	if err != nil {
		t.Fatalf("model %s: %v", name, err)
	}
	return obj.Version
}

// The workstream's acceptance step 11: the catalog file lowers demo-a's input price for swift-3 from 3 to 2.4 and
// the demo source syncs. swift-3, with its prices from the catalog as a move builds it, gets a new version at input
// 2.4, source catalog, with the file's source URL; bobr price history shows it; one price.changed notice says so;
// fake-b, billed at the model's price before, keeps demo-b's 3; small-1, whose price has no source, is unchanged.
func TestCatalogPricesStep(t *testing.T) {
	dir := t.TempDir()
	pricerDemoFile(t, dir, "demo-v3.yaml")
	clock := &pricerClock{t: time.Now().UTC()}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box,
			Client: outbound.NewClient(false), Clock: clock, Log: p.Log, Config: config.Config{CatalogDir: dir}})
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind":"file","location":"demo.yaml"}`, "--reason", "the demo catalog")
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog":{"provider":"demo-a","list":"off"}}`, "--reason", "fake-a serves demo-a")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"catalog":{"provider":"demo-b","list":"off"}}`, "--reason", "fake-b serves demo-b")
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"catalog": {"upstream": {"price_change": "auto"}}}`, "--reason", "prices follow the catalog")
	srv.MustCLI(t, "catalog", "sync", "--source", "demo")
	asOf := clock.Now().Format(time.DateOnly)
	// swift-3 as a move builds it from demo-v3: fake-a then fake-b at swift-3, the price demo-a's offer, source catalog,
	// and no price on fake-b, whose offer is the same.
	srv.MustCLI(t, "set", "model", "swift-3", "--reason", "swift-3 as a move builds it", "--spec",
		`{"catalog":"acme/swift-3","types":["chat"],"capabilities":{"context_window":128000,"max_output_tokens":8192},`+
			`"price":{"input":3,"output":12,"source":"catalog","source_url":"https://example.com/acme/catalog","as_of":"`+asOf+`"},`+
			`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"swift-3"}]}]}`)
	smallV, swiftV := pricerModelVersion(t, srv, "small-1"), pricerModelVersion(t, srv, "swift-3")

	pricerDemoFile(t, dir, "demo-v4.yaml")
	clock.add(2 * time.Minute)
	srv.MustCLI(t, "catalog", "sync", "--source", "demo")

	if v := pricerModelVersion(t, srv, "swift-3"); v != swiftV+1 {
		t.Fatalf("swift-3 is version %d after demo-v4, want %d", v, swiftV+1)
	}
	if v := pricerModelVersion(t, srv, "small-1"); v != smallV {
		t.Errorf("small-1 is version %d after demo-v4, want %d: it has no price source", v, smallV)
	}

	var history struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "price", "history", "swift-3", "--json")), &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Changes) == 0 {
		t.Fatal("bobr price history swift-3 --json lists no change")
	}
	c := history.Changes[0]
	var after core.ModelSpec
	if err := json.Unmarshal(c.After, &after); err != nil {
		t.Fatal(err)
	}
	if c.Version != swiftV+1 || c.Actor != "catalog" || c.ActorKind != "system" || after.Price.Input != 2.4 ||
		after.Price.Source != "catalog" || after.Price.SourceURL != "https://example.com/acme/catalog" ||
		!strings.Contains(c.Reason, "https://example.com/acme/catalog") {
		t.Errorf("the newest price change %+v with price %+v", c, after.Price)
	}
	if len(after.Route) != 2 || after.Route[0].Vendors[0].Price != nil || after.Route[1].Vendors[0].Price == nil ||
		after.Route[1].Vendors[0].Price.Input != 3 || after.Route[1].Vendors[0].Price.Source != "catalog" {
		t.Errorf("swift-3's route after demo-v4 %+v, want fake-a billed at the model's price and fake-b at its own 3", after.Route)
	}
	if out := srv.MustCLI(t, "price", "history", "swift-3"); !strings.Contains(out, "input 2.4, output 12") {
		t.Errorf("bobr price history swift-3:\n%s", out)
	}

	_, body := srv.Do(t, "GET", "/admin/v1/notices?type=price.changed", "")
	var page struct {
		Notices []core.Notice `json:"notices"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("notices %s: %v", body, err)
	}
	if len(page.Notices) != 1 || page.Notices[0].Subject != "model:swift-3" ||
		!strings.Contains(page.Notices[0].Text, "Price per million tokens: input $3 -> $2.4.") ||
		!strings.Contains(page.Notices[0].Text, "Monthly change unknown: no calls in 30 days.") {
		t.Fatalf("price.changed notices %+v, want one on model:swift-3", page.Notices)
	}
	type change struct {
		Where, Field  string
		Before, After float64
	}
	var data struct {
		Model     string        `json:"model"`
		Changes   []change      `json:"changes"`
		SourceURL string        `json:"source_url"`
		Predicted core.Estimate `json:"predicted"`
	}
	if err := json.Unmarshal(page.Notices[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.Model != "swift-3" || len(data.Changes) != 1 || data.Changes[0] != (change{"model", "input", 3, 2.4}) ||
		data.SourceURL != "https://example.com/acme/catalog" || data.Predicted.Unknown != "monthly change unknown: no calls in 30 days" {
		t.Errorf("notice data %s", page.Notices[0].Data)
	}
}

// pricerCall sends one chat call on operation op and answers its first attempt's ledger row.
func pricerCall(t *testing.T, srv *servertest.Server, op string) core.CallRow {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"swift-3","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(core.HeaderOperation, op)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: status %d", resp.StatusCode)
	}
	_, body := srv.Do(t, "GET", "/admin/v1/calls/"+resp.Header.Get(core.HeaderCallID), "")
	var detail struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &detail); err != nil || len(detail.Attempts) != 1 {
		t.Fatalf("call detail %s: %v", body, err)
	}
	return detail.Attempts[0]
}

// A carried price is a guess: a call priced from one is an estimate. The same price from the catalog is price_table.
func TestCarriedPriceIsAnEstimate(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeA.SetDefault(fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 12, Completion: 10}})
	srv.MustCLI(t, "set", "model", "swift-3", "--reason", "a model whose fake-a price is carried", "--spec",
		`{"catalog":"acme/swift-3","types":["chat"],"price":{"input":1,"output":2},`+
			`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3","price":{"input":3,"output":12,"source":"carried"}}]}]}`)
	srv.MustCLI(t, "op", "add", "support.carried", "--group", "support", "--model", "swift-3")

	row := pricerCall(t, srv, "support.carried")
	if row.Vendor != "fake-a" || row.CostSource != core.CostEstimate || row.CostUSD < 0.000155 || row.CostUSD > 0.000157 {
		t.Fatalf("a call on a carried price: %s cost %v %s, want fake-a 0.000156 estimate", row.Vendor, row.CostUSD, row.CostSource)
	}

	srv.MustCLI(t, "set", "model", "swift-3", "--reason", "fake-a's price from the catalog", "--patch",
		`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3","price":{"input":3,"output":12,"source":"catalog"}}]}]}`)
	row = pricerCall(t, srv, "support.carried")
	if row.CostSource != core.CostPriceTable || row.CostUSD < 0.000155 || row.CostUSD > 0.000157 {
		t.Fatalf("a call on a catalog price: cost %v %s, want 0.000156 price_table", row.CostUSD, row.CostSource)
	}
}
