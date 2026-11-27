// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// aoServer is a server with the slice, operation support.private (a copy of support.reply, max_tokens 512) and
// two keys made through POST /admin/v1/keys: change and admin.
type aoServer struct {
	*servertest.Server
	change, admin string
}

// aoKeys creates one key per role through POST /admin/v1/keys and returns them by role (rolesKeys of
// roles_test.go, for the two roles these tests act as).
func aoKeys(t *testing.T, srv *servertest.Server) map[core.Role4Key]string {
	t.Helper()
	keys := map[core.Role4Key]string{}
	for _, role := range []core.Role4Key{core.RoleChange, core.RoleAdmin} {
		resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"ao-`+string(role)+`","role":"`+string(role)+`"}`,
			core.HeaderReason, "test")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s key: %d %s", role, resp.StatusCode, body)
		}
		var out struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(body, &out); err != nil || !strings.HasPrefix(out.Key, core.KeyPrefix) {
			t.Fatalf("create %s key: %v %s", role, err, body)
		}
		keys[role] = out.Key
	}
	return keys
}

// aoStart boots bobr with the slice and support.private, and, when list is not nil, sets admin_only to list as an
// admin.
func aoStart(t *testing.T, list []string) *aoServer {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	keys := aoKeys(t, srv)
	s := &aoServer{Server: srv, change: keys[core.RoleChange], admin: keys[core.RoleAdmin]}
	s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.reply", nil))
	if list != nil {
		s.setAdminOnly(t, list)
	}
	return s
}

// setAdminOnly writes admin_only as the admin key: a PATCH of the settings object, or a PUT when the project has
// none yet.
func (s *aoServer) setAdminOnly(t *testing.T, list []string) {
	t.Helper()
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if resp, _ := s.as(t, s.admin, "GET", "/admin/v1/objects/settings/project", ""); resp.StatusCode == http.StatusNotFound {
		s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/settings/project", `{"spec":{"admin_only":`+string(b)+`}}`)
		return
	}
	s.status(t, s.admin, http.StatusOK, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"admin_only":`+string(b)+`}}`)
}

// as sends one request as key, with a reason.
func (s *aoServer) as(t *testing.T, key, method, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return s.Do(t, method, path, body, rolesAs(key, append([]string{core.HeaderReason, "test"}, header...)...)...)
}

// status sends one request as key and wants status back.
func (s *aoServer) status(t *testing.T, key string, want int, method, path, body string, header ...string) []byte {
	t.Helper()
	resp, got := s.as(t, key, method, path, body, header...)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, got, want)
	}
	return got
}

// refused sends one request as key and wants 403 forbidden whose message holds each of parts and names admin_only.
func (s *aoServer) refused(t *testing.T, key, method, path, body string, parts ...string) {
	t.Helper()
	resp, got := s.as(t, key, method, path, body)
	aoWantRefusal(t, resp, got, parts...)
}

// aoWantRefusal wants a 403 forbidden whose message holds each of parts and names admin_only.
func aoWantRefusal(t *testing.T, resp *http.Response, body []byte, parts ...string) {
	t.Helper()
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if resp.StatusCode != http.StatusForbidden || json.Unmarshal(body, &out) != nil || out.Error.Code != "forbidden" {
		t.Fatalf("status %d %s, want 403 forbidden", resp.StatusCode, body)
	}
	for _, p := range append(parts, "admin_only") {
		if !strings.Contains(out.Error.Message, p) {
			t.Fatalf("message %q, want it to hold %q", out.Error.Message, p)
		}
	}
}

// object reads one object as admin.
func (s *aoServer) object(t *testing.T, kind, name string) core.Object {
	t.Helper()
	var obj core.Object
	if err := json.Unmarshal(s.status(t, s.admin, http.StatusOK, "GET", "/admin/v1/objects/"+kind+"/"+name, ""), &obj); err != nil {
		t.Fatal(err)
	}
	return obj
}

