// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// The catalog's acceptance steps 5, 7 and 8 through a whole server: the waiting text, the catch-up of a vendor that
// starts serving the new model, and the hold of a release that would break calls.

// waitingClock is the catalog service's clock; a test moves it past the one-sync-a-minute limit.
type waitingClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *waitingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *waitingClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// waitingSwift2 is model swift-2: acme/swift-2 on fake-a, then fake-b.
const waitingSwift2 = `{"catalog": "acme/swift-2", "types": ["chat"], "capabilities": {"thinking_levels": ["low", "medium", "high"]},
	"price": {"input": 2, "output": 8},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "swift-2"}]}, {"vendors": [{"vendor": "fake-b", "vendor_model": "swift-2"}]}]}`

// waitingEnv is the acceptance setup: the demo catalog from a file source, the slice on two fake vendors, fake-a
// bound to demo-a and fake-b to demo-b (listed with the OpenAI-compatible lister, the one a fake vendor answers),
// model swift-2 on fake-a then fake-b, and family swift on swift-2 following latest.
type waitingEnv struct {
	*servertest.Server
	dir   string
	clock *waitingClock
	a, b  *fakevendor.Vendor
}

func waitingStart(t *testing.T) *waitingEnv {
	t.Helper()
	e := &waitingEnv{dir: t.TempDir(), clock: &waitingClock{t: time.Now().UTC()}}
	e.Server = servertest.Start(t, func(p *api.Parts) {
		p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Clock: e.clock, Log: p.Log, Config: config.Config{CatalogDir: e.dir}})
	})
	e.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "test")
	e.catalog(t, "demo-v2.yaml")
	e.a, e.b = fakevendor.Start(t), fakevendor.Start(t)
	e.RegisterSlice(t, e.a, e.b)
	e.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "test")
	e.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"base_url": "`+e.b.URL+`/v1", "catalog": {"provider": "demo-b", "list": "openai"}}`,
		"--reason", "test")
	e.MustCLI(t, "set", "model", "swift-2", "--spec", waitingSwift2, "--reason", "test")
	e.MustCLI(t, "set", "family", "swift", "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}`,
		"--reason", "test")
	return e
}

// catalog writes a demo catalog file as the file source's and runs that source.
func (e *waitingEnv) catalog(t *testing.T, file string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", file))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if rr, err := e.Parts.Catalog.Run(context.Background(), "demo", "", modelcat.RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("%s run: %+v %v", file, rr.Run, err)
	}
}

// list sets what a fake vendor lists.
func waitingList(v *fakevendor.Vendor, ids ...string) {
	models := make([]fakevendor.Model, len(ids))
	for i, id := range ids {
		models[i] = fakevendor.Model{ID: id}
	}
	v.SetModels(models...)
}

// sync runs a vendors sync through the CLI, a minute and more after the last.
func (e *waitingEnv) sync(t *testing.T) {
	t.Helper()
	e.clock.Add(2 * time.Minute)
	e.MustCLI(t, "catalog", "sync", "--source", "vendors")
}

// cliJSON runs a CLI command with --json and decodes its output into out.
func (e *waitingEnv) cliJSON(t *testing.T, out any, args ...string) {
	t.Helper()
	raw := e.MustCLI(t, append(args, "--json")...)
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("%v: %v: %s", args, err, raw)
	}
}

func (e *waitingEnv) notices(t *testing.T, typ string) []core.Notice {
	t.Helper()
	var page struct {
		Notices []core.Notice `json:"notices"`
	}
	e.cliJSON(t, &page, "notice", "list", "--type", typ)
	return page.Notices
}

func (e *waitingEnv) moves(t *testing.T) []core.Move {
	t.Helper()
	var out struct {
		Moves []core.Move `json:"moves"`
	}
	e.cliJSON(t, &out, "family", "moves", "swift")
	return out.Moves
}

func (e *waitingEnv) model(t *testing.T, name string) (core.ModelSpec, bool) {
	t.Helper()
	snap, err := e.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := snap.Models[name]
	return spec, ok
}

func (e *waitingEnv) modelChanges(t *testing.T, name string) []core.Change {
	t.Helper()
	cs, err := e.Store.ListChanges(context.Background(), "demo", core.KindModel, name, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// steps5And6 lists swift-1 and swift-2 on both vendors and syncs (step 5: the family waits), then lists swift-3 on
// fake-a and syncs (step 6: the family moves to swift-3, built on fake-a alone).
func (e *waitingEnv) steps5And6(t *testing.T) {
	t.Helper()
	waitingList(e.a, "swift-1", "swift-2")
	waitingList(e.b, "swift-1", "swift-2")
	e.sync(t)
	waitingList(e.a, "swift-1", "swift-2", "swift-3")
	e.sync(t)
	spec, ok := e.model(t, "swift-3")
	want := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}}}
	if !ok || !reflect.DeepEqual(spec.Route, want) || len(e.moves(t)) != 1 {
		t.Fatalf("step 6: model swift-3 %+v (%v), moves %+v", spec, ok, e.moves(t))
	}
}

