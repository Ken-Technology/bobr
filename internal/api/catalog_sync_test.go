// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

// catalogClock is a clock a test moves, so a source can run again without waiting a minute.
type catalogClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *catalogClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *catalogClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// catalogServer is a server whose catalog service reads catalog files from a temp folder, on the given clock.
type catalogServer struct {
	*servertest.Server
	dir   string
	clock *catalogClock
}

// startCatalog starts a server with the catalog service built on cfg (CatalogDir set to a temp folder) and
// demo-v1 in that folder as demo.yaml. tweaks run after the catalog's.
func startCatalog(t *testing.T, cfg config.Config, tweaks ...func(*api.Parts)) *catalogServer {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.CatalogDir = dir
	clock := &catalogClock{t: time.Now().UTC()}
	tweak := func(p *api.Parts) {
		p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Clock: clock, Log: p.Log, Config: cfg})
	}
	srv := servertest.Start(t, append([]func(*api.Parts){tweak}, tweaks...)...)
	return &catalogServer{Server: srv, dir: dir, clock: clock}
}

// syncResult is the answer of a sync.
type syncResult struct {
	Runs    []core.CatalogRun `json:"runs"`
	Moves   []core.Move       `json:"moves"`
	Notices []core.Notice     `json:"notices"`
	Running []string          `json:"running"`
}

