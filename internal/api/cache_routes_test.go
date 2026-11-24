// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cacheRoutes is every admin route of the cache workstream, with its role.
var cacheRoutes = []struct {
	pattern string
	role    core.Role4Key
}{
	{"GET /admin/v1/cache/stats", core.RoleRead},
	{"POST /admin/v1/cache/purge", core.RoleChange},
	{"GET /admin/v1/cache/report", core.RoleRead},
	{"POST /admin/v1/cache/refresh", core.RoleChange},
	{"POST /admin/v1/cache/simulate", core.RoleRead},
	{"GET /admin/v1/cache/plans", core.RoleRead},
	{"GET /admin/v1/cache/plans/history", core.RoleRead},
	{"POST /admin/v1/cache/plans/compute", core.RoleChange},
	{"GET /admin/v1/cache/calibrations", core.RoleRead},
	{"POST /admin/v1/cache/calibrate", core.RoleChange},
	{"POST /admin/v1/cache/predict", core.RoleRead},
	{"GET /admin/v1/calls/{id}/cache", core.RoleRead},
	{"GET /admin/v1/cache/alerts", core.RoleRead},
}

// startWithoutCacheServices starts a server whose eight cache services are nil, as before the tasks that
// build them merge: every cache route must then answer not built, whatever its handler.
func startWithoutCacheServices(t *testing.T) *servertest.Server {
	t.Helper()
	return servertest.Start(t, func(p *api.Parts) {
		p.CacheAdmin, p.CacheReporter, p.CacheAlerts, p.CacheCalibrator = nil, nil, nil, nil
		p.CacheSimulator, p.CachePlans, p.CachePredictor, p.CacheExplainer = nil, nil, nil, nil
	})
}

// cacheRequest is the method, path and body of a request to a cache route pattern.
func cacheRequest(pattern string) (method, path, body string) {
	method, path, _ = strings.Cut(pattern, " ")
	path = strings.Replace(path, "{id}", "00000000-0000-4000-8000-000000000001", 1)
	if method == http.MethodPost {
		body = "{}"
	}
	return method, path, body
}

func TestCacheRoutesNotBuilt(t *testing.T) {
	srv := startWithoutCacheServices(t)
	table := map[string]api.Route{}
	for _, rt := range api.New(srv.Parts).Routes() {
		table[rt.Pattern] = rt
	}
	for _, c := range cacheRoutes {
		if rt, ok := table[c.pattern]; !ok || rt.Role != c.role || rt.Format != api.FormatAdmin {
			t.Errorf("%s: in the route table %v, role %q, format %d; want role %s, the admin format", c.pattern, ok, rt.Role, rt.Format, c.role)
		}
		method, path, body := cacheRequest(c.pattern)
		header := []string{}
		if c.pattern == "POST /admin/v1/cache/purge" || c.pattern == "POST /admin/v1/cache/calibrate" {
			header = append(header, core.HeaderReason, "test")
		}
		resp, got := srv.Do(t, method, path, body, header...)
		v := map[string]any{}
		if err := json.Unmarshal(got, &v); err != nil || resp.StatusCode != http.StatusNotFound || len(v) != 1 ||
			at(v, "error", "code") != "not_found" || at(v, "error", "message") != c.pattern+" is not built yet" {
			t.Errorf("%s: %d %s, want 404 not_found %q in the admin format", c.pattern, resp.StatusCode, got, c.pattern+" is not built yet")
		}
	}
}

func TestCacheRoutesCheckRoles(t *testing.T) {
	srv := startWithoutCacheServices(t)
	keys := rolesKeys(t, srv)
	for _, c := range []struct {
		pattern string
		role    core.Role4Key
	}{
		{"GET /admin/v1/cache/stats", core.RoleCall},
		{"POST /admin/v1/cache/purge", core.RoleRead},
		{"POST /admin/v1/cache/refresh", core.RoleRead},
	} {
		method, path, body := cacheRequest(c.pattern)
		resp, got := srv.Do(t, method, path, body, "Authorization", "Bearer "+keys[c.role], core.HeaderReason, "test")
		if resp.StatusCode != http.StatusForbidden || at(decode(t, got), "error", "code") != "forbidden" {
			t.Errorf("%s with a %s key: %d %s, want 403 forbidden", c.pattern, c.role, resp.StatusCode, got)
		}
	}
}