// Acceptance step 5: no vendor of swift-2's route lists acme/swift-3, so family swift waits and says so in one line.
func TestCatalogWaitingStep(t *testing.T) {
	e := waitingStart(t)
	waitingList(e.a, "swift-1", "swift-2")
	waitingList(e.b, "swift-1", "swift-2")
	e.sync(t)
	ns := e.notices(t, "family.waiting")
	if len(ns) != 1 || ns[0].Subject != "family:swift:acme/swift-3" {
		t.Fatalf("family.waiting notices %+v, want one", ns)
	}
	if want := "swift waits for acme/swift-3: no vendor in swift-2's route serves it."; ns[0].Text != want {
		t.Errorf("text\n got %q\nwant %q", ns[0].Text, want)
	}
}

// Acceptance step 7: after the move to swift-3, fake-b starts listing swift-3 and a vendors sync runs: fake-b is
// back in tier 2, as in swift-2's route, in one model write and no new move.
func TestCatalogCatchUpStep(t *testing.T) {
	e := waitingStart(t)
	e.steps5And6(t)
	before := e.modelChanges(t, "swift-3")

	waitingList(e.b, "swift-1", "swift-2", "swift-3")
	e.sync(t)
	spec, _ := e.model(t, "swift-3")
	want := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3"}}},
	}
	if !reflect.DeepEqual(spec.Route, want) {
		t.Fatalf("route\n got %+v\nwant %+v", spec.Route, want)
	}
	after := e.modelChanges(t, "swift-3")
	if len(after) != len(before)+1 {
		t.Fatalf("model swift-3 changes: %d before, %d after; want one new", len(before), len(after))
	}
	if c := after[0]; c.Actor != "catalog" || c.ActorKind != "system" ||
		c.Reason != "catch up: fake-b serves acme/swift-3 now; back in tier 2 as in swift-2's route" {
		t.Errorf("change %+v", c)
	}
	if moves := e.moves(t); len(moves) != 1 || moves[0].ToModel != "swift-3" {
		t.Errorf("moves %+v, want the one move", moves)
	}

	e.sync(t)
	if got := len(e.modelChanges(t, "swift-3")); got != len(after) {
		t.Errorf("a second sync wrote model swift-3 again: %d changes", got)
	}
}

// Acceptance step 8: acme/swift-4 has no tool calls while swift-3 declares them. fake-a serves it, and family swift
// holds: no move, no model, no probe; it waits with the reason; one hold item and one family.held notice.
func TestCatalogHoldStep(t *testing.T) {
	e := waitingStart(t)
	e.steps5And6(t)
	if spec, _ := e.model(t, "swift-3"); !spec.Capabilities.Tools {
		t.Fatalf("model swift-3 does not declare tools: %+v", spec.Capabilities)
	}
	e.catalog(t, "demo-v3.yaml")
	waitingList(e.a, "swift-1", "swift-2", "swift-3", "swift-4")
	e.sync(t)

	reason := "acme/swift-4 lacks tools, which swift-3 has"
	if moves := e.moves(t); len(moves) != 1 || moves[0].ToModel != "swift-3" {
		t.Errorf("moves %+v, want only the move to swift-3", moves)
	}
	if _, ok := e.model(t, "swift-4"); ok {
		t.Error("model swift-4 was built")
	}
	var probes int
	if err := e.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM calls WHERE project = 'demo' AND operation = 'bobr.probe'
		AND (vendor_model = 'swift-4' OR catalog_model = 'acme/swift-4')`).Scan(&probes); err != nil || probes != 0 {
		t.Errorf("probe rows for swift-4: %d %v", probes, err)
	}
	var st core.FamilyStatus
	e.cliJSON(t, &st, "family", "status", "swift")
	if want := (core.FamilyWait{Model: "acme/swift-4", Reason: reason}); st.Current != "swift-3" || st.Waiting == nil || *st.Waiting != want {
		t.Errorf("status %+v (waiting %+v)", st, st.Waiting)
	}

	check := func(when string) {
		t.Helper()
		var items struct {
			Items []core.ReviewItem `json:"items"`
		}
		e.cliJSON(t, &items, "catalog", "review", "list", "--kind", "hold")
		if len(items.Items) != 1 || items.Items[0].Subject != "family:swift:acme/swift-4" || items.Items[0].Status != "open" {
			t.Fatalf("%s: hold items %+v, want one open", when, items.Items)
		}
		var details map[string]string
		if err := json.Unmarshal(items.Items[0].Details, &details); err != nil || details["reason"] != reason ||
			details["model"] != "acme/swift-4" || details["family"] != "swift" || details["current"] != "swift-3" {
			t.Errorf("%s: details %s", when, items.Items[0].Details)
		}
		held := e.notices(t, "family.held")
		if len(held) != 1 || held[0].Subject != "family:swift:acme/swift-4" {
			t.Fatalf("%s: family.held notices %+v, want one", when, held)
		}
		want := "swift stays on swift-3: acme/swift-4 lacks tools, which swift-3 has.\n" +
			"Calls through swift would fail on acme/swift-4, so bobr holds the move. The hold is open in the review queue: bobr catalog review list --kind hold\n" +
			`To move anyway: bobr family move swift --to acme/swift-4 --reason "<why>"`
		if held[0].Text != want {
			t.Errorf("%s: text\n got %q\nwant %q", when, held[0].Text, want)
		}
	}
	check("first sync")
	e.sync(t)
	check("second sync")
}
