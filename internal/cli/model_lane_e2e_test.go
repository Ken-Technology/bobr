// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// laneServer is bobr with the fake vendor's slice: small-1 at version 1, tier 0 fake-a sync, tier 1 fake-b sync.
func laneServer(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv
}

// laneGet reads small-1 with bobr get model small-1 --json.
func laneGet(t *testing.T, srv *servertest.Server) (int64, core.ModelSpec) {
	t.Helper()
	var obj struct {
		Version int64          `json:"version"`
		Spec    core.ModelSpec `json:"spec"`
	}
	out := srv.MustCLI(t, "get", "model", "small-1", "--json")
	if err := json.Unmarshal([]byte(out), &obj); err != nil || obj.Version == 0 {
		t.Fatalf("get model small-1 --json: %v\n%s", err, out)
	}
	return obj.Version, obj.Spec
}

func TestModelLaneAddAndRemove(t *testing.T) {
	srv := laneServer(t)
	_, before := laneGet(t, srv)

	out := srv.MustCLI(t, "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0",
		"--service-tier", "flex", "--price-input", "0.5", "--price-output", "1", "--reason", "test")
	if !strings.HasPrefix(out, "model small-1 is now version 2 (change ") {
		t.Fatalf("lane add: %q", out)
	}
	version, spec := laneGet(t, srv)
	want := core.RouteVendor{Vendor: "fake-a", VendorModel: before.Route[0].Vendors[0].VendorModel, ServiceTier: "flex",
		Lane: core.LaneFlex, Price: &core.Price{Input: 0.5, Output: 1}}
	if version != 2 || len(spec.Route) != 2 || len(spec.Route[0].Vendors) != 2 || !reflect.DeepEqual(spec.Route[0].Vendors[1], want) {
		t.Fatalf("after lane add, version %d, route %+v; want the entry %+v last in tier 0", version, spec.Route, want)
	}
	if !reflect.DeepEqual(spec.Route[0].Vendors[0], before.Route[0].Vendors[0]) || !reflect.DeepEqual(spec.Route[1], before.Route[1]) ||
		!reflect.DeepEqual(spec.Price, before.Price) {
		t.Fatalf("lane add changed more than one entry: %+v, was %+v", spec, before)
	}
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindModel, "small-1", 0, 1)
	if err != nil || len(changes) != 1 || changes[0].Version != 2 || changes[0].Reason != "test" {
		t.Fatalf("the newest change of small-1: %+v, %v; want version 2 with reason test", changes, err)
	}

	out = srv.MustCLI(t, "model", "lane", "remove", "small-1", "--vendor", "fake-a", "--lane", "flex", "--reason", "test")
	if !strings.HasPrefix(out, "model small-1 is now version 3 (change ") {
		t.Fatalf("lane remove: %q", out)
	}
	if version, spec = laneGet(t, srv); version != 3 || !reflect.DeepEqual(spec, before) {
		t.Fatalf("after lane remove, version %d, spec %+v; want version 3 and the spec before the add, %+v", version, spec, before)
	}

	// The entry is gone now: a second remove is a local refusal, and writes nothing.
	_, stderr, code := srv.CLI(t, "model", "lane", "remove", "small-1", "--vendor", "fake-a", "--lane", "flex")
	if code != cli.ExitError || stderr != "error: model small-1 has no flex entry for vendor fake-a\n" {
		t.Fatalf("a remove of no entry: exit %d, stderr %q", code, stderr)
	}
	// A tier past the last one, and no sync entry to copy the vendor model from: local refusals, with --json too.
	_, stderr, code = srv.CLI(t, "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "batch", "--tier", "2")
	if code != cli.ExitError || stderr != "error: model small-1 has 2 tiers: --tier counts from 0\n" {
		t.Fatalf("a tier past the last: exit %d, stderr %q", code, stderr)
	}
	stdout, _, code := srv.CLI(t, "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "batch", "--tier", "1", "--json")
	var refusal struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &refusal); err != nil || code != cli.ExitError || refusal.Error.Code != "local" ||
		refusal.Error.Message != "tier 1 of model small-1 has no sync entry for vendor fake-a; give --vendor-model" {
		t.Fatalf("no sync entry under --json: exit %d, stdout %q", code, stdout)
	}
	if version, _ = laneGet(t, srv); version != 3 {
		t.Fatalf("a local refusal wrote: small-1 is version %d, want 3", version)
	}

	// A batch entry with a vendor model of its own lands in tier 1.
	srv.MustCLI(t, "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "batch", "--tier", "1", "--vendor-model", "small-1-batch")
	if _, spec = laneGet(t, srv); len(spec.Route[1].Vendors) != 2 || spec.Route[1].Vendors[1].VendorModel != "small-1-batch" ||
		spec.Route[1].Vendors[1].Lane != core.LaneBatch || spec.Route[1].Vendors[1].Price != nil {
		t.Fatalf("a batch entry in tier 1: %+v", spec.Route)
	}
}

// A second entry for one vendor and lane is bobr's model check's to refuse: exit 5, and nothing changes.
func TestModelLaneAddTwiceIsRefused(t *testing.T) {
	srv := laneServer(t)
	add := []string{"model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0", "--service-tier", "flex", "--reason", "test"}
	srv.MustCLI(t, add...)
	version, spec := laneGet(t, srv)

	_, stderr, code := srv.CLI(t, add...)
	if code != cli.ExitAPI || !strings.Contains(stderr, "is in lane flex twice") {
		t.Fatalf("a second lane add: exit %d, stderr %q; want 5 and the model check's refusal", code, stderr)
	}
	if v, s := laneGet(t, srv); v != version || !reflect.DeepEqual(s, spec) {
		t.Fatalf("the refused add changed small-1: version %d, was %d", v, version)
	}
}

func TestModelLaneDryRun(t *testing.T) {
	srv := laneServer(t)
	_, before := laneGet(t, srv)
	out := srv.MustCLI(t, "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0", "--dry-run")
	if out != "dry run: model small-1 would be version 2; nothing was written\n" {
		t.Fatalf("lane add --dry-run: %q", out)
	}
	if version, spec := laneGet(t, srv); version != 1 || !reflect.DeepEqual(spec, before) {
		t.Fatalf("after a dry run small-1 is version %d, want 1 and the same spec", version)
	}

	// --json prints bobr's answer as it came.
	out = srv.MustCLI(t, "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0", "--json")
	var answer struct {
		Object struct {
			Version int64 `json:"version"`
		} `json:"object"`
		Change struct {
			ID int64 `json:"id"`
		} `json:"change"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Object.Version != 2 || answer.Change.ID == 0 {
		t.Fatalf("lane add --json: %v\n%s", err, out)
	}
	out = srv.MustCLI(t, "model", "lane", "remove", "small-1", "--vendor", "fake-a", "--lane", "flex", "--dry-run")
	if out != "dry run: model small-1 would be version 3; nothing was written\n" {
		t.Fatalf("lane remove --dry-run: %q", out)
	}
	if version, _ := laneGet(t, srv); version != 2 {
		t.Fatalf("after a dry run of remove small-1 is version %d, want 2", version)
	}
}

// On a 409 the command prints bobr's error, then says the model changed while it ran.
func TestModelLaneConflict(t *testing.T) {
	var mu sync.Mutex
	var reason string
	var put struct {
		Spec            core.ModelSpec `json:"spec"`
		ExpectedVersion int64          `json:"expected_version"`
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"kind":"model","name":"small-1","version":2,"spec":{"types":["chat"],`+
				`"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"m"}]}]}}`)
			return
		}
		mu.Lock()
		reason = r.Header.Get(core.HeaderReason)
		_ = json.NewDecoder(r.Body).Decode(&put)
		mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"code":"conflict","message":"model small-1 is at version 3, not 2"}}`)
	}))
	defer front.Close()
	env := map[string]string{"BOBR_URL": front.URL, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}

	_, stderr, code := run(env, "", "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0")
	if code != cli.ExitAPI || !strings.Contains(stderr, "conflict") ||
		!strings.HasSuffix(stderr, "model small-1 changed while this command ran; run it again\n") {
		t.Fatalf("lane add on a 409: exit %d, stderr %q", code, stderr)
	}
	mu.Lock()
	if reason != "bobr model lane add small-1" || put.ExpectedVersion != 2 || len(put.Spec.Route) != 1 || len(put.Spec.Route[0].Vendors) != 2 ||
		!reflect.DeepEqual(put.Spec.Route[0].Vendors[1], core.RouteVendor{Vendor: "fake-a", VendorModel: "m", Lane: core.LaneFlex}) {
		t.Errorf("the PUT: reason %q, expected_version %d, route %+v; want %q, 2 and fake-a flex on m",
			reason, put.ExpectedVersion, put.Spec.Route, "bobr model lane add small-1")
	}
	mu.Unlock()

	stdout, stderr, code := run(env, "", "model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0", "--json")
	if code != cli.ExitAPI || !strings.Contains(stdout, `"conflict"`) || strings.Contains(stderr, "changed while") {
		t.Fatalf("lane add --json on a 409: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	// remove reads the model too: an entry it does not hold is a local refusal, and nothing is written.
	_, stderr, code = run(env, "", "model", "lane", "remove", "small-1", "--vendor", "fake-a", "--lane", "flex")
	if code != cli.ExitError || stderr != "error: model small-1 has no flex entry for vendor fake-a\n" {
		t.Fatalf("lane remove of no entry: exit %d, stderr %q", code, stderr)
	}
}

// Usage errors exit 2 and send nothing.
func TestModelLaneUsage(t *testing.T) {
	hits := 0
	var mu sync.Mutex
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer front.Close()
	env := map[string]string{"BOBR_URL": front.URL, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	add := []string{"model", "lane", "add", "small-1", "--vendor", "fake-a", "--lane", "flex", "--tier", "0"}
	remove := []string{"model", "lane", "remove", "small-1", "--vendor", "fake-a", "--lane", "flex"}
	with := func(base []string, args ...string) []string { return append(append([]string{}, base...), args...) }
	for _, c := range []struct {
		args []string
		want string
	}{
		{with(add[:4], "--vendor", "fake-a", "--lane", "sync", "--tier", "0"), `--lane must be flex or batch, got "sync"`},
		{with(remove[:4], "--vendor", "fake-a", "--lane", "sync"), `--lane must be flex or batch, got "sync"`},
		{with(remove[:4], "--vendor", "fake-a"), `--lane must be flex or batch, got ""`},
		{with(add[:4], "--vendor", "fake-a", "--lane", "flex"), "give --tier N"},
		{with(add, "--tier", "-1"), "--tier counts from 0, got -1"},
		{with(add[:4], "--vendor", "fake-a", "--lane", "flex", "--tier", "one"), "invalid value"},
		{with(remove, "--tier", "0"), "flag provided but not defined: -tier"},
		{with(remove, "--vendor-model", "x"), "flag provided but not defined: -vendor-model"},
		{with(remove, "--price-input", "1"), "flag provided but not defined: -price-input"},
		{with(add, "--price-input", "-1"), "--price-input must be a number >= 0, got -1"},
		{with(add, "--price-output", "cheap"), "invalid value"},
		{with(add, "--price-output", "NaN"), "--price-output must be a number >= 0, got NaN"},
		{with(add, "--price-input", "0"), "a lane price needs a rate above 0"},
		{add[:3], "want one model name"},
		{with(add[:3], "small-1", "small-2", "--vendor", "fake-a", "--lane", "flex", "--tier", "0"), "want one model name"},
		{with(add[:3], "Not A Name", "--vendor", "fake-a", "--lane", "flex", "--tier", "0"), "is not a model name"},
		{with(add[:4], "--lane", "flex", "--tier", "0"), "give --vendor"},
		{with(remove[:4], "--vendor", "fake a", "--lane", "flex"), `--vendor must be a vendor name, got "fake a"`},
	} {
		_, stderr, code := run(env, "", c.args...)
		if code != cli.ExitUsage || !strings.Contains(stderr, c.want) || !strings.Contains(stderr, "Usage: bobr model lane ") {
			t.Errorf("bobr %s: exit %d, stderr %q; want 2 and %q with the usage", strings.Join(c.args, " "), code, stderr, c.want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("usage errors sent %d requests, want 0", hits)
	}

	// --help prints the usage, and bobr help lists both commands.
	for _, words := range [][]string{add[:3], remove[:3]} {
		out, _, code := run(env, "", with(words, "--help")...)
		if code != cli.ExitOK || !strings.HasPrefix(out, "Usage: bobr "+strings.Join(words, " ")+" MODEL --vendor V --lane flex|batch") {
			t.Errorf("bobr %s --help: exit %d, stdout %q", strings.Join(words, " "), code, out)
		}
	}
	out, _, _ := run(env, "", "help")
	for _, want := range []string{"Add a flex or batch entry to a model's route", "Remove a model's flex or batch entry"} {
		if !strings.Contains(out, want) {
			t.Errorf("bobr help has no %q", want)
		}
	}
}
