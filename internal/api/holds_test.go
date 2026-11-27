// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// quotaReply is OpenAI's answer for an account with no money: 429 insufficient_quota, which bobr reads as billing.
var quotaReply = fakevendor.Reply{Status: 429, Body: `{"error":{"message":"quota","code":"insufficient_quota"}}`}

// holdSlice starts a server with the slice: small-1 routed [fake-a] then [fake-b], both with keys.
func holdSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	b.Key = "sk-fake-b"
	var model struct {
		Spec core.ModelSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "model", "small-1", "--json")), &model); err != nil {
		t.Fatal(err)
	}
	if r := model.Spec.Route; len(r) != 2 || len(r[0].Vendors) != 1 || r[0].Vendors[0].Vendor != "fake-a" ||
		len(r[1].Vendors) != 1 || r[1].Vendors[0].Vendor != "fake-b" {
		t.Fatalf("small-1's route = %+v, want [fake-a] then [fake-b]", r)
	}
	return srv, a, b
}

func holdCall(t *testing.T, srv *servertest.Server) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
}

// waitHolds polls the store's holds for up to 2 seconds, until ok accepts them, and returns the last read.
func waitHolds(t *testing.T, srv *servertest.Server, ok func([]core.VendorHold) bool) []core.VendorHold {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		hs, err := srv.Store.Holds(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if ok(hs) || time.Now().After(deadline) {
			return hs
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestBillingHoldEndToEnd(t *testing.T) {
	srv, a, _ := holdSlice(t)
	a.Script(quotaReply)

	resp, body := holdCall(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("the first call: %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	srv.Settle(t)
	rows := callRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrBilling || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
		t.Fatalf("the first call's rows = %+v, want fake-a billing then fake-b ok", rows)
	}
	holds := waitHolds(t, srv, func(hs []core.VendorHold) bool { return len(hs) == 1 })
	if len(holds) != 1 {
		t.Fatalf("Holds = %+v, want fake-a's", holds)
	}
	h := holds[0]
	if left := time.Until(h.HeldUntil); h.Project != "demo" || h.Vendor != "fake-a" || h.KeyID != "" || h.Reason != "billing" ||
		left < 9*time.Minute || left > 11*time.Minute {
		t.Errorf("hold = %+v, want fake-a's operator key, reason billing, 9 to 11 minutes left", h)
	}

	for call := 2; call <= 4; call++ {
		resp, body := holdCall(t, srv)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
			t.Fatalf("call %d: %d vendor %q: %s", call, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
	}
	if n := len(a.Requests()); n != 1 {
		t.Fatalf("fake-a got %d requests while held, want 1", n)
	}

	srv.MustCLI(t, "capacity", "release", "--vendor", "fake-a", "--reason", "topped up")
	var changes struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "hold", "--json")), &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes.Changes) != 1 || changes.Changes[0].Kind != core.KindHold || changes.Changes[0].Name != "fake-a" ||
		changes.Changes[0].Reason != "topped up" || changes.Changes[0].Actor == "" {
		t.Fatalf("hold changes = %+v, want the release", changes.Changes)
	}

	resp, body = holdCall(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("the call after the release: %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if n := len(a.Requests()); n != 2 {
		t.Errorf("fake-a got %d requests, want 2", n)
	}
	if hs := waitHolds(t, srv, func(hs []core.VendorHold) bool { return len(hs) == 0 }); len(hs) != 0 {
		t.Errorf("after the release, Holds = %+v", hs)
	}
}

func TestEveryVendorHeldAnswers502(t *testing.T) {
	srv, a, _ := holdSlice(t)
	var model struct {
		Spec core.ModelSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "model", "small-1", "--json")), &model); err != nil {
		t.Fatal(err)
	}
	route, err := json.Marshal(map[string]any{"route": model.Spec.Route[:1]})
	if err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "set", "model", "small-1", "--patch", string(route), "--reason", "fake-a only")
	a.Script(quotaReply)

	for call := 1; call <= 2; call++ {
		resp, body := holdCall(t, srv)
		var out struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusBadGateway || out.Error.Code != "billing" {
			t.Fatalf("call %d: %d %s, want 502 billing", call, resp.StatusCode, body)
		}
		if call == 1 {
			waitHolds(t, srv, func(hs []core.VendorHold) bool { return len(hs) == 1 })
			continue
		}
		srv.Settle(t)
		if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrBilling {
			t.Errorf("call 2 rows = %+v, want one fake-a billing row", rows)
		}
	}
	if n := len(a.Requests()); n != 1 {
		t.Errorf("fake-a got %d requests, want 1", n)
	}
}