// syncCLI runs bobr catalog sync --source <source> --json and returns its answer.
func (c *catalogServer) syncCLI(t *testing.T, source string) syncResult {
	t.Helper()
	var res syncResult
	if err := json.Unmarshal([]byte(c.MustCLI(t, "catalog", "sync", "--source", source, "--json")), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// demoSource writes the file source demo and syncs it.
func (c *catalogServer) demoSource(t *testing.T) syncResult {
	t.Helper()
	c.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "demo")
	return c.syncCLI(t, "demo")
}

// catalogDetail is the answer of catalog show.
type catalogDetail struct {
	Model          core.CatalogModel   `json:"model"`
	Offers         []core.Offer        `json:"offers"`
	Members        []core.CatalogModel `json:"members"`
	RegistryModels []string            `json:"registry_models"`
}

func (c *catalogServer) show(t *testing.T, identity string) catalogDetail {
	t.Helper()
	var d catalogDetail
	if err := json.Unmarshal([]byte(c.MustCLI(t, "catalog", "show", identity, "--json")), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func (c *catalogServer) listings(t *testing.T, args ...string) []core.Listing {
	t.Helper()
	var out struct {
		Listings []core.Listing `json:"listings"`
	}
	if err := json.Unmarshal([]byte(c.MustCLI(t, append([]string{"catalog", "listings", "--json"}, args...)...)), &out); err != nil {
		t.Fatal(err)
	}
	return out.Listings
}

// Success criterion 1: a person's catalog file goes in through a file source.
func TestCatalogFileSync(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	res := srv.demoSource(t)
	if len(res.Runs) != 1 {
		t.Fatalf("runs %+v, want one", res.Runs)
	}
	if r := res.Runs[0]; r.Status != "ok" || r.Source != "demo" || r.Counts["models_created"] != 2 || r.Counts["offers_created"] != 4 {
		t.Fatalf("run %+v, want ok with 2 models and 4 offers created", r)
	}

	d := srv.show(t, "acme/swift-2")
	if d.Model.Family != "acme/swift" || d.Model.ReleaseDate != "2026-06-01" || len(d.Offers) != 2 {
		t.Fatalf("acme/swift-2: %+v", d)
	}
	for i, want := range []string{"demo-a", "demo-b"} {
		o := d.Offers[i]
		if o.Provider != want || o.ProviderModel != "swift-2" || o.Price.Input != 2 || o.Price.Output != 8 || o.LinkedBy != "file" {
			t.Errorf("offer %d = %+v, want %s/swift-2 at 2 and 8, linked by file", i, o, want)
		}
	}
	if len(d.Members) != 2 || d.RegistryModels == nil || len(d.RegistryModels) != 0 {
		t.Errorf("members %+v, registry models %v", d.Members, d.RegistryModels)
	}

	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "catalog_source", "--name", "demo", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	if len(audit.Changes) != 1 {
		t.Fatalf("audit list: %+v, want one change", audit.Changes)
	}

	// The human forms.
	srv.clock.Add(time.Minute)
	if out := srv.MustCLI(t, "catalog", "sync", "--source", "demo"); !strings.HasPrefix(out, "run 2 demo: not_modified") {
		t.Errorf("catalog sync printed %q", out)
	}
	if out := srv.MustCLI(t, "catalog", "show", "acme/swift-2"); !strings.Contains(out, "demo-a    swift-2  2      8") ||
		!strings.Contains(out, "family members: acme/swift-1, acme/swift-2") {
		t.Errorf("catalog show printed:\n%s", out)
	}
	if out := srv.MustCLI(t, "catalog", "search", "swift", "--limit", "1"); !strings.Contains(out, "acme/swift-1  acme/swift  2026-01-15  ga") ||
		!strings.Contains(out, "next: --cursor acme/swift-1") {
		t.Errorf("catalog search printed:\n%s", out)
	}
	if _, stderr, code := srv.CLI(t, "catalog", "show", "swift-2"); code == 0 || !strings.Contains(stderr, "an identity is <lab>/<model>, such as acme/swift-3") {
		t.Errorf("catalog show swift-2: exit %d, %q", code, stderr)
	}
}

// vendorSlice is a server with demo-v1 synced, the acceptance slice registered on a fake vendor, and fake-a
// bound to the catalog provider demo-a.
func vendorSlice(t *testing.T) (*catalogServer, *fakevendor.Vendor) {
	t.Helper()
	srv := startCatalog(t, config.Config{})
	srv.demoSource(t)
	v := fakevendor.Start(t)
	srv.RegisterSlice(t, v, nil)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "demo")
	return srv, v
}

func setList(v *fakevendor.Vendor, ids ...string) {
	var models []fakevendor.Model
	for _, id := range ids {
		models = append(models, fakevendor.Model{ID: id})
	}
	v.SetModels(models...)
}

// Success criterion 2: the vendor's list matches identities by their offers.
func TestCatalogVendorListings(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "swift-1", "swift-2")
	res := srv.syncCLI(t, "vendors")
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Project != "demo" || res.Runs[0].Counts["matched"] != 2 {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	got := srv.listings(t, "--vendor", "fake-a")
	if len(got) != 2 {
		t.Fatalf("listings %+v, want two", got)
	}
	for i, want := range [][2]string{{"swift-1", "acme/swift-1"}, {"swift-2", "acme/swift-2"}} {
		if l := got[i]; l.Vendor != "fake-a" || l.VendorModel != want[0] || l.ModelID != want[1] || l.MatchedBy != "offer" {
			t.Errorf("listing %d = %+v, want %s on %s matched by offer", i, l, want[0], want[1])
		}
	}
	if out := srv.MustCLI(t, "catalog", "listings"); !strings.Contains(out, "fake-a  swift-2  acme/swift-2  offer") {
		t.Errorf("catalog listings printed:\n%s", out)
	}
}

// openUnmatched is the project's open unmatched items, subject to reason.
func openUnmatched(t *testing.T, srv *catalogServer) map[string]string {
	t.Helper()
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT subject, details->>'reason' FROM review_items
		WHERE project = 'demo' AND kind = 'unmatched' AND status = 'open'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var subject, reason string
		if err := rows.Scan(&subject, &reason); err != nil {
			t.Fatal(err)
		}
		out[subject] = reason
	}
	return out
}

// Success criterion 3: no listed id is linked by a near match.
func TestCatalogNeverNearMatch(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "swift-1", "swift-2")
	srv.syncCLI(t, "vendors")
	srv.clock.Add(time.Minute)
	setList(v, "swift-1", "swift-2", "Swift-2", "swift-2-0611", "swift-latest")
	srv.syncCLI(t, "vendors")

	for _, l := range srv.listings(t, "--vendor", "fake-a") {
		switch l.VendorModel {
		case "Swift-2", "swift-2-0611", "swift-latest":
			if l.ModelID != "" || l.MatchedBy != "" {
				t.Errorf("%s matched %s by %s", l.VendorModel, l.ModelID, l.MatchedBy)
			}
		}
	}
	if unmatched := srv.listings(t, "--unmatched"); len(unmatched) != 3 {
		t.Errorf("--unmatched: %+v, want 3", unmatched)
	}
	want := map[string]string{"fake-a/Swift-2": "no rule matched", "fake-a/swift-2-0611": "no rule matched", "fake-a/swift-latest": "moving alias"}
	got := openUnmatched(t, srv)
	if len(got) != 3 || got["fake-a/swift-latest"] != "moving alias" || got["fake-a/Swift-2"] != want["fake-a/Swift-2"] ||
		got["fake-a/swift-2-0611"] != want["fake-a/swift-2-0611"] {
		t.Fatalf("open unmatched items %v, want %v", got, want)
	}
	if d := srv.show(t, "acme/swift-2"); len(d.Offers) != 2 {
		t.Fatalf("acme/swift-2 has %d offers, want 2", len(d.Offers))
	}

	// A rejected unmatched item stays rejected: the next run opens no item for that id.
	if _, err := srv.Store.Pool().Exec(context.Background(),
		`UPDATE review_items SET status = 'rejected' WHERE project = 'demo' AND subject = 'fake-a/Swift-2'`); err != nil {
		t.Fatal(err)
	}
	srv.clock.Add(time.Minute)
	srv.syncCLI(t, "vendors")
	if got := openUnmatched(t, srv); len(got) != 2 || got["fake-a/Swift-2"] != "" {
		t.Fatalf("after a rejection: open unmatched %v, want Swift-2 left closed", got)
	}
}

