// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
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

// probeCalls is what bobr calls list --op bobr.probe --json lists.
func probeCalls(t *testing.T, srv *servertest.Server) []core.CallRow {
	t.Helper()
	var out struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", "bobr.probe", "--json")), &out); err != nil {
		t.Fatal(err)
	}
	return out.Calls
}

// probeChatRequests is the chat requests a fake vendor got.
func probeChatRequests(v *fakevendor.Vendor) []fakevendor.Request {
	var out []fakevendor.Request
	for _, r := range v.Requests() {
		if strings.HasSuffix(r.Path, "/chat/completions") || strings.HasSuffix(r.Path, "/messages") {
			out = append(out, r)
		}
	}
	return out
}

func TestProbeMakesOneTaggedCall(t *testing.T) {
	srv := servertest.Start(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	before := len(a.Requests())

	row, err := api.New(srv.Parts).Probe(context.Background(), "demo", "small-1", "fake-a")
	if err != nil {
		t.Fatalf("probe: %v (row %+v)", err, row)
	}
	if want := "catalog-probe-" + row.StartedAt.UTC().Format("2006-01-02"); row.Status != "ok" || row.Operation != "bobr.probe" ||
		row.Vendor != "fake-a" || row.Model != "small-1" || row.Run != want || row.CallID == "" || row.Caller != "catalog" {
		t.Fatalf("row %+v, want status ok, operation bobr.probe, vendor fake-a, model small-1, run %s", row, want)
	}

	reqs := a.Requests()[before:]
	if len(reqs) != 1 || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("fake-a got %+v, want one chat request", reqs)
	}
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		MaxTokens           int `json:"max_tokens"`
		MaxCompletionTokens int `json:"max_completion_tokens"`
	}
	if err := json.Unmarshal(reqs[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reqs[0].Body), "Reply with OK.") || len(body.Messages) != 1 || body.Messages[0].Role != "user" ||
		max(body.MaxTokens, body.MaxCompletionTokens) != 16 {
		t.Errorf("request body %s, want one user message Reply with OK. and max tokens 16", reqs[0].Body)
	}
	if n := len(probeChatRequests(b)); n != 0 {
		t.Errorf("fake-b got %d chat requests", n)
	}

	snap, err := srv.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Operations["bobr.probe"]; ok {
		t.Error("the probe registered operation bobr.probe")
	}
	calls := probeCalls(t, srv)
	if len(calls) != 1 || calls[0].CallID != row.CallID || calls[0].Run != row.Run || calls[0].Status != "ok" ||
		calls[0].HasCapture || calls[0].CacheStatus == core.CacheHit {
		t.Errorf("calls list --op bobr.probe: %+v, want the probe's row, not captured", calls)
	}
}

func TestProbeUsesOnlyItsVendor(t *testing.T) {
	srv := servertest.Start(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	a.SetDefault(fakevendor.Reply{Status: 500, Body: `{"error": {"message": "the fake vendor is down"}}`})

	row, err := api.New(srv.Parts).Probe(context.Background(), "demo", "small-1", "fake-a")
	if err == nil || row.Status == "ok" || row.Vendor != "fake-a" || row.HTTPStatus != 500 || row.ErrorKind == "" {
		t.Fatalf("probe on a failing fake-a: %+v, %v; want an error and a failed row on fake-a", row, err)
	}
	if row.ErrorMessage != "" {
		t.Errorf("the row keeps the vendor's text %q", row.ErrorMessage)
	}
	if n := len(probeChatRequests(b)); n != 0 {
		t.Errorf("fake-b got %d chat requests, want none", n)
	}
	for _, c := range probeCalls(t, srv) {
		if c.Vendor != "fake-a" {
			t.Errorf("a probe row on %s: %+v", c.Vendor, c)
		}
	}
}

// probeClock is the server's and the catalog's clock: the system's, moved on by what a test adds.
type probeClock struct {
	mu  sync.Mutex
	off time.Duration
}

func (c *probeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().UTC().Add(c.off)
}

func (c *probeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.off += d
}

// probeSwift2 is model swift-2: acme/swift-2 on fake-a, then fake-b.
const probeSwift2 = `{"catalog": "acme/swift-2", "types": ["chat"], "capabilities": {"thinking_levels": ["low", "medium", "high"]},
	"price": {"input": 2, "output": 8},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "swift-2"}]}, {"vendors": [{"vendor": "fake-b", "vendor_model": "swift-2"}]}]}`

// probeFollow starts a server with demo-v2 synced from a file source, the slice on two fake vendors bound to
// demo-a (listed) and demo-b (not listed), model swift-2 on fake-a then fake-b, and each family given following
// acme/swift on swift-2. fake-a lists swift-1, swift-2 and swift-3.
func probeFollow(t *testing.T, families ...string) (*servertest.Server, *probeClock) {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v2.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	clock := &probeClock{}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Clock = clock
		p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Clock: clock, Log: p.Log, Config: config.Config{CatalogDir: dir}})
	})
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "r")
	srv.MustCLI(t, "catalog", "sync", "--source", "demo", "--json")
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"catalog": {"provider": "demo-b", "list": "off"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "model", "swift-2", "--spec", probeSwift2, "--reason", "r")
	for _, f := range families {
		srv.MustCLI(t, "set", "family", f, "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}`,
			"--reason", "r")
	}
	a.SetModels(fakevendor.Model{ID: "swift-1"}, fakevendor.Model{ID: "swift-2"}, fakevendor.Model{ID: "swift-3"})
	return srv, clock
}

