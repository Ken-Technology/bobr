// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// abVendors is twoVendors plus the operation support.ab: model small-1 on its variant default (weight 100),
// small-2 on its variant cand (weight 0, so never drawn).
func abVendors(t *testing.T, tweaks ...func(*api.Parts)) (srv *servertest.Server, a, c *fakevendor.Vendor) {
	t.Helper()
	srv, a, c = twoVendors(t, tweaks...)
	put(t, srv, "operation", "support.ab", `{"group":"support","type":"chat","settings":{"model":"small-1"},
		"variants":[{"name":"default","weight":100},{"name":"cand","weight":0,"settings":{"model":"small-2"}}]}`)
	return srv, a, c
}

// abBody is a native call to support.ab with the top-level fields in more, a JSON fragment such as `,"run":"r1"`.
func abBody(more string) string { return nativeBody("support.ab", more, "") }

func TestNamedVariantRuns(t *testing.T) {
	srv, _, _ := abVendors(t)

	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.ab", core.HeaderVariant, "cand")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVariant) != "cand" || resp.Header.Get(core.HeaderModel) != "small-2" {
		t.Fatalf("named variant: %d %s, headers %v", resp.StatusCode, body, resp.Header)
	}
	if row := oneRow(t, srv, resp); row.Variant != "cand" || !row.VariantForced || row.Model != "small-2" {
		t.Fatalf("named variant row = %+v", row)
	}

	resp, body = chat(t, srv, sayHi, core.HeaderOperation, "support.ab")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVariant) != "default" || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("drawn variant: %d %s, headers %v", resp.StatusCode, body, resp.Header)
	}
	if row := oneRow(t, srv, resp); row.Variant != "default" || row.VariantForced {
		t.Fatalf("drawn variant row = %+v", row)
	}
}

func TestUnknownVariantIs404(t *testing.T) {
	srv, a, c := abVendors(t)

	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.ab", core.HeaderVariant, "nope")
	wantOpenAIError(t, resp, body, 404, "not_found", "operation support.ab has no variant nope")
	// The row keeps the name the caller sent, so a typo in an eval config shows in the ledger.
	if row := oneRow(t, srv, resp); row.Status != "refused" || !row.VariantForced || row.Variant != "nope" || row.Operation != "support.ab" {
		t.Fatalf("row = %+v", row)
	}
	if n := len(a.Requests()) + len(c.Requests()); n != 0 {
		t.Fatalf("the vendors got %d requests, want none", n)
	}

	resp, body = chat(t, srv, sayHi, core.HeaderOperation, "support.ab", core.HeaderVariant, strings.Repeat("v", 257))
	wantOpenAIError(t, resp, body, 400, "invalid", core.HeaderVariant+" must be at most 256 bytes of valid UTF-8, with no control characters")
}

func TestNativeVariantAndRun(t *testing.T) {
	srv, _, _ := abVendors(t)

	resp, body := srv.Do(t, "POST", "/v1/calls", abBody(`,"variant":"cand","run":"r1"`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	if v := decode(t, body); v["variant"] != "cand" || v["model"] != "small-2" {
		t.Fatalf("answer = %s", body)
	}
	if row := oneRow(t, srv, resp); row.Run != "r1" || !row.VariantForced || row.Variant != "cand" {
		t.Fatalf("row = %+v", row)
	}

	// The same value in the body and the header is fine; different values are refused.
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"variant":"cand"`), core.HeaderVariant, "cand")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("same variant twice: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"variant":"cand"`), core.HeaderVariant, "default")
	wantError(t, resp, body, 400, "invalid", "variant is set in the body and in X-Bobr-Variant with different values")
	if row := oneRow(t, srv, resp); row.Status != "refused" {
		t.Fatalf("row = %+v", row)
	}
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"run":"r1"`), core.HeaderRun, "r2")
	wantError(t, resp, body, 400, "invalid", "run is set in the body and in X-Bobr-Run with different values")

	// The header alone names the variant on the native route too.
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(""), core.HeaderVariant, "v9")
	wantError(t, resp, body, 404, "not_found", "operation support.ab has no variant v9")
}

func TestNativeSettings(t *testing.T) {
	srv, _, _ := abVendors(t)

	resp, body := srv.Do(t, "POST", "/v1/calls", abBody(`,"settings":{"model":"small-2"}`))
	wantError(t, resp, body, 400, "invalid", "settings need a run tag")
	if row := oneRow(t, srv, resp); row.Status != "refused" {
		t.Fatalf("row = %+v", row)
	}

	callKey, _ := rolesNewKey(t, srv, "app", core.RoleCall)
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"run":"r1","settings":{"model":"small-2"}`), rolesAs(callKey)...)
	wantError(t, resp, body, 403, "forbidden", "settings need a key with role change or admin")

	changeKey, _ := rolesNewKey(t, srv, "evals", core.RoleChange)
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"run":"r1","settings":{"model":"small-2"}`), rolesAs(changeKey)...)
	if resp.StatusCode != http.StatusOK || decode(t, body)["model"] != "small-2" {
		t.Fatalf("with settings: %d %s", resp.StatusCode, body)
	}
	with := oneRow(t, srv, resp)
	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"run":"r1"`), rolesAs(changeKey)...)
	if resp.StatusCode != http.StatusOK || decode(t, body)["model"] != "small-1" {
		t.Fatalf("without settings: %d %s", resp.StatusCode, body)
	}
	without := oneRow(t, srv, resp)
	if with.ConfigHash == "" || with.ConfigHash == without.ConfigHash || with.Model != "small-2" || with.Run != "r1" {
		t.Fatalf("with settings %+v, without %+v", with, without)
	}

	resp, body = srv.Do(t, "POST", "/v1/calls", abBody(`,"run":"r1","settings":{"max_tokens":-1}`), rolesAs(changeKey)...)
	wantError(t, resp, body, 400, "invalid", "settings.max_tokens: must be >= 0")
}

