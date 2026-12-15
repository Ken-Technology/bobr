// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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

// writeDemo makes a demo catalog the file the demo source reads.
func (c *catalogServer) writeDemo(t *testing.T, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A file source is a server source: its after-run steps plan every project, so a sync by another project moves
// demo's family. The sync answers only the caller's moves and notices, never demo's.
func TestSyncAnswersOnlyTheCallersProject(t *testing.T) {
	srv := startCatalog(t, config.Config{}, func(p *api.Parts) { p.BootstrapToken = "tok" })
	srv.writeDemo(t, "demo-v2.yaml")
	srv.demoSource(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"catalog": {"provider": "demo-b", "list": "off"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"catalog": {"upstream": {"price_change": "auto"}}}`, "--reason", "prices follow the catalog")
	setList(a, "swift-1", "swift-2", "swift-3")
	srv.syncCLI(t, "vendors")
	// The family comes after the listings, so the next catalog run is the one that moves it.
	srv.MustCLI(t, "set", "model", "swift-2", "--spec", swift2Spec, "--reason", "r")
	srv.MustCLI(t, "set", "family", "swift", "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}`,
		"--reason", "r")

	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherAdmin, _ := decode(t, body)["key"].(string)
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"changer","role":"change"}`, "Authorization", "Bearer "+otherAdmin,
		core.HeaderReason, "r")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("other's change key: %d %s", resp.StatusCode, body)
	}
	otherChange, _ := decode(t, body)["key"].(string)

	srv.writeDemo(t, "demo-v3.yaml")
	srv.clock.Add(time.Minute)
	resp, body = srv.Do(t, "POST", "/admin/v1/catalog/sync?source=demo", "", "Authorization", "Bearer "+otherChange, core.HeaderReason, "r", core.HeaderOnBehalf, "OPS-1")
	var res syncResult
	if err := json.Unmarshal(body, &res); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("other's sync: %d %s", resp.StatusCode, body)
	}
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("other's sync runs %+v, want one ok", res.Runs)
	}
	for _, m := range res.Moves {
		t.Errorf("other's sync answered project %s's move of %s to %s", m.Project, m.Family, m.ToModel)
	}
	for _, n := range res.Notices {
		t.Errorf("other's sync answered project %s's %s notice: %q", n.Project, n.Type, n.Text)
	}
	// That run did move demo's family, with a notice: the answer left them out, they were there.
	moved, err := srv.Store.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: "family.moved"})
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 {
		t.Fatalf("demo's family.moved notices %+v, want the one other's sync made", moved)
	}

	// The caller's own notices still come back: demo-v4 cuts the price of swift-3, which demo's family now uses.
	srv.writeDemo(t, "demo-v4.yaml")
	srv.clock.Add(time.Minute)
	own := srv.syncCLI(t, "demo")
	if !slices.ContainsFunc(own.Notices, func(n core.Notice) bool {
		return n.Project == "demo" && n.Type == "price.changed" && n.Subject == "model:swift-3"
	}) {
		t.Errorf("demo's sync notices %+v, want its price.changed on model:swift-3", own.Notices)
	}
}

// raceStore makes two syncs of the source demo race: once armed, the first two reads of its state (each sync's
// once-a-minute check) wait for each other, so both pass, and the second caller to lock the source waits until
// the first caller has run it and let go.
type raceStore struct {
	core.Store
	mu       sync.Mutex
	armed    bool
	reads    int
	locks    int
	checked  chan struct{} // closed when both checks have read the state
	released chan struct{} // closed when the first run let go of the source
}

func (r *raceStore) arm() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.armed, r.checked, r.released = true, make(chan struct{}), make(chan struct{})
}

func (r *raceStore) GetSourceState(ctx context.Context, name string) (core.SourceState, error) {
	r.mu.Lock()
	n := 0
	if r.armed && name == "demo" {
		r.reads++
		n = r.reads
		if n == 2 {
			close(r.checked)
		}
	}
	r.mu.Unlock()
	if n == 1 || n == 2 {
		<-r.checked
	}
	return r.Store.GetSourceState(ctx, name)
}

func (r *raceStore) TryLock(ctx context.Context, name string) (func(), bool, error) {
	r.mu.Lock()
	n := 0
	if r.armed && name == "catalog.source:demo" {
		r.locks++
		n = r.locks
	}
	r.mu.Unlock()
	if n == 2 {
		<-r.released
	}
	unlock, ok, err := r.Store.TryLock(ctx, name)
	if n == 1 && ok {
		return func() { unlock(); close(r.released) }, ok, err
	}
	return unlock, ok, err
}

// Two syncs that both pass the once-a-minute check before either runs: the first runs the source, and the second,
// which locks it after the first let go, answers limited instead of running it again.
func TestSyncRaceRunsOnce(t *testing.T) {
	race := &raceStore{}
	dir, clock := t.TempDir(), &catalogClock{t: time.Now().UTC()}
	srv := &catalogServer{dir: dir, clock: clock, Server: servertest.Start(t, func(p *api.Parts) {
		race.Store = p.Store
		p.Catalog = modelcat.New(modelcat.Options{Store: race, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Clock: clock, Log: p.Log, Config: config.Config{CatalogDir: dir}})
	})}
	srv.writeDemo(t, "demo-v1.yaml")
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "demo")
	race.arm()

	type answer struct {
		res modelcat.SyncResult
		err error
	}
	answers := make(chan answer, 2)
	for range 2 {
		go func() {
			res, err := srv.Parts.Catalog.Sync(context.Background(), "demo", []string{"demo"}, modelcat.RunOptions{})
			answers <- answer{res, err}
		}()
	}
	var ran, limited int
	for range 2 {
		select {
		case got := <-answers:
			var lim *modelcat.LimitedError
			switch {
			case errors.As(got.err, &lim):
				limited++
			case got.err == nil && len(got.res.Runs) == 1 && got.res.Runs[0].Status == "ok":
				ran++
			default:
				t.Errorf("a sync answered %+v, %v", got.res, got.err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the two syncs did not end")
		}
	}
	if ran != 1 || limited != 1 {
		t.Errorf("%d syncs ran the source and %d answered limited, want one each", ran, limited)
	}
	var page runPage
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/runs?source=demo", "")
	if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("runs: %d %s", resp.StatusCode, body)
	}
	if len(page.Runs) != 1 {
		t.Errorf("runs of demo %+v, want one", page.Runs)
	}
}