func TestReleaseHoldRoute(t *testing.T) {
	srv, _, _ := holdSlice(t)
	ctx := context.Background()
	if err := srv.Store.SetHold(ctx, core.VendorHold{Project: "demo", Vendor: "fake-a", Reason: "billing", HeldUntil: time.Now().Add(10 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	held := func() bool {
		t.Helper()
		hs, err := srv.Store.Holds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(hs) == 1
	}

	out := srv.MustCLI(t, "capacity", "release", "--vendor", "fake-a", "--reason", "topped up", "--dry-run")
	if !strings.Contains(out, "dry run: would release the hold on vendor fake-a") || !held() {
		t.Fatalf("a dry run printed %q, or the hold is gone", out)
	}
	out = srv.MustCLI(t, "capacity", "release", "--vendor", "fake-a", "--reason", "topped up", "--dry-run", "--json")
	var dry struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal([]byte(out), &dry); err != nil || dry.Change.ID != 0 || dry.Change.Kind != core.KindHold || dry.Change.Name != "fake-a" {
		t.Fatalf("a dry run answered %s (%v), want the change with id 0", out, err)
	}

	changeKey := tenancyKey(t, srv, "agent", core.RoleChange)
	asChange := func(args ...string) (string, int) {
		t.Helper()
		admin := srv.Env["BOBR_KEY"]
		srv.Env["BOBR_KEY"] = changeKey
		defer func() { srv.Env["BOBR_KEY"] = admin }()
		out, _, code := srv.CLI(t, args...)
		return out, code
	}
	if out, code := asChange("capacity", "release", "--vendor", "fake-a", "--reason", "topped up", "--json"); code != 5 || !strings.Contains(out, `"forbidden"`) || !held() {
		t.Errorf("a change key's release: exit %d %s, want 5 forbidden and the hold kept", code, out)
	}
	if out, _, code := srv.CLI(t, "capacity", "release", "--vendor", "fake-a", "--key-id", "k1", "--reason", "topped up", "--json"); code != 5 || !strings.Contains(out, `"not_found"`) {
		t.Errorf("releasing a key that is not held: exit %d %s, want 5 not_found", code, out)
	}
	if _, errOut, code := srv.CLI(t, "capacity", "release", "--reason", "topped up"); code != 2 || !strings.Contains(errOut, "vendor") {
		t.Errorf("a release with no vendor: exit %d %s, want the usage error", code, errOut)
	}

	// The tool exists, so the refusal below is the change key's role, not a missing tool.
	_, list := mcpSend(t, srv, "tools/list", nil, "Authorization", "Bearer "+changeKey)
	tools, _ := at(list, "result", "tools").([]any)
	if !slices.ContainsFunc(tools, func(x any) bool { return at(x, "name") == "capacity_release" }) {
		t.Errorf("tools/list has no capacity_release: %v", list)
	}
	status, res := mcpSend(t, srv, "tools/call", map[string]any{"name": "capacity_release",
		"arguments": map[string]any{"vendor": "fake-a", "reason": "topped up"}}, "Authorization", "Bearer "+changeKey)
	if status == http.StatusOK && at(res, "result", "isError") != true {
		t.Errorf("a change key's capacity_release tool: %d %v, want it refused", status, res)
	}
	if !held() {
		t.Error("a refused tool call released the hold")
	}

	// The admin's release ends it, with the change it answers.
	resp, body := srv.Do(t, "POST", "/admin/v1/capacity/release", `{"vendor":"fake-a"}`, core.HeaderReason, "topped up")
	var done struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &done); err != nil || resp.StatusCode != http.StatusOK || done.Change.ID == 0 || done.Change.Kind != core.KindHold {
		t.Fatalf("release: %d %s", resp.StatusCode, body)
	}
	if held() {
		t.Error("the release left the hold")
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/capacity/release", `{}`, core.HeaderReason, "topped up")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	// A key id that cannot be a hold's (too long, a comma, a control character), and a vendor name too long
	// to be one, are refused before the store.
	for _, b := range []string{
		`{"vendor":"fake-a","key_id":"` + strings.Repeat("k", 129) + `"}`,
		`{"vendor":"fake-a","key_id":"k1,k2"}`,
		`{"vendor":"fake-a","key_id":"k1\u0007"}`,
		`{"vendor":"` + strings.Repeat("v", 129) + `"}`,
	} {
		resp, body = srv.Do(t, "POST", "/admin/v1/capacity/release", b, core.HeaderReason, "topped up")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}
}
