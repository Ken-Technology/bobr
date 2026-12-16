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

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cliAs runs the CLI with key as BOBR_KEY, and puts the admin key back after. A write, one that gives --reason,
// names who it is for with --on-behalf-of OPS-1, as a change key's write must.
func cliAs(t *testing.T, srv *servertest.Server, key string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = key
	defer func() { srv.Env["BOBR_KEY"] = admin }()
	if slices.Contains(args, "--reason") && !slices.Contains(args, "--on-behalf-of") {
		args = slices.Concat(args, []string{"--on-behalf-of", "OPS-1"})
	}
	return srv.CLI(t, args...)
}

// step5 sets up acceptance step 5 on the slice of task 02: support.private requires zdr, and the project-wide
// override eu-tenant requires region=eu for tenant t-eu. Model alt-1 (fake-a) is there for step 6.
func step5(t *testing.T) *privSlice {
	t.Helper()
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "model", "add", "alt-1", "--tier", "fake-a")
	s.srv.MustCLI(t, "op", "set", "support.private", "--privacy", "zdr", "--reason", "holds customer text")
	s.srv.MustCLI(t, "override", "add", "eu-tenant", "--tenant", "t-eu", "--privacy", "region=eu", "--reason", "EU customer")
	return s
}

// privacyCheckReport runs bobr privacy check --json with args and decodes the report.
func privacyCheckReport(t *testing.T, srv *servertest.Server, args ...string) (core.PrivacyReport, int) {
	t.Helper()
	stdout, stderr, code := srv.CLI(t, append([]string{"privacy", "check", "--json"}, args...)...)
	var rep core.PrivacyReport
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil || stderr != "" {
		t.Fatalf("privacy check --json: exit %d, %v\nstdout: %s\nstderr: %s", code, err, stdout, stderr)
	}
	return rep, code
}

