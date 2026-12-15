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
