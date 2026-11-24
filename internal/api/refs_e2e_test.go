// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// refsSlice is a server with the acceptance slice registered: fake-a, fake-b, small-1, support, support.reply.
func refsSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv
}

// refsChat makes one chat call to support.reply with key and returns its status and body.
func refsChat(t *testing.T, srv *servertest.Server, key string) (int, []byte) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`,
		"Authorization", "Bearer "+key, core.HeaderOperation, "support.reply")
	return resp.StatusCode, body
}

// refsLastChange is the id of the project's newest change, read through GET /admin/v1/changes.
func refsLastChange(t *testing.T, srv *servertest.Server) float64 {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?limit=1", "")
	changes, _ := at(decode(t, body), "changes").([]any)
	if resp.StatusCode != http.StatusOK || len(changes) != 1 {
		t.Fatalf("changes: %d %s", resp.StatusCode, body)
	}
	id, _ := at(changes[0], "id").(float64)
	return id
}

// refsCorrupt gives a stored object a field this binary does not know, as a rollback past a newer version leaves it.
func refsCorrupt(t *testing.T, srv *servertest.Server, kind core.Kind, name string) {
	t.Helper()
	if _, err := srv.Store.Pool().Exec(context.Background(), `UPDATE registry_objects SET spec = spec || '{"unknown_field":"eu"}'
		WHERE project = 'demo' AND kind = $1 AND name = $2`, string(kind), name); err != nil {
		t.Fatal(err)
	}
}

// A write that names an object that does not exist is refused on every path, and writes nothing: one typo no
// longer takes an operation down.
func TestWritesRefuseMissingNames(t *testing.T) {
	srv := refsSlice(t)
	last := refsLastChange(t, srv)

	_, stderr, code := srv.CLI(t, "op", "set", "support.reply", "--model", "nope-9", "--reason", "typo")
	if code != 5 || !strings.HasPrefix(stderr, "error: invalid: ") || !strings.Contains(stderr, "model nope-9") {
		t.Fatalf("op set to a missing model: exit %d, %q", code, stderr)
	}
	_, stderr, code = srv.CLI(t, "op", "add", "x.y", "--group", "nogroup", "--model", "nomodel", "--dry-run")
	if code != 5 || !strings.Contains(stderr, "operation x.y is in group nogroup, which does not exist") ||
		!strings.Contains(stderr, "operation x.y names model nomodel, which does not exist") {
		t.Fatalf("op add in a missing group, on a missing model: exit %d, %q", code, stderr)
	}
	_, stderr, code = srv.CLI(t, "model", "add", "zz", "--tier", "novendor", "--dry-run")
	if code != 5 || !strings.Contains(stderr, "model zz routes to vendor novendor, which does not exist") {
		t.Fatalf("model add on a missing vendor: exit %d, %q", code, stderr)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","prompt":{"name":"p1"}}}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"this change names objects that do not exist: operation support.reply binds prompt p1, and this server has no prompt store")
	if got := refsLastChange(t, srv); got != last {
		t.Fatalf("refused writes moved the newest change from %v to %v", last, got)
	}
	if status, body := refsChat(t, srv, srv.AdminKey); status != http.StatusOK {
		t.Fatalf("a call to support.reply after the refused writes: %d %s", status, body)
	}
}

// Deleting an object that something still uses answers 409, names what uses it, and leaves the object in place.
func TestDeleteOfUsedObjectIsRefused(t *testing.T) {
	srv := refsSlice(t)
	for _, c := range []struct{ path, want string }{
		{"/admin/v1/objects/group/support", "group support is still used by operation support.reply"},
		{"/admin/v1/objects/model/small-1", "model small-1 is still used by operation support.reply"},
		{"/admin/v1/objects/vendor/fake-a", "vendor fake-a is still used by model small-1"},
	} {
		resp, body := srv.Do(t, "DELETE", c.path, "", core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusConflict, "conflict", c.want)
		if resp, body := srv.Do(t, "GET", c.path, ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s after the refused delete: %d %s", c.path, resp.StatusCode, body)
		}
	}
}

// apply checks the file as a whole, and refuses only the problems the file adds.
func TestApplyChecksOnlyWhatTheFileAdds(t *testing.T) {
	ctx := context.Background()
	srv := refsSlice(t)
	dir := t.TempDir()

	// An operation listed before its group.
	path := filepath.Join(dir, "billing.yaml")
	file := "kind: operation\nname: billing.run\nspec: {group: billing, type: chat, settings: {model: small-1}}\n---\n" +
		"kind: group\nname: billing\nspec: {}\n"
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "apply", path)
	if resp, body := srv.Do(t, "GET", "/admin/v1/objects/operation/billing.run", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("billing.run after the apply: %d %s", resp.StatusCode, body)
	}

	// A group left dangling by a write that skipped every check does not block an apply that does not touch it.
	if _, err := srv.Store.Pool().Exec(ctx, `UPDATE registry_objects SET deleted = true WHERE project = 'demo' AND kind = 'group' AND name = 'support'`); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	exported := srv.MustCLI(t, "export")
	if n := strings.Count(exported, "input: 1\n"); n != 1 {
		t.Fatalf("export has %d lines \"input: 1\", want 1:\n%s", n, exported)
	}
	path = filepath.Join(dir, "registry.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(exported, "input: 1\n", "input: 3\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := srv.CLI(t, "apply", path, "--dry-run")
	if code != 0 {
		t.Fatalf("apply --dry-run of an export with one price edit: exit %d\nstderr: %s", code, stderr)
	}
	var would []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "would ") {
			would = append(would, line)
		}
	}
	if len(would) != 1 || !strings.HasPrefix(would[0], "would update model small-1 ") || !strings.Contains(out, "price.input: 1 -> 3") {
		t.Fatalf("apply --dry-run printed:\n%s", out)
	}
}

// A revert is checked like any write: bringing back an override whose operation is gone is refused.
func TestRevertRefusesMissingNames(t *testing.T) {
	srv := refsSlice(t)
	srv.MustCLI(t, "override", "add", "t1", "--tenant", "t1", "--op", "support.reply", "--max-tokens", "100")
	resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/override/t1", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete override t1: %d %s", resp.StatusCode, body)
	}
	id, _ := at(decode(t, body), "change", "id").(float64)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/operation/support.reply", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete operation support.reply: %d %s", resp.StatusCode, body)
	}
	_, stderr, code := srv.CLI(t, "audit", "revert", strconv.FormatInt(int64(id), 10))
	if code != 5 || !strings.HasPrefix(stderr, "error: invalid: ") ||
		!strings.Contains(stderr, "override t1 names operation support.reply, which does not exist") {
		t.Fatalf("revert of the override's delete: exit %d, %q", code, stderr)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/objects/override/t1", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("override t1 after the refused revert: %d %s", resp.StatusCode, body)
	}
}

// An object this binary cannot decode no longer freezes its project: a key revoked after it stops at once, and
// status names the object.
func TestUndecodableObjectDoesNotFreezeTheProject(t *testing.T) {
	srv := refsSlice(t)
	key, row := rolesNewKey(t, srv, "app", core.RoleCall)
	if status, body := refsChat(t, srv, key); status != http.StatusOK {
		t.Fatalf("a call with the new key: %d %s", status, body)
	}
	refsCorrupt(t, srv, core.KindVendor, "fake-b")

	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+row.ID, "", core.HeaderReason, "leaked"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	status, body := refsChat(t, srv, key)
	if status != http.StatusUnauthorized {
		t.Fatalf("a call with the revoked key: %d %s; want 401", status, body)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/status", "")
	v := decode(t, body)
	skipped, _ := v["skipped_objects"].([]any)
	if resp.StatusCode != http.StatusOK || v["ready"] != true || len(skipped) != 1 {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	if s, _ := skipped[0].(string); !strings.HasPrefix(s, "vendor fake-b: ") {
		t.Fatalf("skipped_objects = %v, want vendor fake-b and its error", skipped)
	}

	// The object can still be read and exported as stored, so it can be seen and fixed.
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/vendor", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"unknown_field":"eu"`) {
		t.Fatalf("list of vendors with fake-b not decoding: %d %s", resp.StatusCode, body)
	}
	if out, stderr, code := srv.CLI(t, "export"); code != 0 || !strings.Contains(out, "unknown_field: eu") {
		t.Fatalf("export with fake-b not decoding: exit %d, %q\n%s", code, stderr, out)
	}
}

