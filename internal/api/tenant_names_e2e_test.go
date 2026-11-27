// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestOverrideRefusesUntrimmedTenant: a call trims X-Bobr-Tenant and X-Bobr-Entity, so an override whose tenant or
// entity has a space at either end would never apply: a privacy override on "t-eu " would never narrow t-eu's calls.
// The write is refused, dry run or not, and nothing is stored.
func TestOverrideRefusesUntrimmedTenant(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for _, field := range []string{"tenant", "entity"} {
		for _, value := range []string{" t-eu", "t-eu ", "t-eu\t", "t-eu "} {
			spec, _ := json.Marshal(map[string]any{field: value, "settings": map[string]any{"privacy": map[string]any{"regions": []string{"eu"}}}})
			for _, dry := range []string{"", "?dry_run=true"} {
				resp, body := srv.Do(t, "PUT", "/admin/v1/objects/override/spaced"+dry, `{"spec":`+string(spec)+`}`, core.HeaderReason, "test")
				wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
				want := field + ": must be at most 256 bytes of plain text, with no space at either end"
				if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, want) {
					t.Errorf("%s %q%s: message %q, want it to hold %q", field, value, dry, msg, want)
				}
			}
		}
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/objects/override/spaced", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("the override was stored: %d %s", resp.StatusCode, body)
	}
}

// TestRemoveTakesUntrimmedTenant: revoking a tenant key and deleting a pick still take a tenant with a space at
// either end, so one stored before the rule can be removed. Nothing is stored for " acme" here, so each answers
// 404, not 400.
func TestRemoveTakesUntrimmedTenant(t *testing.T) {
	srv, _ := tkStart(t)
	resp, body := tkDo(t, srv, "DELETE", tkPath(" acme", "fake-a"), "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "this tenant has no live key for fake-a")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.reply&tenant=%20acme", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "there is no stored pick for this scope")
}
