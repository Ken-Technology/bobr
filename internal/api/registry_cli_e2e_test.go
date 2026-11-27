// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// registryGet is one object as `bobr get <kind> <name> --json` prints it.
func registryGet(t *testing.T, srv *servertest.Server, kind, name string) core.Object {
	t.Helper()
	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", kind, name, "--json")), &obj); err != nil {
		t.Fatalf("get %s %s: %v", kind, name, err)
	}
	return obj
}

// registryChangeKey creates a key with the change role and returns it.
func registryChangeKey(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "agent-1", "--role", "change", "--json")), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v", err)
	}
	return created.Key
}

// TestRegistryCLI is L1: an object of any kind can be listed, read, changed, deleted and reverted from the CLI.
func TestRegistryCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	var objs []core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "list", "model", "--json")), &objs); err != nil ||
		!slices.ContainsFunc(objs, func(o core.Object) bool { return o.Name == "small-1" }) {
		t.Fatalf("list model --json: %v %+v", err, objs)
	}
	if out := srv.MustCLI(t, "list", "model"); !strings.HasPrefix(out, "NAME") || !strings.Contains(out, "\nsmall-1 ") {
		t.Errorf("list model:\n%s", out)
	}

	obj := registryGet(t, srv, "model", "small-1")
	var model core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &model); err != nil || len(model.Route) != 2 || model.Route[0].Vendors[0].Vendor != "fake-a" ||
		model.Route[1].Vendors[0].Vendor != "fake-b" || model.Price.Input != 1 {
		t.Fatalf("get model small-1: %v %s", err, obj.Spec)
	}
	if out := srv.MustCLI(t, "get", "model", "small-1"); !strings.HasPrefix(out, "model small-1, version 1, updated by ") {
		t.Errorf("get model small-1:\n%s", out)
	}

	// A patch merges into the spec; revert brings the old price back.
	if out := srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"price":{"input":2}}`, "--reason", "r"); !strings.HasPrefix(out, "model small-1 is now version 2 ") {
		t.Errorf("set model small-1: %q", out)
	}
	obj = registryGet(t, srv, "model", "small-1")
	if err := json.Unmarshal(obj.Spec, &model); err != nil || obj.Version != 2 || model.Price.Input != 2 || model.Price.Output != 2 || len(model.Route) != 2 {
		t.Fatalf("after set: version %d, spec %s", obj.Version, obj.Spec)
	}
	if c := mcpNewestChange(t, srv, core.KindModel, "small-1"); c.Reason != "r" {
		t.Errorf("the change row of set: %+v", c)
	}
	srv.MustCLI(t, "revert", "model", "small-1")
	obj = registryGet(t, srv, "model", "small-1")
	if err := json.Unmarshal(obj.Spec, &model); err != nil || obj.Version != 3 || model.Price.Input != 1 {
		t.Fatalf("after revert: version %d, spec %s", obj.Version, obj.Spec)
	}

	// A spec creates; delete removes, and with a stale expected version it answers conflict.
	srv.MustCLI(t, "set", "group", "billing", "--spec", `{}`, "--reason", "r")
	srv.MustCLI(t, "delete", "group", "billing", "--reason", "r")
	if _, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindGroup, "billing"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("group billing after delete: %v", err)
	}
	srv.MustCLI(t, "set", "group", "billing", "--spec", `{"owners":["team-a"]}`, "--expected-version", "0", "--reason", "r")
	if _, stderr, code := srv.CLI(t, "delete", "group", "billing", "--expected-version", "1", "--reason", "r"); code != 5 || !strings.Contains(stderr, "conflict") {
		t.Errorf("delete with a stale expected version: exit %d, stderr %q", code, stderr)
	}
	srv.MustCLI(t, "delete", "group", "billing", "--expected-version", "3", "--reason", "r")
	// A DELETE's expected_version must be a whole number, 0 or more.
	for _, v := range []string{"-1", "abc"} {
		resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/group/billing?expected_version="+v, "", core.HeaderReason, "r")
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
			t.Errorf("DELETE with expected_version=%s: %d %s, want 400 invalid", v, resp.StatusCode, body)
		}
	}

	// Usage errors send nothing.
	for _, line := range [][]string{
		{"get", "vendors", "fake-a"},
		{"set", "model", "small-1", "--patch", `[1]`, "--reason", "r"},
		{"set", "model", "small-1", "--patch", `{}`, "--spec", `{}`, "--reason", "r"},
		{"set", "model", "small-1", "--patch", `{}`},
	} {
		if _, _, code := srv.CLI(t, line...); code != 2 {
			t.Errorf("bobr %q: exit %d, want 2", line, code)
		}
	}

	// The change role's weight switch: two weighted variants in one patch.
	srv.Env["BOBR_KEY"] = registryChangeKey(t, srv)
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch",
		`{"variants":[{"name":"a","weight":90},{"name":"b","weight":10,"settings":{"max_tokens":256}}]}`, "--reason", "r", "--on-behalf-of", "OPS-1")
	srv.Env["BOBR_KEY"] = srv.AdminKey
	var op core.OperationSpec
	if err := json.Unmarshal(registryGet(t, srv, "operation", "support.reply").Spec, &op); err != nil || len(op.Variants) != 2 ||
		op.Variants[0].Weight != 90 || op.Variants[1].Weight != 10 || op.Variants[1].Settings.MaxTokens != 256 || op.Settings.Model != "small-1" {
		t.Fatalf("variants: %v %+v", err, op)
	}
}

// TestRegistryMCP is L1 over MCP: the generic tools are listed, and a set call writes the change the CLI writes.
func TestRegistryMCP(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	_, out := mcpSend(t, srv, "tools/list", nil)
	res, _ := out["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	var names []string
	for _, x := range tools {
		tool, _ := x.(map[string]any)
		name, _ := tool["name"].(string)
		names = append(names, name)
	}
	for _, want := range []string{"get", "list", "set", "delete", "revert", "member_set", "member_delete", "member_list", "calls_show"} {
		if !slices.Contains(names, want) {
			t.Errorf("tools/list has no %q: %q", want, names)
		}
	}

	const patch = `{"settings":{"max_tokens":256}}`
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", patch, "--reason", "shorter answers", "--on-behalf-of", "ticket-7")
	cliRow := mcpNewestChange(t, srv, core.KindOperation, "support.reply")
	srv.MustCLI(t, "revert", "operation", "support.reply")
	res = mcpTool(t, srv, "set", map[string]any{"kind": "operation", "name": "support.reply", "patch": patch,
		"reason": "shorter answers", "on-behalf-of": "ticket-7"})
	if res["isError"] == true {
		t.Fatalf("set over MCP: %s", mcpText(res))
	}
	mcpRow := mcpNewestChange(t, srv, core.KindOperation, "support.reply")
	if mcpRow.ID == cliRow.ID || mcpRow.Version != 4 {
		t.Fatalf("set over MCP wrote no new change: %+v", mcpRow)
	}
	mcpSameAudit(t, cliRow, mcpRow)
	var cliAfter, mcpAfter any
	_ = json.Unmarshal(cliRow.After, &cliAfter)
	_ = json.Unmarshal(mcpRow.After, &mcpAfter)
	if !reflect.DeepEqual(cliAfter, mcpAfter) {
		t.Errorf("the MCP set wrote %s, the CLI %s", mcpRow.After, cliRow.After)
	}

	res = mcpTool(t, srv, "get", map[string]any{"kind": "operation", "name": "support.reply"})
	if res["isError"] == true || !strings.Contains(mcpText(res), `"max_tokens": 256`) {
		t.Errorf("get over MCP: %v", res)
	}
	res = mcpTool(t, srv, "list", map[string]any{"kind": "vendors"})
	if res["isError"] != true || !strings.Contains(mcpText(res), "kind must be one of") {
		t.Errorf("list vendors over MCP: %v", res)
	}
}

// TestOpSetSensitiveAndVendors is L2: op set marks an operation sensitive, which needs the admin role, and
// sets or clears its vendor order.
func TestOpSetSensitiveAndVendors(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	opSpec := func() map[string]any {
		var spec map[string]any
		if err := json.Unmarshal(registryGet(t, srv, "operation", "support.reply").Spec, &spec); err != nil {
			t.Fatal(err)
		}
		return spec
	}

	srv.Env["BOBR_KEY"] = registryChangeKey(t, srv)
	stdout, _, code := srv.CLI(t, "op", "set", "support.reply", "--sensitive", "--reason", "r", "--on-behalf-of", "OPS-1", "--json")
	srv.Env["BOBR_KEY"] = srv.AdminKey
	if code != 5 || at(decode(t, []byte(stdout)), "error", "code") != "forbidden" {
		t.Errorf("op set --sensitive with a change key: exit %d, stdout %q", code, stdout)
	}
	if _, ok := opSpec()["sensitive"]; ok {
		t.Fatal("a refused op set --sensitive wrote it")
	}

	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive", "--reason", "r")
	if spec := opSpec(); spec["sensitive"] != true {
		t.Fatalf("after op set --sensitive: %v", spec)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive=false", "--reason", "r")
	if _, ok := opSpec()["sensitive"]; ok {
		t.Fatal("op set --sensitive=false left sensitive on")
	}

	srv.MustCLI(t, "op", "set", "support.reply", "--vendors", "fake-b,fake-a", "--reason", "r")
	settings, _ := opSpec()["settings"].(map[string]any)
	if got, _ := json.Marshal(settings["vendors"]); string(got) != `["fake-b","fake-a"]` || settings["model"] != "small-1" {
		t.Fatalf("after op set --vendors fake-b,fake-a: %v", settings)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--vendors", "", "--reason", "r")
	settings, _ = opSpec()["settings"].(map[string]any)
	if _, ok := settings["vendors"]; ok || settings["model"] != "small-1" {
		t.Fatalf("after op set --vendors '': %v", settings)
	}
}

// TestCallsShowCLI is L3: calls show prints one call's row, field by field.
func TestCallsShowCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || callID == "" {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}

	out := srv.MustCLI(t, "calls", "show", callID)
	for _, want := range []string{"id: " + callID + "\n", "vendor: fake-a\n", "operation: support.reply\n", "status: ok\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("calls show has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, ": \n") || strings.Contains(out, "error_message") {
		t.Errorf("calls show printed an empty field:\n%s", out)
	}
	if out = srv.MustCLI(t, "calls", "show", callID, "--json"); !strings.Contains(out, `"call_id": "`+callID+`"`) {
		t.Errorf("calls show --json:\n%s", out)
	}
}

// TestMemberCommandsOnAFreshProject is L4: settings/project reads as version 0 before its first write,
// and member set creates it, so a fresh install can let its first person sign in.
func TestMemberCommandsOnAFreshProject(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()

	obj := registryGet(t, srv, "settings", "project")
	if obj.Version != 0 || string(obj.Spec) != "{}" || obj.Kind != core.KindSettings || obj.Name != "project" {
		t.Fatalf("get settings on a fresh project: %+v", obj)
	}
	var fromDefault core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "--json")), &fromDefault); err != nil || fromDefault.Version != 0 || string(fromDefault.Spec) != "{}" {
		t.Fatalf("get settings --json: %v %+v", err, fromDefault)
	}
	if out := srv.MustCLI(t, "get", "settings"); out != "settings project, version 0: not stored (never written, or deleted)\n{}\n" {
		t.Errorf("get settings: %q", out)
	}
	// Other kinds still answer not_found.
	if _, stderr, code := srv.CLI(t, "get", "group", "nope"); code != 5 || !strings.Contains(stderr, "not_found") {
		t.Errorf("get group nope: exit %d, stderr %q", code, stderr)
	}

	srv.MustCLI(t, "member", "set", "a@example.com", "--role", "admin", "--reason", "first")
	stored, err := srv.Store.GetObject(ctx, srv.Project, core.KindSettings, "project")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(stored.Spec, &spec); err != nil || stored.Version != 1 || spec.Members["a@example.com"] != core.RoleAdmin {
		t.Fatalf("settings after member set: version %d, spec %s", stored.Version, stored.Spec)
	}
	if c := mcpNewestChange(t, srv, core.KindSettings, "project"); c.Reason != "first" || c.Version != 1 {
		t.Errorf("the change row of the first member: %+v", c)
	}

	srv.MustCLI(t, "member", "set", "@example.com", "--role", "read", "--reason", "r")
	if out := srv.MustCLI(t, "member", "list"); out != "WHO            ROLE\n@example.com   read\na@example.com  admin\n" {
		t.Errorf("member list: %q", out)
	}

	srv.MustCLI(t, "member", "delete", "a@example.com", "--reason", "r")
	stored, err = srv.Store.GetObject(ctx, srv.Project, core.KindSettings, "project")
	spec = core.SettingsSpec{}
	if err != nil || json.Unmarshal(stored.Spec, &spec) != nil || len(spec.Members) != 1 || spec.Members["@example.com"] != core.RoleRead {
		t.Fatalf("settings after member delete: %v %s", err, stored.Spec)
	}

	_, stderr, code := srv.CLI(t, "member", "set", "Bad", "--role", "admin", "--reason", "r")
	if code != 5 || !strings.Contains(stderr, "must be a lowercase email, or @ and a domain") {
		t.Errorf("member set Bad: exit %d, stderr %q", code, stderr)
	}

	// After a delete, settings reads as version 0 again, and member set writes it at the next version.
	srv.MustCLI(t, "delete", "settings", "--reason", "r")
	if obj := registryGet(t, srv, "settings", "project"); obj.Version != 0 || string(obj.Spec) != "{}" {
		t.Fatalf("get settings after delete: %+v", obj)
	}
	if out := srv.MustCLI(t, "get", "settings"); out != "settings project, version 0: not stored (never written, or deleted)\n{}\n" {
		t.Errorf("get settings after delete: %q", out)
	}
	srv.MustCLI(t, "member", "set", "b@example.com", "--role", "admin", "--reason", "again")
	stored, err = srv.Store.GetObject(ctx, srv.Project, core.KindSettings, "project")
	spec = core.SettingsSpec{}
	if err != nil || json.Unmarshal(stored.Spec, &spec) != nil || stored.Version != 5 || len(spec.Members) != 1 ||
		spec.Members["b@example.com"] != core.RoleAdmin {
		t.Fatalf("settings after delete and member set: %v, version %d, spec %s", err, stored.Version, stored.Spec)
	}
}