func TestAcceptanceStep5(t *testing.T) {
	s := step5(t)
	resp, body := s.srv.Do(t, "GET", "/admin/v1/objects/override/eu-tenant", "")
	if spec, _ := at(decode(t, body), "spec").(map[string]any); resp.StatusCode != http.StatusOK || spec["operation"] != nil || spec["group"] != nil {
		t.Fatalf("the override: %d %s", resp.StatusCode, body)
	}

	resp, body = s.call(t, "support.private", "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr" {
		t.Fatalf("support.private for t1: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if row := onlyRow(t, s.srv, resp); row.Privacy != "zdr" || !row.PrivacyMet || row.Vendor != "fake-z" {
		t.Fatalf("t1's row: %+v", row)
	}
	resp, body = s.call(t, "support.private", "t-eu")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr, region=eu" {
		t.Fatalf("support.private for t-eu: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	seenA, seenR := len(s.a.Requests()), len(s.r.Requests())
	resp, body = s.call(t, "support.mixed", "t-eu", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "privacy_unmet" {
		t.Fatalf("support.mixed for t-eu: %d %s", resp.StatusCode, body)
	}
	if len(s.a.Requests()) != seenA || len(s.r.Requests()) != seenR {
		t.Fatal("a vendor got the refused call")
	}
}

func TestAcceptanceStep6(t *testing.T) {
	s := step5(t)
	change := tenancyKey(t, s.srv, "agent-1", core.RoleChange)
	_, body := s.srv.Do(t, "GET", "/admin/v1/changes?limit=1", "")
	var newest struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &newest); err != nil || len(newest.Changes) != 1 {
		t.Fatalf("the newest change: %v %s", err, body)
	}
	mark := newest.Changes[0].ID

	_, stderr, code := cliAs(t, s.srv, change, "op", "set", "support.private", "--privacy", "none", "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "error: forbidden") {
		t.Errorf("a change key loosens: exit %d, stderr %q", code, stderr)
	}
	if _, stderr, code = cliAs(t, s.srv, change, "op", "set", "support.mixed", "--privacy", "no-training", "--reason", "test"); code != 0 {
		t.Errorf("a change key tightens: exit %d, stderr %q", code, stderr)
	}
	_, stderr, code = s.srv.CLI(t, "op", "set", "support.private", "--model", "alt-1", "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "error: invalid") {
		t.Errorf("support.private to alt-1: exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{"support.private", "zdr", "alt-1", "fake-a", "operation support.private requires zdr; model alt-1 has no vendor that meets it: fake-a (zdr: not declared)"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal %q does not name %q", stderr, want)
		}
	}
	var op struct {
		Spec core.OperationSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(s.srv.MustCLI(t, "op", "show", "support.private", "--json")), &op); err != nil || op.Spec.Settings.Model != "private-1" {
		t.Errorf("support.private after the refusal: %+v %v", op.Spec.Settings, err)
	}
	if _, stderr, code = s.srv.CLI(t, "op", "set", "support.mixed", "--privacy", "none", "--reason", "cleanup"); code != 0 {
		t.Errorf("the admin clears support.mixed: exit %d, stderr %q", code, stderr)
	}

	// The audit holds the two writes that went through, and neither refused one.
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(s.srv.MustCLI(t, "audit", "list", "--kind", "operation", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	var since []string
	for _, c := range audit.Changes {
		if c.ID > mark {
			since = append(since, c.Name+" "+c.Reason)
		}
	}
	if !slices.Equal(since, []string{"support.mixed cleanup", "support.mixed test"}) {
		t.Errorf("operation changes since step 5: %q", since)
	}
	resp, body := s.srv.Do(t, "GET", "/admin/v1/changes?kind=operation&name=support.private", "")
	if err := json.Unmarshal(body, &audit); err != nil || resp.StatusCode != http.StatusOK || audit.Changes[0].ID > mark {
		t.Errorf("support.private has a change since step 5: %d %s", resp.StatusCode, body)
	}
}

func TestAcceptanceStep7(t *testing.T) {
	s := step5(t)
	rep, code := privacyCheckReport(t, s.srv)
	if code != 7 {
		t.Errorf("privacy check: exit %d, want 7", code)
	}
	if !slices.ContainsFunc(rep.Requirements, func(r core.PrivacyRequirement) bool {
		return r.Scope == "operation support.private" && r.Need == "zdr" && slices.Equal(r.MetBy, []string{"fake-z"})
	}) {
		t.Errorf("requirements: %+v", rep.Requirements)
	}
	if !slices.ContainsFunc(rep.Unmet, func(p core.PrivacyUnmetPair) bool {
		return p.Override == "eu-tenant" && p.Operation == "support.mixed" && p.Need == "region=eu" &&
			slices.Equal(p.Reasons, []string{"fake-a (region: none declared)", "fake-r (region: us is not in eu)"})
	}) {
		t.Errorf("unmet has no eu-tenant, support.mixed pair: %+v", rep.Unmet)
	}
	if slices.ContainsFunc(rep.Unmet, func(p core.PrivacyUnmetPair) bool { return p.Operation == "support.private" }) {
		t.Errorf("unmet names support.private, which fake-z meets: %+v", rep.Unmet)
	}

	// The human form, and the filters.
	stdout, _, code := s.srv.CLI(t, "privacy", "check", "--op", "support.mixed")
	want := "eu-tenant: support.mixed needs region=eu; no vendor meets it: fake-a (region: none declared); fake-r (region: us is not in eu)\n" +
		"0 requirements, 1 unmet\n"
	if code != 7 || stdout != want {
		t.Errorf("privacy check --op support.mixed: exit %d\n got %q\nwant %q", code, stdout, want)
	}
	if rep, code = privacyCheckReport(t, s.srv, "--tenant", "t-other"); code != 0 || len(rep.Unmet) != 0 || len(rep.Requirements) != 1 {
		t.Errorf("privacy check --tenant t-other: exit %d, %+v", code, rep)
	}

	s.srv.MustCLI(t, "delete", "override", "eu-tenant", "--reason", "test")
	if rep, code = privacyCheckReport(t, s.srv); code != 0 || len(rep.Unmet) != 0 || len(rep.Requirements) != 1 {
		t.Errorf("after the override is deleted: exit %d, %+v", code, rep)
	}
}

// An override that does not decode, as a rollback past a newer bobr leaves it, keeps its requirement: a call of its
// tenant that no vendor meets is still refused privacy_unmet with nothing sent, and bobr privacy check names the
// override under skipped and exits 7. When even its requirement cannot be read, the calls it reaches are refused
// unavailable, and the calls it does not reach run as before.
func TestPrivacyFailsClosedOnSkippedOverride(t *testing.T) {
	s := step5(t)
	ctx := context.Background()
	corrupt := func(update string) {
		t.Helper()
		if _, err := s.srv.Store.Pool().Exec(ctx, `UPDATE registry_objects SET spec = `+update+`
			WHERE project = 'demo' AND kind = 'override' AND name = 'eu-tenant'`); err != nil {
			t.Fatal(err)
		}
		if err := s.srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
			t.Fatal(err)
		}
	}
	corrupt(`spec || '{"field_from_a_newer_bobr":"x"}'`)

	seenA := len(s.a.Requests())
	resp, body := s.call(t, "support.reply", "t-eu")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "privacy_unmet" {
		t.Fatalf("support.reply for t-eu with eu-tenant skipped: %d %s", resp.StatusCode, body)
	}
	if len(s.a.Requests()) != seenA {
		t.Fatal("fake-a, which declares no region, got t-eu's call")
	}
	resp, body = s.call(t, "support.private", "t-eu")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr, region=eu" {
		t.Fatalf("support.private for t-eu with eu-tenant skipped: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp, body = s.call(t, "support.reply", "t1"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderPrivacy) != "" {
		t.Fatalf("support.reply for t1: %d %v %s", resp.StatusCode, resp.Header, body)
	}

	rep, code := privacyCheckReport(t, s.srv)
	if code != 7 || !slices.Equal(rep.Skipped, []string{"override eu-tenant"}) {
		t.Errorf("privacy check with eu-tenant skipped: exit %d, skipped %q", code, rep.Skipped)
	}
	stdout, _, code := s.srv.CLI(t, "privacy", "check", "--op", "support.private")
	want := "operation support.private: zdr, met by fake-z\n" +
		"override eu-tenant: stored in a form this server cannot read; its privacy requirement is not checked\n" +
		"1 requirements, 0 unmet, 1 skipped\n"
	if code != 7 || stdout != want {
		t.Errorf("privacy check --op support.private: exit %d\n got %q\nwant %q", code, stdout, want)
	}

	// A requirement with a field this binary does not know may require more: every call the override reaches is
	// refused, even one a vendor would meet.
	corrupt(`jsonb_set(spec, '{settings,privacy,from_a_newer_bobr}', 'true')`)
	seenZ := len(s.z.Requests())
	resp, body = s.call(t, "support.private", "t-eu")
	wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable",
		"privacy cannot be checked: override eu-tenant is stored in a form this server cannot read")
	if len(s.z.Requests()) != seenZ {
		t.Fatal("fake-z got the call whose requirement cannot be read")
	}
	if resp, body = s.call(t, "support.private", "t1"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" {
		t.Fatalf("support.private for t1, which eu-tenant does not reach: %d %s", resp.StatusCode, body)
	}
}

func TestPrivacyCheckRoute(t *testing.T) {
	s := step5(t)
	read := "Bearer " + tenancyKey(t, s.srv, "viewer-1", core.RoleRead)
	call := "Bearer " + tenancyKey(t, s.srv, "app-1", core.RoleCall)
	resp, body := s.srv.Do(t, "GET", "/admin/v1/privacy/check?operation=support.mixed", "", "Authorization", read)
	var rep core.PrivacyReport
	if err := json.Unmarshal(body, &rep); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("read key: %d %v %s", resp.StatusCode, err, body)
	}
	if len(rep.Requirements) != 0 || len(rep.Unmet) != 1 || rep.Unmet[0].Operation != "support.mixed" {
		t.Errorf("only support.mixed: %s", body)
	}
	resp, body = s.srv.Do(t, "GET", "/admin/v1/privacy/check?tenant=t-eu", "", "Authorization", read)
	if err := json.Unmarshal(body, &rep); err != nil || resp.StatusCode != http.StatusOK || len(rep.Requirements) != 1 || len(rep.Unmet) == 0 {
		t.Errorf("tenant t-eu: %d %s", resp.StatusCode, body)
	}
	// The call key is below read.
	resp, body = s.srv.Do(t, "GET", "/admin/v1/privacy/check", "", "Authorization", call)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	// A filter that is not plain text is refused.
	resp, body = s.srv.Do(t, "GET", "/admin/v1/privacy/check?operation=%01", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
}

func TestChangeKeyCannotLoosenOverMCP(t *testing.T) {
	s := step5(t)
	change := "Bearer " + tenancyKey(t, s.srv, "agent-1", core.RoleChange)
	status, out := mcpSend(t, s.srv, "tools/call", map[string]any{"name": "op_set",
		"arguments": map[string]any{"name": "support.private", "privacy": "none", "reason": "test", "on-behalf-of": "OPS-1"}}, "Authorization", change)
	res, _ := out["result"].(map[string]any)
	if status != http.StatusOK || res["isError"] != true || !strings.Contains(mcpText(res), `"forbidden"`) ||
		!strings.Contains(mcpText(res), "needs the admin role") {
		t.Errorf("op_set privacy none with a change key: %d %v", status, out)
	}
	// The API answers the same 403.
	resp, body := s.srv.Do(t, "PUT", "/admin/v1/objects/operation/support.private",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"private-1"}}}`, "Authorization", change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to operation support.private needs the admin role")

	status, out = mcpSend(t, s.srv, "tools/list", nil, "Authorization", change)
	tools, _ := at(out, "result", "tools").([]any)
	if status != http.StatusOK || !slices.ContainsFunc(tools, func(tool any) bool { return at(tool, "name") == "privacy_check" }) {
		t.Errorf("tools/list has no privacy_check: %d %v", status, out)
	}
	status, out = mcpSend(t, s.srv, "tools/call", map[string]any{"name": "privacy_check", "arguments": map[string]any{"op": "support.private"}},
		"Authorization", change)
	res, _ = out["result"].(map[string]any)
	var rep core.PrivacyReport
	if err := json.Unmarshal([]byte(mcpText(res)), &rep); status != http.StatusOK || res["isError"] == true || err != nil ||
		len(rep.Requirements) != 1 || rep.Requirements[0].Scope != "operation support.private" || len(rep.Unmet) != 0 {
		t.Errorf("privacy_check over MCP: %d %v", status, out)
	}
}

func TestRouteEntryClaimNeedsAdmin(t *testing.T) {
	s := step5(t)
	change := "Bearer " + tenancyKey(t, s.srv, "agent-1", core.RoleChange)
	spec := `{"spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1","privacy":{"zdr":"account","evidence":"test DPA"}}]}]}}`
	resp, body := s.srv.Do(t, "PUT", "/admin/v1/objects/model/claim-1", spec, "Authorization", change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to model claim-1 needs the admin role")
	// A plain model is a change key's to write.
	plain := `{"spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}}`
	if resp, body = s.srv.Do(t, "PUT", "/admin/v1/objects/model/plain-1", plain, "Authorization", change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("a change key's plain model: %d %s", resp.StatusCode, body)
	}
	if resp, body = s.srv.Do(t, "PUT", "/admin/v1/objects/model/claim-1", spec, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("the admin's model with a claim: %d %s", resp.StatusCode, body)
	}
	// Removing the claim needs admin too.
	resp, body = s.srv.Do(t, "PUT", "/admin/v1/objects/model/claim-1", plain, "Authorization", change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

func TestTenantKeysSettingNeedsChange(t *testing.T) {
	s := step5(t)
	change := tenancyKey(t, s.srv, "agent-1", core.RoleChange)
	call := tenancyKey(t, s.srv, "app-1", core.RoleCall)
	for _, mode := range []string{"required", "off", "use"} {
		if _, stderr, code := cliAs(t, s.srv, change, "op", "set", "support.private", "--tenant-keys", mode, "--reason", "test"); code != 0 {
			t.Errorf("--tenant-keys %s with a change key: exit %d, stderr %q", mode, code, stderr)
		}
	}
	if _, stderr, code := cliAs(t, s.srv, call, "op", "set", "support.private", "--tenant-keys", "off", "--reason", "test"); code != 5 ||
		!strings.Contains(stderr, "error: forbidden") {
		t.Errorf("--tenant-keys off with a call key: exit %d, stderr %q", code, stderr)
	}
}

// TestChangeKeyCannotLeaveGroupRequirement: an operation that moves out of a group that requires zdr, or is
// deleted, loses that requirement as surely as one that drops its own, so a change key gets 403 for both, over
// the CLI and through apply. The admin's same writes go through.
func TestChangeKeyCannotLeaveGroupRequirement(t *testing.T) {
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "set", "model", "private-1", "--patch", `{"capabilities":{"thinking_levels":["low","medium","high"]}}`, "--reason", "test")
	s.srv.MustCLI(t, "op", "set", "support.reply", "--model", "private-1", "--reason", "test")
	s.srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"privacy":{"zdr":true}}}`, "--reason", "test")
	s.srv.MustCLI(t, "group", "add", "misc", "--reason", "test")
	change := tenancyKey(t, s.srv, "agent-1", core.RoleChange)

	refused := "this change to operation support.mixed needs the admin role"
	_, stderr, code := cliAs(t, s.srv, change, "set", "operation", "support.mixed", "--patch", `{"group":"misc"}`, "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "error: forbidden") || !strings.Contains(stderr, refused) {
		t.Errorf("a change key moves support.mixed out of support: exit %d, stderr %q", code, stderr)
	}
	_, stderr, code = cliAs(t, s.srv, change, "delete", "operation", "support.mixed", "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "error: forbidden") || !strings.Contains(stderr, refused) {
		t.Errorf("a change key deletes support.mixed: exit %d, stderr %q", code, stderr)
	}
	apply := `[{"kind":"operation","name":"support.mixed","spec":{"group":"misc","type":"chat","settings":{"model":"mixed-1"}}}]`
	resp, body := s.srv.Do(t, "POST", "/admin/v1/apply", apply, "Authorization", "Bearer "+change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1",
		"Content-Type", "application/json")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", refused)

	// support.mixed still requires zdr: fake-r serves it with zdr on request.
	resp, body = s.call(t, "support.mixed", "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-r" || resp.Header.Get(core.HeaderPrivacy) != "zdr" {
		t.Fatalf("support.mixed after the refusals: %d %v %s", resp.StatusCode, resp.Header, body)
	}

	// Moving between groups that require the same is a change key's to do.
	s.srv.MustCLI(t, "set", "group", "misc", "--patch", `{"settings":{"privacy":{"zdr":true}}}`, "--reason", "test")
	if _, stderr, code = cliAs(t, s.srv, change, "set", "operation", "support.mixed", "--patch", `{"group":"misc"}`, "--reason", "test"); code != 0 {
		t.Errorf("a change key moves support.mixed to misc, which requires zdr too: exit %d, stderr %q", code, stderr)
	}

	// The admin's same writes go through: support.reply leaves support for misc, which no longer requires zdr,
	// and support.private, still in support, is deleted.
	s.srv.MustCLI(t, "set", "group", "misc", "--patch", `{"settings":{"privacy":null}}`, "--reason", "test")
	if _, stderr, code = s.srv.CLI(t, "set", "operation", "support.reply", "--patch", `{"group":"misc"}`, "--reason", "test"); code != 0 {
		t.Errorf("the admin moves support.reply out of support: exit %d, stderr %q", code, stderr)
	}
	if _, stderr, code = s.srv.CLI(t, "delete", "operation", "support.private", "--reason", "test"); code != 0 {
		t.Errorf("the admin deletes support.private: exit %d, stderr %q", code, stderr)
	}
}