// spec reads one object's spec as a map.
func (s *aoServer) spec(t *testing.T, kind, name string) map[string]any {
	t.Helper()
	var spec map[string]any
	if err := json.Unmarshal(s.object(t, kind, name).Spec, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

// specBody is a PUT body holding the spec of kind/name, edited by edit when it is not nil.
func (s *aoServer) specBody(t *testing.T, kind, name string, edit func(map[string]any)) string {
	t.Helper()
	spec := s.spec(t, kind, name)
	if edit != nil {
		edit(spec)
	}
	b, err := json.Marshal(map[string]any{"spec": spec})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// aoMaxTokens sets settings.max_tokens of a spec to n.
func aoMaxTokens(n int) func(map[string]any) {
	return func(spec map[string]any) {
		settings, _ := spec["settings"].(map[string]any)
		if settings == nil {
			settings = map[string]any{}
			spec["settings"] = settings
		}
		settings["max_tokens"] = n
	}
}

// aoInGroup sets settings.max_tokens to 256 and the group of an operation spec to group.
func aoInGroup(group string) func(map[string]any) {
	return func(spec map[string]any) {
		aoMaxTokens(256)(spec)
		spec["group"] = group
	}
}

// opMaxTokens is settings.max_tokens of operation name.
func (s *aoServer) opMaxTokens(t *testing.T, name string) any {
	t.Helper()
	settings, _ := s.spec(t, "operation", name)["settings"].(map[string]any)
	return settings["max_tokens"]
}

// changeIDs lists the ids of kind/name's change rows, newest first.
func (s *aoServer) changeIDs(t *testing.T, kind, name string) []int64 {
	t.Helper()
	var out struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(s.status(t, s.admin, http.StatusOK, "GET", "/admin/v1/changes?kind="+kind+"&name="+name, ""), &out); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, len(out.Changes))
	for _, c := range out.Changes {
		ids = append(ids, c.ID)
	}
	return ids
}

// overrideNames lists the project's override names.
func (s *aoServer) overrideNames(t *testing.T) []string {
	t.Helper()
	var objs []core.Object
	if err := json.Unmarshal(s.status(t, s.admin, http.StatusOK, "GET", "/admin/v1/objects/override", ""), &objs); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(objs))
	for _, o := range objs {
		names = append(names, o.Name)
	}
	return names
}

// The overrides of TestAdminOnlyLocksOverrides, each reaching support.private another way.
var aoOverrides = []struct{ name, spec string }{
	{"t9-private", `{"tenant":"t9","operation":"support.private","settings":{"max_tokens":256}}`},
	{"t9-all", `{"tenant":"t9","settings":{"max_tokens":256}}`},
	{"t9-group", `{"tenant":"t9","group":"support","settings":{"max_tokens":256}}`},
}

// A listed operation is locked for a change key on PUT, PATCH and DELETE, and a refused write writes nothing.
func TestAdminOnlyRefusesChangeKey(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	before := s.object(t, "operation", "support.private")
	changes := s.changeIDs(t, "operation", "support.private")
	want := "operation support.private is admin-only (project setting admin_only)"

	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.private", aoMaxTokens(256)), want)
	s.refused(t, s.change, "PATCH", "/admin/v1/objects/operation/support.private", `{"patch":{"settings":{"max_tokens":256}}}`, want)
	s.refused(t, s.change, "DELETE", "/admin/v1/objects/operation/support.private", "", want)
	// A write that also needs admin for another reason (the sensitive flag) gets the admin_only message: the
	// check runs first.
	s.refused(t, s.change, "PATCH", "/admin/v1/objects/operation/support.private", `{"patch":{"sensitive":true}}`, want)
	// A dry run is refused the same way.
	s.refused(t, s.change, "PATCH", "/admin/v1/objects/operation/support.private?dry_run=true",
		`{"patch":{"settings":{"max_tokens":256}}}`, want)

	after := s.object(t, "operation", "support.private")
	if after.Version != before.Version || s.opMaxTokens(t, "support.private") != 512.0 {
		t.Fatalf("support.private changed: version %d -> %d, spec %s", before.Version, after.Version, after.Spec)
	}
	if got := s.changeIDs(t, "operation", "support.private"); fmt.Sprint(got) != fmt.Sprint(changes) {
		t.Fatalf("change rows %v, want %v", got, changes)
	}
}

// An override that names the listed operation, names its group, or names neither is locked for a change key, and
// none is written. An override on another operation is not.
func TestAdminOnlyLocksOverrides(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	wants := map[string]string{
		"t9-private": "override t9-private reaches operation support.private, which is admin-only",
		"t9-all":     "override t9-all applies to every operation",
		"t9-group":   "override t9-group reaches group support, which holds admin-only operation support.private",
	}
	for _, o := range aoOverrides {
		s.refused(t, s.change, "PUT", "/admin/v1/objects/override/"+o.name, `{"spec":`+o.spec+`}`, wants[o.name])
	}
	if names := s.overrideNames(t); len(names) != 0 {
		t.Fatalf("overrides %v, want none", names)
	}
	for _, o := range aoOverrides {
		if ids := s.changeIDs(t, "override", o.name); len(ids) != 0 {
			t.Fatalf("override %s has change rows %v", o.name, ids)
		}
	}

	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/override/t9-other",
		`{"spec":{"tenant":"t9","operation":"support.reply","settings":{"max_tokens":256}}}`)
	if names := s.overrideNames(t); fmt.Sprint(names) != "[t9-other]" {
		t.Fatalf("overrides %v, want [t9-other]", names)
	}
	// Moving the allowed override onto the listed operation is locked too.
	s.refused(t, s.change, "PUT", "/admin/v1/objects/override/t9-other",
		`{"spec":{"tenant":"t9","operation":"support.private","settings":{"max_tokens":256}}}`, "support.private")
}