// An object this binary cannot decode fails closed. A call to such an operation, which may be sensitive, is refused
// and registers nothing, instead of running as a new operation whose texts get captured; and while a group does not
// decode, no call of the project is captured.
func TestUndecodableObjectFailsClosed(t *testing.T) {
	ctx := context.Background()
	srv := refsSlice(t)
	private := `{"spec":{"group":"support","type":"chat","sensitive":true,"settings":{"model":"small-1"}}}`
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.private", private, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("put support.private: %d %s", resp.StatusCode, body)
	}
	refsCorrupt(t, srv, core.KindOperation, "support.private")
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	last := refsLastChange(t, srv)

	const msg = "operation support.private is stored in a form this server cannot read"
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"private text"}],"model":"small-1"}`,
		core.HeaderOperation, "support.private")
	wantOpenAIError(t, resp, body, http.StatusServiceUnavailable, "unavailable", msg)
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.HasCapture || row.Vendor != "" {
		t.Fatalf("the refused call's row: %+v", row)
	}
	if got := refsLastChange(t, srv); got != last {
		t.Fatalf("the refused call registered its operation: newest change %v, was %v", got, last)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/resolve?operation=support.private&model=small-1", "")
	wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable", msg)

	refsCorrupt(t, srv, core.KindGroup, "support")
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	resp, body = chat(t, srv, `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a call while group support does not decode: %d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); !row.Sensitive || row.HasCapture {
		t.Fatalf("a call while group support does not decode: sensitive %v, has capture %v; want true, false", row.Sensitive, row.HasCapture)
	}
}