func TestCatalogSyncLimited(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "demo")
	resp, body := srv.Do(t, "POST", "/admin/v1/catalog/sync?source=demo", "", core.HeaderReason, "r")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first sync: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/catalog/sync?source=demo", "", core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusTooManyRequests, "limited", "")
	if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || n < 1 || n > 60 {
		t.Fatalf("Retry-After %q, want 1 to 60", resp.Header.Get("Retry-After"))
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/catalog/sync?source=demo", "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
}

func TestCatalogSyncRoles(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "demo")
	var read struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "reader", "--role", "read", "--json")), &read); err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/catalog/sync?source=demo", "", "Authorization", "Bearer "+read.Key, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if resp, body := srv.Do(t, "GET", "/admin/v1/catalog/models", "", "Authorization", "Bearer "+read.Key); resp.StatusCode != http.StatusOK {
		t.Fatalf("a read key reads the catalog: %d %s", resp.StatusCode, body)
	}
	change := registryChangeKey(t, srv.Server)
	resp, body = srv.Do(t, "POST", "/admin/v1/catalog/sync?source=demo", "", "Authorization", "Bearer "+change, core.HeaderReason, "r", core.HeaderOnBehalf, "OPS-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a change key: %d %s", resp.StatusCode, body)
	}
}

func TestCatalogSourcesAdminProject(t *testing.T) {
	srv := startCatalog(t, config.Config{}, func(p *api.Parts) { p.BootstrapToken = "tok" })
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)

	resp, body = srv.Do(t, "PUT", "/admin/v1/catalog/sources/openrouter", `{"enabled": true}`, "Authorization", "Bearer "+otherKey, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "catalog sources are set in the catalog admin project, demo")

	resp, body = srv.Do(t, "PUT", "/admin/v1/catalog/sources/openrouter", `{"enabled": true}`, core.HeaderReason, "turn openrouter on")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "kind") != "catalog_source" {
		t.Fatalf("admin of demo: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/sources", "")
	var list struct {
		Sources []modelcat.SourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("sources: %d %s", resp.StatusCode, body)
	}
	i := slices.IndexFunc(list.Sources, func(s modelcat.SourceInfo) bool { return s.Name == "openrouter" })
	if i < 0 || !list.Sources[i].Enabled || list.Sources[i].Version != 1 || list.Sources[i].Kind != "openrouter" {
		t.Fatalf("openrouter %+v", list.Sources)
	}

	change := registryChangeKey(t, srv.Server)
	resp, body = srv.Do(t, "PUT", "/admin/v1/catalog/sources/openrouter", `{"enabled": false}`, "Authorization", "Bearer "+change, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	resp, body = srv.Do(t, "PUT", "/admin/v1/catalog/sources/mirror", `{"kind": "modelsdev"}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a catalog source that is not built in has kind file")
	resp, body = srv.Do(t, "PUT", "/admin/v1/catalog/sources/demo", `{"kind": "file", "location": "demo.yaml", "colour": 1}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
}

// editable says whether the caller may turn a source on or off: an admin of the catalog admin project, no one else.
func TestCatalogSourcesEditable(t *testing.T) {
	srv := startCatalog(t, config.Config{}, func(p *api.Parts) { p.BootstrapToken = "tok" })
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)
	change := registryChangeKey(t, srv.Server)
	reader, _ := rolesNewKey(t, srv.Server, "reader", core.RoleRead)

	editable := func(who string, header ...string) map[string]bool {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/sources", "", header...)
		var list struct {
			Sources []modelcat.SourceInfo `json:"sources"`
		}
		if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: sources %d %s", who, resp.StatusCode, body)
		}
		out := map[string]bool{}
		for _, s := range list.Sources {
			out[s.Name] = s.Editable
		}
		return out
	}
	if got := editable("admin of demo"); !got["modelsdev"] || !got["openrouter"] || !got["vendors"] {
		t.Errorf("admin of demo: %v, want every source editable", got)
	}
	for who, header := range map[string][]string{
		"change key of demo": rolesAs(change),
		"read key of demo":   rolesAs(reader),
		"admin of other":     {"Authorization", "Bearer " + otherKey},
	} {
		for name, ok := range editable(who, header...) {
			if ok {
				t.Errorf("%s: source %s is editable", who, name)
			}
		}
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/status", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), `"editable":true`) {
		t.Errorf("catalog status: %d %s, want editable false on every source", resp.StatusCode, body)
	}
}