// probeCurrent is the model a family of project demo is on.
func probeCurrent(t *testing.T, srv *servertest.Server, family string) string {
	t.Helper()
	snap, err := srv.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return snap.Families[family].Current
}

// The acceptance step: a sync that moves family swift to swift-3 probes it first, once, on fake-a.
func TestSyncProbesBeforeTheMove(t *testing.T) {
	srv, clock := probeFollow(t, "swift")
	today := "catalog-probe-" + clock.Now().UTC().Format("2006-01-02")
	srv.MustCLI(t, "catalog", "sync", "--source", "vendors", "--json")
	calls := probeCalls(t, srv)
	if len(calls) != 1 {
		t.Fatalf("probe rows %+v, want one", calls)
	}
	if c := calls[0]; c.Vendor != "fake-a" || c.VendorModel != "swift-3" || c.Model != "swift-3" || c.Status != "ok" || c.Run != today {
		t.Errorf("probe row %+v, want fake-a, swift-3, ok, run %s", c, today)
	}
	if got := probeCurrent(t, srv, "swift"); got != "swift-3" {
		t.Fatalf("family swift is on %s, want swift-3", got)
	}

	clock.Add(time.Minute) // a source runs at most once a minute
	srv.MustCLI(t, "catalog", "sync", "--source", "vendors", "--json")
	if calls := probeCalls(t, srv); len(calls) != 1 {
		t.Errorf("after a second sync: probe rows %+v, want one", calls)
	}
}

// A row an app posts that looks like a passed probe of swift-3 today does not stand in for one: the sync still
// probes fake-a before the move.
func TestSyncProbesPastAPostedRow(t *testing.T) {
	srv, clock := probeFollow(t, "swift")
	now := clock.Now().UTC()
	body, err := json.Marshal(map[string]any{"calls": []map[string]any{{"external_id": "posted-probe", "operation": "bobr.probe",
		"model": "swift-3", "vendor": "fake-a", "vendor_model": "swift-3", "status": "ok", "run": "catalog-probe-" + now.Format("2006-01-02"),
		"started_at": now.Add(-time.Minute).Format(time.RFC3339Nano)}}})
	if err != nil {
		t.Fatal(err)
	}
	if resp, got := srv.Do(t, "POST", "/v1/ledger/calls", string(body)); resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	srv.MustCLI(t, "catalog", "sync", "--source", "vendors", "--json")
	var probes []core.CallRow
	for _, c := range probeCalls(t, srv) {
		if c.Source == core.SourceGateway {
			probes = append(probes, c)
		}
	}
	if len(probes) != 1 || probes[0].Caller != "catalog" || probes[0].Vendor != "fake-a" || probes[0].Status != "ok" {
		t.Fatalf("gateway probe rows %+v, want one ok probe on fake-a by catalog", probes)
	}
	if got := probeCurrent(t, srv, "swift"); got != "swift-3" {
		t.Errorf("family swift is on %s, want swift-3", got)
	}
}

// Two families that move to one model in one run share its probe: the second reuses the first one's pass.
func TestSyncProbesOnceForTwoFamilies(t *testing.T) {
	srv, _ := probeFollow(t, "quick", "swift")
	srv.MustCLI(t, "catalog", "sync", "--source", "vendors", "--json")
	if calls := probeCalls(t, srv); len(calls) != 1 {
		t.Errorf("probe rows %+v, want one", calls)
	}
	for _, f := range []string{"quick", "swift"} {
		if got := probeCurrent(t, srv, f); got != "swift-3" {
			t.Errorf("family %s is on %s, want swift-3", f, got)
		}
	}
}