// An operation that is not listed keeps the change role.
func TestAdminOnlyLeavesOthersAlone(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.reply",
		s.specBody(t, "operation", "support.reply", aoMaxTokens(256)))
	if got := s.opMaxTokens(t, "support.reply"); got != 256.0 {
		t.Fatalf("support.reply max_tokens %v, want 256", got)
	}
	// A group that holds the listed operation is not itself locked.
	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/group/support",
		s.specBody(t, "group", "support", aoMaxTokens(256)))
}

// An admin skips the check, and clearing the setting unlocks the operation for a change key.
func TestAdminOnlyAdminSkips(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.private", aoMaxTokens(256)))
	s.status(t, s.admin, http.StatusOK, "PATCH", "/admin/v1/objects/operation/support.private", `{"patch":{"settings":{"max_tokens":300}}}`)
	for _, o := range aoOverrides {
		s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/override/"+o.name, `{"spec":`+o.spec+`}`)
	}
	// Delete and put back: t9-private names the operation, so it goes first.
	s.status(t, s.admin, http.StatusOK, "DELETE", "/admin/v1/objects/override/t9-private", "")
	s.status(t, s.admin, http.StatusOK, "DELETE", "/admin/v1/objects/operation/support.private", "")
	s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.reply", nil))

	s.status(t, s.admin, http.StatusOK, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"admin_only":null}}`)
	if _, ok := s.spec(t, "settings", "project")["admin_only"]; ok {
		t.Fatal("admin_only is still set")
	}
	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.private", aoMaxTokens(256)))
	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/override/t9-private", `{"spec":`+aoOverrides[0].spec+`}`)
}

// A listed group locks its operations, itself, and moving an operation into it.
func TestAdminOnlyListedGroup(t *testing.T) {
	s := aoStart(t, []string{"support"})
	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/support.reply",
		s.specBody(t, "operation", "support.reply", aoMaxTokens(256)),
		"operation support.reply is in group support, which is admin-only (project setting admin_only)")
	s.refused(t, s.change, "PUT", "/admin/v1/objects/group/support", s.specBody(t, "group", "support", aoMaxTokens(256)),
		"group support is admin-only (project setting admin_only)")
	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/side.op", s.specBody(t, "operation", "support.reply", aoInGroup("support")),
		"operation side.op is in group support")
	if resp, body := s.as(t, s.admin, "GET", "/admin/v1/objects/operation/side.op", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("side.op: %d %s, want 404", resp.StatusCode, body)
	}

	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/group/side", `{"spec":{}}`)
	s.status(t, s.change, http.StatusOK, "PUT", "/admin/v1/objects/operation/side.op", s.specBody(t, "operation", "support.reply", aoInGroup("side")))
	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/side.op", s.specBody(t, "operation", "side.op", aoInGroup("support")),
		"operation side.op is in group support")
	if g := s.spec(t, "operation", "side.op")["group"]; g != "side" {
		t.Fatalf("side.op is in group %v, want side", g)
	}
}

// A name that matches nothing is stored, and locks the operation before it exists.
func TestAdminOnlyNameMatchingNothing(t *testing.T) {
	s := aoStart(t, []string{"future.op"})
	if got := fmt.Sprint(s.spec(t, "settings", "project")["admin_only"]); got != "[future.op]" {
		t.Fatalf("admin_only %s, want [future.op]", got)
	}
	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/future.op", s.specBody(t, "operation", "support.reply", nil),
		"operation future.op is admin-only (project setting admin_only)")
	if resp, body := s.as(t, s.admin, "GET", "/admin/v1/objects/operation/future.op", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("future.op: %d %s, want 404", resp.StatusCode, body)
	}
}

// Both revert routes go through the check.
func TestAdminOnlyRevert(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	var out struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal(s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.private", aoMaxTokens(256))), &out); err != nil || out.Change.ID == 0 {
		t.Fatalf("admin put: %v %+v", err, out)
	}
	s.refused(t, s.change, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", out.Change.ID), "", "support.private")
	s.refused(t, s.change, "POST", "/admin/v1/objects/operation/support.private/revert", "", "support.private")
	if got := s.opMaxTokens(t, "support.private"); got != 256.0 {
		t.Fatalf("support.private max_tokens %v, want 256", got)
	}
}

// Apply refuses a file that touches a locked operation, dry run or not, and writes nothing.
func TestAdminOnlyApply(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	doc := func(name string, edit func(map[string]any)) string {
		spec := s.spec(t, "operation", name)
		edit(spec)
		b, err := json.Marshal([]map[string]any{{"kind": "operation", "name": name, "spec": spec}})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	locked := doc("support.private", aoMaxTokens(256))
	version := s.object(t, "operation", "support.private").Version

	for _, path := range []string{"/admin/v1/apply", "/admin/v1/apply?dry_run=true"} {
		s.refused(t, s.change, "POST", path, locked, "operation support.private is admin-only (project setting admin_only)")
	}
	if v := s.object(t, "operation", "support.private").Version; v != version || s.opMaxTokens(t, "support.private") != 512.0 {
		t.Fatalf("support.private changed: version %d, want %d", v, version)
	}
	// A file that adds an override reaching the locked operation is refused too.
	s.refused(t, s.change, "POST", "/admin/v1/apply",
		`[{"kind":"override","name":"t9-all","spec":{"tenant":"t9","settings":{"max_tokens":256}}}]`, "override t9-all")
	if names := s.overrideNames(t); len(names) != 0 {
		t.Fatalf("overrides %v, want none", names)
	}

	s.status(t, s.change, http.StatusOK, "POST", "/admin/v1/apply", doc("support.reply", aoMaxTokens(256)))
	if got := s.opMaxTokens(t, "support.reply"); got != 256.0 {
		t.Fatalf("support.reply max_tokens %v, want 256", got)
	}
	s.status(t, s.admin, http.StatusOK, "POST", "/admin/v1/apply", locked)
	if got := s.opMaxTokens(t, "support.private"); got != 256.0 {
		t.Fatalf("support.private max_tokens %v, want 256", got)
	}
}

// The setting is checked on write, and only an admin writes it.
func TestAdminOnlySettingChecked(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	wantInvalid := func(patch string, parts ...string) {
		t.Helper()
		resp, body := s.as(t, s.admin, "PATCH", "/admin/v1/objects/settings/project", `{"patch":`+patch+`}`)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"invalid"`) {
			t.Fatalf("patch %.60s: %d %s, want 400 invalid", patch, resp.StatusCode, body)
		}
		for _, p := range parts {
			if !strings.Contains(string(body), p) {
				t.Fatalf("patch %.60s: %s, want it to hold %q", patch, body, p)
			}
		}
	}
	wantInvalid(`{"admin_only":["Bad Name"]}`, "admin_only[0]", "Bad Name")
	names := make([]string, core.MaxAdminOnly+1)
	for i := range names {
		names[i] = fmt.Sprintf("op-%d", i)
	}
	b, err := json.Marshal(map[string]any{"admin_only": names})
	if err != nil {
		t.Fatal(err)
	}
	wantInvalid(string(b), "admin_only", "200")
	if got := fmt.Sprint(s.spec(t, "settings", "project")["admin_only"]); got != "[support.private]" {
		t.Fatalf("admin_only %s, want [support.private]", got)
	}

	resp, body := s.as(t, s.change, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"admin_only":null}}`)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"forbidden"`) {
		t.Fatalf("change key patch of the settings: %d %s, want 403 forbidden", resp.StatusCode, body)
	}
}