// catalogSourceList is the answer of GET /admin/v1/catalog/sources for the caller header names, by source name.
func catalogSourceList(t *testing.T, srv *catalogServer, header ...string) map[string]modelcat.SourceInfo {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/sources", "", header...)
	var list struct {
		Sources []modelcat.SourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("sources: %d %s", resp.StatusCode, body)
	}
	out := map[string]modelcat.SourceInfo{}
	for _, s := range list.Sources {
		out[s.Name] = s
	}
	return out
}

// editable follows the project BOBR_CATALOG_ADMIN_PROJECT names, not the oldest one: there the oldest project's
// admin gets no switch, and the named project's admin gets one on every source, file sources included.
func TestCatalogSourcesEditableNamedAdminProject(t *testing.T) {
	srv := startCatalog(t, config.Config{CatalogAdminProject: "other"}, func(p *api.Parts) { p.BootstrapToken = "tok" })
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)
	asOther := []string{"Authorization", "Bearer " + otherKey}
	resp, body = srv.Do(t, "PUT", "/admin/v1/catalog/sources/mine", `{"kind": "file", "location": "demo.yaml"}`,
		append(asOther, core.HeaderReason, "a file source")...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("file source mine: %d %s", resp.StatusCode, body)
	}

	for name, s := range catalogSourceList(t, srv) {
		if s.Editable {
			t.Errorf("admin of demo: source %s is editable, want none: other is the catalog admin project", name)
		}
	}
	got := catalogSourceList(t, srv, asOther...)
	for _, name := range []string{"seed", "modelsdev", "litellm", "openrouter", "vercel", "vendors", "mine"} {
		if s, ok := got[name]; !ok || !s.Editable {
			t.Errorf("admin of other: source %s = %+v (listed %v), want it editable", name, s, ok)
		}
	}
}

// The switch writes enabled alone. That turns the source off and on again and leaves its other settings as
// they were, and the answer to GET /admin/v1/catalog/sources keeps saying the admin may change it.
func TestCatalogSourceSwitchKeepsSettings(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml", "every_seconds": 3600}`, "--reason", "demo")
	for _, on := range []bool{false, true} {
		resp, body := srv.Do(t, "PUT", "/admin/v1/catalog/sources/demo", `{"enabled": `+strconv.FormatBool(on)+`}`, core.HeaderReason, "switch")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("enabled %v: %d %s", on, resp.StatusCode, body)
		}
		s := catalogSourceList(t, srv)["demo"]
		wantSkipped := ""
		if !on {
			wantSkipped = "disabled"
		}
		if s.Enabled != on || s.Kind != "file" || s.Location != "demo.yaml" || s.EverySeconds != 3600 || s.Skipped != wantSkipped || !s.Editable {
			t.Errorf("after enabled %v: demo %+v, want the file source as it was, enabled %v", on, s, on)
		}
	}
}

func TestCatalogSyncOfflinePublic(t *testing.T) {
	srv := startCatalog(t, config.Config{CatalogOffline: true})
	resp, body := srv.Do(t, "POST", "/admin/v1/catalog/sync?source=modelsdev", "", core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "catalog source modelsdev is public and BOBR_CATALOG_OFFLINE is set")
}

func TestCatalogModelAndFamily(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	srv.demoSource(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"catalog": "acme/swift-2"}`, "--reason", "r")

	d := srv.show(t, "acme/swift-2")
	if !slices.Equal(d.RegistryModels, []string{"small-1"}) || len(d.Members) != 2 || d.Members[0].ID != "acme/swift-1" {
		t.Fatalf("detail %+v", d)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/families/acme/swift", "")
	var fam core.CatalogFamily
	if err := json.Unmarshal(body, &fam); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("family: %d %s", resp.StatusCode, body)
	}
	if fam.ID != "acme/swift" || fam.Lab != "acme" || len(fam.Members) != 2 || fam.Members[0].ID != "acme/swift-1" || fam.Members[1].ID != "acme/swift-2" {
		t.Fatalf("family %+v", fam)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/models/acme/nope", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "catalog model acme/nope does not exist")
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/families/acme/nope", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "catalog family acme/nope has no members")
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/models?limit=0", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	for _, v := range []string{"maybe", "1", "t", "TRUE"} {
		resp, body = srv.Do(t, "GET", "/admin/v1/catalog/listings?matched="+v, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "matched must be true or false")
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/models?provider=demo-b&q=SWIFT-2", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"id":"acme/swift-2"`) || strings.Contains(string(body), "swift-1") {
		t.Fatalf("search: %d %s", resp.StatusCode, body)
	}
}