func TestCacheChangeKind(t *testing.T) {
	srv := startWithoutCacheServices(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?kind=cache", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("changes of kind cache: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Changes) != 0 {
		t.Fatalf("changes of kind cache: %v %s", err, body)
	}
}

// TestCacheDemoFileApplies is acceptance step 0 of the cache workstream: the demo registry file applies on
// top of the foundation's slice, and the demo run is 20 canonical requests that share one long system text.
func TestCacheDemoFileApplies(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "apply", "../../examples/cache/demo.yaml", "--reason", "cache demo")

	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/small-b", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("model small-b: %d %s", resp.StatusCode, body)
	}
	var model struct {
		Spec core.ModelSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &model); err != nil {
		t.Fatal(err)
	}
	route := model.Spec.Route
	if len(route) != 1 || len(route[0].Vendors) != 1 || route[0].Vendors[0].Vendor != "fake-b" {
		t.Fatalf("small-b route %+v, want one tier with fake-b", route)
	}
	rules := route[0].Vendors[0].PromptCacheRules
	if rules == nil || rules.LongTTLSeconds != 10 || rules.ReadableAt != core.ReadableAtEnd || rules.Mode != core.PromptCacheBreakpoints {
		t.Fatalf("small-b fake-b rules %+v", rules)
	}
	if !model.Spec.Capabilities.PromptCache || model.Spec.Price.CacheWriteLong != 6 {
		t.Fatalf("small-b capabilities %+v, price %+v", model.Spec.Capabilities, model.Spec.Price)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("model small-1: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &model); err != nil {
		t.Fatal(err)
	}
	if r := model.Spec.Route; len(r) != 2 || r[0].Vendors[0].Vendor != "fake-a" || r[0].Vendors[0].PromptCacheRules == nil ||
		r[0].Vendors[0].PromptCacheRules.Affinity != core.AffinityPromptCacheKey || r[1].Vendors[0].Vendor != "fake-b" {
		t.Fatalf("small-1 route %+v", r)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/objects/settings/project", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	var settings struct {
		Spec core.SettingsSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		t.Fatal(err)
	}
	if n := settings.Spec.CacheNotify; len(n) != 1 || n[0] != "hook" {
		t.Fatalf("settings cache_notify %v, want [hook]", n)
	}

	// The demo run.
	data, err := os.ReadFile("../../examples/cache/run.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var system string
	questions := map[string]bool{}
	lines := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		lines++
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		var req core.Request
		if err := dec.Decode(&req); err != nil {
			t.Fatalf("line %d: %v", lines, err)
		}
		if len(req.System) != 1 || req.System[0].Type != core.PartText || len(req.Messages) != 1 || req.Messages[0].Role != core.RoleUser ||
			len(req.Messages[0].Content) != 1 || req.Messages[0].Content[0].Type != core.PartText || req.MaxTokens != 256 ||
			req.Temperature == nil || *req.Temperature != 0 {
			t.Fatalf("line %d is not one system text and one user question with max_tokens 256 and temperature 0: %s", lines, sc.Bytes())
		}
		if lines == 1 {
			system = req.System[0].Text
		} else if req.System[0].Text != system {
			t.Fatalf("line %d has another system text", lines)
		}
		q := req.Messages[0].Content[0].Text
		if q == "" || questions[q] {
			t.Fatalf("line %d repeats or leaves out its question %q", lines, q)
		}
		questions[q] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if lines != 20 || len(system) < 2000 {
		t.Fatalf("%d lines with a system text of %d bytes, want 20 lines and at least 2,000 bytes", lines, len(system))
	}
}