// The generic set command writes the setting, and a change key's set of a locked operation exits 5.
func TestAdminOnlyCLI(t *testing.T) {
	s := aoStart(t, nil)
	s.MustCLI(t, "set", "settings", "project", "--patch", `{"admin_only":["support.private"]}`, "--reason", "test")
	s.Env["BOBR_KEY"] = s.change
	_, stderr, code := s.CLI(t, "set", "operation", "support.private", "--patch", `{"settings":{"max_tokens":256}}`, "--reason", "test", "--on-behalf-of", "OPS-1")
	if code != cli.ExitAPI || !strings.Contains(stderr, "forbidden") || !strings.Contains(stderr, "admin_only") {
		t.Fatalf("exit %d, stderr %q; want %d with forbidden and admin_only", code, stderr, cli.ExitAPI)
	}
	if got := s.opMaxTokens(t, "support.private"); got != 512.0 {
		t.Fatalf("support.private max_tokens %v, want 512", got)
	}
}

// While the settings object does not decode, the list cannot be read, so the lock fails closed: a change key's write
// to an operation, a group or an override is refused on the object routes and apply, and writes nothing. An admin
// still writes.
func TestAdminOnlySettingsDoNotDecode(t *testing.T) {
	s := aoStart(t, []string{"support.private"})
	refsCorrupt(t, s.Server, core.KindSettings, "project")
	if err := s.Parts.Registry.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	const cannot = " cannot be checked: the project settings do not decode (project setting admin_only)"
	override := `{"tenant":"t9","operation":"support.private","settings":{"max_tokens":256}}`

	s.refused(t, s.change, "PUT", "/admin/v1/objects/override/ao-after", `{"spec":`+override+`}`, "override ao-after"+cannot)
	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.private", aoMaxTokens(256)), "operation support.private"+cannot)
	// support.reply may not be listed, but the list cannot be read.
	s.refused(t, s.change, "PUT", "/admin/v1/objects/operation/support.reply",
		s.specBody(t, "operation", "support.reply", aoMaxTokens(256)), "operation support.reply"+cannot)
	s.refused(t, s.change, "PUT", "/admin/v1/objects/group/support", s.specBody(t, "group", "support", aoMaxTokens(256)),
		"group support"+cannot)
	s.refused(t, s.change, "POST", "/admin/v1/apply",
		`[{"kind":"override","name":"ao-after","spec":`+override+`}]`, "override ao-after"+cannot)

	if names := s.overrideNames(t); len(names) != 0 {
		t.Fatalf("overrides %v, want none", names)
	}
	for _, op := range []string{"support.private", "support.reply"} {
		if got := s.opMaxTokens(t, op); got != 512.0 {
			t.Fatalf("%s max_tokens %v, want 512", op, got)
		}
	}
	s.status(t, s.admin, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.private",
		s.specBody(t, "operation", "support.private", aoMaxTokens(256)))
}