func TestTaggedCallRegistersNothing(t *testing.T) {
	srv, _, _ := abVendors(t)

	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "brand.new", core.HeaderRun, "r1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tagged call: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/operation/brand.new", "")
	wantError(t, resp, body, 404, "not_found", "")

	// The same call without a run tag registers the operation.
	resp, body = chat(t, srv, sayHi, core.HeaderOperation, "brand.other")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("untagged call: %d %s", resp.StatusCode, body)
	}
	if resp, body = srv.Do(t, "GET", "/admin/v1/objects/operation/brand.other", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("untagged call did not register: %d %s", resp.StatusCode, body)
	}
}

func TestResolveFallbackRoute(t *testing.T) {
	srv, _, _ := abVendors(t)

	for n := range 20 {
		resp, body := resolveGet(t, srv, fmt.Sprintf("operation=support.ab&fallback=true&unit=u%d", n))
		if res := resolveConfig(t, resp, body); res.Variant != "default" || res.ModelName != "small-1" {
			t.Fatalf("fallback for u%d: %+v", n, res)
		}
	}
	resp, body := resolveGet(t, srv, "operation=support.ab&variant=cand")
	if res := resolveConfig(t, resp, body); res.Variant != "cand" || res.ModelName != "small-2" {
		t.Fatalf("variant cand: %+v", res)
	}
	resp, body = resolveGet(t, srv, "operation=support.ab&fallback=false")
	if res := resolveConfig(t, resp, body); res.Variant != "default" {
		t.Fatalf("fallback=false: %+v", res)
	}
	resp, body = resolveGet(t, srv, "operation=support.ab&variant=v9")
	wantError(t, resp, body, 404, "not_found", "operation support.ab has no variant v9")
	resp, body = resolveGet(t, srv, "operation=support.ab&variant=cand&fallback=true")
	wantError(t, resp, body, 400, "invalid", "fallback does not go with a named variant")
	resp, body = resolveGet(t, srv, "operation=support.ab&fallback=maybe")
	wantError(t, resp, body, 400, "invalid", "fallback must be true or false")
	resp, body = resolveGet(t, srv, "model=small-1&variant=cand")
	wantError(t, resp, body, 400, "invalid", "name the operation to name a variant")
}

func TestNativeAttempts(t *testing.T) {
	srv, a, _ := twoVendors(t, func(p *api.Parts) { p.Router = walkRouter{}; p.Thinking = capsThinking{} })
	native := `{"operation":"support.two","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}}`

	a.Script(fakevendor.Reply{Status: 429, RetryAfter: "9"})
	resp, body := srv.Do(t, "POST", "/v1/calls", native)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Attempts []map[string]any `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Attempts) != 2 {
		t.Fatalf("attempts = %s", body)
	}
	first, second := out.Attempts[0], out.Attempts[1]
	if first["attempt"] != 1.0 || first["vendor"] != "fake-a" || first["vendor_model"] != "a-small" || first["tier"] != 0.0 ||
		first["status"] != "error" || first["error_kind"] != "rate_limit" || first["http_status"] != 429.0 ||
		first["fell_back"] != false || first["cost_source"] != "none" || first["cost_usd"] != 0.0 {
		t.Fatalf("attempt 1 = %v", first)
	}
	if second["attempt"] != 2.0 || second["vendor"] != "fake-c" || second["vendor_model"] != "c-small" || second["tier"] != 1.0 ||
		second["status"] != "ok" || hasKey(second, "error_kind") || second["fell_back"] != true ||
		second["cost_usd"] != 0.000022 || second["cost_source"] != "price_table" {
		t.Fatalf("attempt 2 = %v", second)
	}
	for i, att := range out.Attempts {
		u, ok := att["usage"].(map[string]any)
		if !ok || hasKey(u, "raw") || !hasKey(att, "latency_ms") {
			t.Fatalf("attempt %d = %v", i+1, att)
		}
	}
	if u := second["usage"].(map[string]any); u["input_tokens"] != 12.0 || u["output_tokens"] != 5.0 {
		t.Fatalf("attempt 2 usage = %v", u)
	}

	resp, body = srv.Do(t, "POST", "/v1/calls", native)
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK || len(out.Attempts) != 1 ||
		out.Attempts[0]["vendor"] != "fake-a" || out.Attempts[0]["status"] != "ok" || out.Attempts[0]["fell_back"] != false {
		t.Fatalf("one attempt: %d %s", resp.StatusCode, body)
	}
}
