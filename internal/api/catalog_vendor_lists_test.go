// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// The sources route shows each vendor the vendors source lists, with its own last try, failures and ids listed.
func TestCatalogSourcesVendorLists(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	a, c := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil) // fake-a on openai, fake-b on anthropic: neither has a catalog block
	setList(a, "small-1", "large-1")
	c.Key = "sk-fake-c" // fake-c has no key, so its list is refused
	srv.MustCLI(t, "set", "vendor", "fake-c", "--spec", `{"adapter": "openai", "base_url": "`+c.URL+`/v1"}`, "--reason", "t")

	res := srv.syncCLI(t, "vendors")
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Counts["listings"] != 2 || res.Runs[0].Counts["failed_vendors"] != 1 {
		t.Fatalf("vendors run %+v, want ok with fake-a's two ids and fake-c failed", res.Runs)
	}
	if got := openUnmatched(t, srv); len(got) != 0 {
		t.Errorf("open unmatched items %v, want none", got)
	}
	if got := srv.listings(t, "--vendor", "fake-a"); len(got) != 2 || got[0].ModelID != "" || got[1].ModelID != "" {
		t.Errorf("fake-a listings %+v, want two matched to nothing", got)
	}

	vendors := func() []modelcat.VendorListState {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/sources", "")
		var list struct {
			Sources []modelcat.SourceInfo `json:"sources"`
		}
		if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("sources: %d %s", resp.StatusCode, body)
		}
		i := slices.IndexFunc(list.Sources, func(s modelcat.SourceInfo) bool { return s.Name == "vendors" })
		if i < 0 {
			t.Fatalf("no vendors source in %s", body)
		}
		for _, s := range list.Sources {
			if s.Name != "vendors" && s.Vendors != nil {
				t.Errorf("source %s has vendors %+v, want none", s.Name, s.Vendors)
			}
		}
		return list.Sources[i].Vendors
	}
	got := vendors()
	if len(got) != 2 || got[0].Vendor != "fake-a" || got[1].Vendor != "fake-c" {
		t.Fatalf("vendors %+v, want fake-a and fake-c (fake-b is on anthropic with no catalog block)", got)
	}
	started := res.Runs[0].StartedAt
	if g := got[0]; !g.LastRun.Equal(started) || g.LastOKAt.IsZero() || g.Failures != 0 || g.LastError != "" || g.Listed != 2 {
		t.Errorf("fake-a %+v, want listed 2, good in this run", g)
	}
	if g := got[1]; !g.LastRun.Equal(started) || !g.LastOKAt.IsZero() || g.Failures != 1 || !strings.Contains(g.LastError, "HTTP 401") || g.Listed != 0 {
		t.Errorf("fake-c %+v, want one failure with HTTP 401", g)
	}

	srv.clock.Add(time.Minute) // a source runs at most once a minute
	srv.syncCLI(t, "vendors")
	if got := vendors(); len(got) != 2 || got[1].Failures != 2 {
		t.Errorf("after a second sync: %+v, want fake-c failing twice in a row", got)
	}
}

// A vendor the source lists but never tried is on the sources route with no last_run and no last_ok_at, as the
// OpenAPI says ("absent when never"), and a project with no vendor to list has no vendors field at all.
func TestCatalogSourcesVendorNeverListed(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	raw := func() json.RawMessage {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/sources", "")
		var list struct {
			Sources []map[string]json.RawMessage `json:"sources"`
		}
		if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("sources: %d %s", resp.StatusCode, body)
		}
		for _, s := range list.Sources {
			if string(s["name"]) == `"vendors"` {
				return s["vendors"]
			}
		}
		t.Fatalf("no vendors source in %s", body)
		return nil
	}
	if got := raw(); got != nil {
		t.Errorf("vendors with no vendor to list: %s, want the field left out", got)
	}
	srv.MustCLI(t, "set", "vendor", "fake-c", "--spec", `{"adapter": "openai", "base_url": "https://fake-c.example.com/v1"}`, "--reason", "t")
	if got, want := string(raw()), `[{"vendor":"fake-c","failures":0,"last_error":"","listed":0}]`; got != want {
		t.Errorf("vendors before any run: %s, want %s", got, want)
	}
}

// A vendor on an adapter no lister serves (mistral), with a catalog block that sets only prices, is not listed: a
// vendors sync never tries it and counts no failure, the sources route leaves it out, and its models route answers
// no ids and says why. A write whose catalog.list names no lister is refused 400 invalid with the listers' names, on the route and
// in the CLI, and changes nothing.
func TestCatalogVendorNoLister(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	a, c := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil) // fake-a on openai, fake-b on anthropic: neither has a catalog block
	setList(a, "small-1")
	setList(c, "large-1")
	spec := `{"adapter": "mistral", "base_url": "` + c.URL + `/v1", "catalog": {"prices": "manual"}}`
	srv.MustCLI(t, "set", "vendor", "fake-c", "--spec", spec, "--reason", "t")

	for range 3 {
		res := srv.syncCLI(t, "vendors")
		if len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Counts["failed_vendors"] != 0 || res.Runs[0].Error != "" {
			t.Fatalf("vendors run %+v, want ok with nothing failed", res.Runs)
		}
		srv.clock.Add(time.Minute) // a source runs at most once a minute
	}
	if n := len(c.Requests()); n != 0 {
		t.Errorf("fake-c got %d requests, want none: no lister serves mistral", n)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/sources", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), `"fake-c"`) || !strings.Contains(string(body), `"vendor":"fake-a"`) {
		t.Fatalf("sources: %d %s, want fake-a's list and not fake-c's", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/upstream/vendors/fake-c/models", "")
	if resp.StatusCode != http.StatusOK || string(body) != `{"vendor":"fake-c","listed_at":null,"models":[],`+
		`"not_listed":"this vendor's adapter cannot list models; set catalog.list to a lister it serves, such as openai, to list it"}`+"\n" {
		t.Fatalf("fake-c's models: %d %q, want none, never listed, and why", resp.StatusCode, body)
	}

	const want = "catalog.list names opnai, which is not a lister; the listers are anthropic, openai, or off"
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-c",
		`{"spec":{"adapter":"mistral","base_url":"`+c.URL+`/v1","catalog":{"list":"opnai"}}}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, want) {
		t.Fatalf("message %q, want it to hold %q", msg, want)
	}
	if _, stderr, code := srv.CLI(t, "set", "vendor", "fake-c", "--patch", `{"catalog": {"list": "opnai"}}`, "--reason", "r"); code == 0 ||
		!strings.Contains(stderr, want) {
		t.Fatalf("CLI: exit %d, stderr %q, want it refused with %q", code, stderr, want)
	}
	if _, body = srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-c", ""); at(decode(t, body), "spec", "catalog", "list") != nil ||
		at(decode(t, body), "spec", "catalog", "prices") != "manual" {
		t.Fatalf("the refused writes changed fake-c: %s", body)
	}
}
