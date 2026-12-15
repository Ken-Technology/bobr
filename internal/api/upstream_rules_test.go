// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A vendor's and the project's upstream rules are written with the object routes and read back; a value other than
// ask, auto or ignore is refused 400 invalid, naming the field, and changes nothing.
func TestUpstreamRulesRoundTrip(t *testing.T) {
	srv := servertest.Start(t)

	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-a",
		`{"spec":{"adapter":"openai","base_url":"https://api.example.com/v1","upstream":{"price_change":"auto"}}}`,
		core.HeaderReason, "fake-a's prices apply on their own")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put fake-a: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-a", "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "spec", "upstream", "price_change") != "auto" {
		t.Fatalf("get fake-a: %d %s, want upstream.price_change auto", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-a",
		`{"spec":{"adapter":"openai","base_url":"https://api.example.com/v1","upstream":{"price_change":"always"}}}`,
		core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, `upstream.price_change: must be ask, auto or ignore, got "always"`) {
		t.Fatalf("message %q does not name upstream.price_change", msg)
	}
	if _, body = srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-a", ""); at(decode(t, body), "spec", "upstream", "price_change") != "auto" {
		t.Fatalf("the refused write changed fake-a: %s", body)
	}

	srv.MustCLI(t, "set", "settings", "--patch", `{"catalog": {"upstream": {"new_model": "ignore"}}}`, "--reason", "no new models")
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/settings/project", "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "spec", "catalog", "upstream", "new_model") != "ignore" {
		t.Fatalf("get settings: %d %s, want catalog.upstream.new_model ignore", resp.StatusCode, body)
	}
	_, stderr, code := srv.CLI(t, "set", "settings", "--patch", `{"catalog": {"upstream": {"limits_change": "later"}}}`, "--reason", "r")
	if code == 0 || !strings.Contains(stderr, `catalog.upstream.limits_change: must be ask, auto or ignore, got "later"`) {
		t.Fatalf("a bad settings rule: exit %d, stderr %q", code, stderr)
	}
}

// The vendor patch the docs show adds a rule beside the vendor's catalog binding, a bad value in it is refused
// naming the field, a change key can write neither block, and patching the last rule away stores no upstream block.
func TestUpstreamRulesPatchAndRoles(t *testing.T) {
	srv := refsSlice(t)
	change := "Bearer " + registryChangeKey(t, srv)
	spec := func() map[string]any {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-a", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get fake-a: %d %s", resp.StatusCode, body)
		}
		s, _ := at(decode(t, body), "spec").(map[string]any)
		return s
	}

	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "r")
	if s := spec(); s["upstream"] != nil {
		t.Fatalf("a vendor written without upstream reads back with it: %v", s)
	}

	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"upstream": {"price_change": "ask"}}`, "--reason", "ask before fake-a's prices change")
	if s := spec(); at(s, "upstream", "price_change") != "ask" || at(s, "catalog", "provider") != "demo-a" {
		t.Fatalf("after the upstream patch: %v, want upstream.price_change ask and catalog.provider demo-a", s)
	}

	_, stderr, code := srv.CLI(t, "set", "vendor", "fake-a", "--patch", `{"upstream": {"new_version": "never"}}`, "--reason", "r")
	if code == 0 || !strings.Contains(stderr, `upstream.new_version: must be ask, auto or ignore, got "never"`) {
		t.Fatalf("a bad vendor rule: exit %d, stderr %q", code, stderr)
	}

	for _, c := range []struct{ path, patch string }{
		{"/admin/v1/objects/vendor/fake-a", `{"patch":{"upstream":{"price_change":"auto"}}}`},
		{"/admin/v1/objects/settings/project", `{"patch":{"catalog":{"upstream":{"price_change":"auto"}}}}`},
	} {
		resp, body := srv.Do(t, "PATCH", c.path, c.patch, "Authorization", change, core.HeaderReason, "r", core.HeaderOnBehalf, "OPS-1")
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
	if s := spec(); at(s, "upstream", "price_change") != "ask" {
		t.Fatalf("a refused change-key write changed fake-a: %v", s)
	}

	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"upstream": {"price_change": null}}`, "--reason", "r")
	if s := spec(); s["upstream"] != nil || at(s, "catalog", "provider") != "demo-a" {
		t.Fatalf("after patching the last rule away: %v, want no upstream block and catalog.provider demo-a", s)
	}
}
