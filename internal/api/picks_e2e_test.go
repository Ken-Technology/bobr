// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// newPickSlice is the slice of the stored-pick tests: RegisterSlice, then models alt-1, byok-1 and private-1 on tier
// fake-a, own-1 on tier fake-b and emb-1 serving embedding; operation support.pickable on small-1 with the list
// [alt-1, own-1=own-key], and support.private on private-1 with no list, both in group support.
func newPickSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	for _, m := range [][2]string{{"alt-1", "fake-a"}, {"byok-1", "fake-a"}, {"private-1", "fake-a"}, {"own-1", "fake-b"}} {
		srv.MustCLI(t, "model", "add", m[0], "--tier", m[1])
	}
	srv.MustCLI(t, "model", "add", "emb-1", "--tier", "fake-a", "--type", "embedding")
	srv.MustCLI(t, "op", "add", "support.pickable", "--group", "support", "--model", "small-1", "--pick", "alt-1", "--pick", "own-1=own-key")
	srv.MustCLI(t, "op", "add", "support.private", "--group", "support", "--model", "private-1")
	return srv
}

// asKey runs the CLI as key inside fn, then puts the admin key back.
func asKey(srv *servertest.Server, key string, fn func()) {
	srv.Env["BOBR_KEY"] = key
	defer func() { srv.Env["BOBR_KEY"] = srv.AdminKey }()
	fn()
}

// putPick sends PUT /admin/v1/picks with a reason, and header pairs.
func putPick(t *testing.T, srv *servertest.Server, query, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "PUT", "/admin/v1/picks"+query, body, append([]string{core.HeaderReason, "test"}, header...)...)
}

// mustPutPick stores a pick and answers its decoded answer.
func mustPutPick(t *testing.T, srv *servertest.Server, body string) map[string]any {
	t.Helper()
	resp, got := putPick(t, srv, "", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put pick %s: %d %s", body, resp.StatusCode, got)
	}
	return decode(t, got)
}

// resolvePick answers GET /admin/v1/resolve for query: its model_name and picked.
func resolvePick(t *testing.T, srv *servertest.Server, query string) (model, picked string) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve %s: %d %s", query, resp.StatusCode, body)
	}
	v := decode(t, body)
	model, _ = v["model_name"].(string)
	picked, _ = v["picked"].(string)
	return model, picked
}

// wantResolve checks resolve's model_name and picked for query.
func wantResolve(t *testing.T, srv *servertest.Server, query, model, picked string) {
	t.Helper()
	if gotModel, gotPicked := resolvePick(t, srv, query); gotModel != model || gotPicked != picked {
		t.Fatalf("resolve %s: model %q, picked %q; want %q, %q", query, gotModel, gotPicked, model, picked)
	}
}

// callServedBy posts a chat call of op for tenant, with header pairs, and checks it answers 200 on model.
func callServedBy(t *testing.T, srv *servertest.Server, op, tenant, model string, header ...string) *http.Response {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", pickChat,
		append([]string{core.HeaderOperation, op, core.HeaderTenant, tenant}, header...)...)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != model {
		t.Fatalf("%s for %s: %d, model %q, want 200 on %s: %s", op, tenant, resp.StatusCode, resp.Header.Get(core.HeaderModel), model, body)
	}
	return resp
}

// listPicks answers GET /admin/v1/picks?query, decoded.
func listPicks(t *testing.T, srv *servertest.Server, query string, header ...string) []core.Pick {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/picks?"+query, "", header...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list picks %s: %d %s", query, resp.StatusCode, body)
	}
	var ans struct {
		Picks      []core.Pick `json:"picks"`
		NextCursor *string     `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil || ans.Picks == nil || ans.NextCursor == nil {
		t.Fatalf("list picks %s: %v: %s", query, err, body)
	}
	return ans.Picks
}

// pickChangeRows answers the project's pick changes, newest first.
func pickChangeRows(t *testing.T, srv *servertest.Server) []core.Change {
	t.Helper()
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindPick, "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

// TestAcceptanceStep9 is acceptance step 9, with the parts that need tasks 03 and 05 left out (see the report).
func TestAcceptanceStep9(t *testing.T) {
	srv := newPickSlice(t)
	callKey := tenancyKey(t, srv, "app", core.RoleCall)
	asKey(srv, callKey, func() {
		srv.MustCLI(t, "pick", "set", "--op", "support.pickable", "--tenant", "t2", "--model", "alt-1")
		srv.MustCLI(t, "pick", "set", "--op", "support.pickable", "--tenant", "t2", "--entity", "e9", "--model", "small-1")
		_, stderr, code := srv.CLI(t, "pick", "set", "--op", "support.pickable", "--tenant", "t2", "--model", "byok-1")
		if code != 5 || !strings.Contains(stderr, "error: pick_not_allowed") {
			t.Fatalf("a pick outside the list: exit %d, stderr %q", code, stderr)
		}
		if !strings.Contains(stderr, "model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1") {
			t.Fatalf("stderr %q", stderr)
		}
	})

	wantResolve(t, srv, "operation=support.pickable&tenant=t2", "alt-1", "alt-1")
	wantResolve(t, srv, "operation=support.pickable&tenant=t3", "small-1", "")
	wantResolve(t, srv, "operation=support.pickable&tenant=t2&entity=e9", "small-1", "small-1")
	callServedBy(t, srv, "support.pickable", "t2", "alt-1")
	callServedBy(t, srv, "support.pickable", "t3", "small-1")
	callServedBy(t, srv, "support.pickable", "t2", "small-1", core.HeaderEntity, "e9")

	// The list drops alt-1: the stored pick is stale, never refused.
	srv.MustCLI(t, "op", "set", "support.pickable", "--pick", "own-1=own-key", "--reason", "drop alt-1")
	callServedBy(t, srv, "support.pickable", "t2", "small-1")
	wantResolve(t, srv, "operation=support.pickable&tenant=t2", "small-1", "alt-1")

	out := srv.MustCLI(t, "audit", "list", "--kind", "pick", "--json")
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(out), &audit); err != nil {
		t.Fatalf("audit list: %v: %s", err, out)
	}
	if len(audit.Changes) != 2 {
		t.Fatalf("audit list --kind pick: %d changes, want 2: %s", len(audit.Changes), out)
	}
	for _, ch := range audit.Changes {
		if ch.Kind != core.KindPick || ch.Actor != "app" || ch.ActorKind != "key" {
			t.Errorf("change %+v, want a pick change by key app", ch)
		}
	}
}

func TestPickWriteChecks(t *testing.T) {
	srv := newPickSlice(t)
	for _, c := range []struct {
		body          string
		status        int
		code, message string
	}{
		{`{"operation":"support.nope","tenant":"t2","model":"alt-1"}`, 404, "not_found", "operation support.nope does not exist"},
		{`{"group":"nope","tenant":"t2","model":"alt-1"}`, 404, "not_found", "group nope does not exist"},
		{`{"operation":"support.pickable","group":"support","tenant":"t2","model":"alt-1"}`, 400, "invalid", "a pick names an operation or a group, not both"},
		{`{"tenant":"t2","model":"alt-1"}`, 400, "invalid", "a pick names an operation or a group"},
		{`{"operation":"support.pickable","model":"alt-1"}`, 400, "invalid", "a pick names a tenant, an entity or both"},
		{`{"operation":"support.pickable","tenant":"t2"}`, 400, "invalid", "model is required"},
		{`{"operation":"support.pickable","tenant":"t2\n","model":"alt-1"}`, 400, "invalid", "tenant must be at most 256 bytes of plain text"},
		{`{"operation":"support.pickable","entity":"` + strings.Repeat("e", 257) + `","model":"alt-1"}`, 400, "invalid", "entity must be at most 256 bytes of plain text"},
		{`{"operation":"support.pickable","tenant":" t2","model":"alt-1"}`, 400, "invalid", "tenant must be at most 256 bytes of plain text, with no space at either end"},
		{`{"operation":"support.pickable","entity":"e9 ","model":"alt-1"}`, 400, "invalid", "entity must be at most 256 bytes of plain text, with no space at either end"},
		{`{"operation":"Bad Name","tenant":"t2","model":"alt-1"}`, 400, "invalid", ""},
		{`{"operation":"support.pickable","tenant":"t2","model":"Bad Name"}`, 400, "invalid", ""},
		{`{"operation":"support.pickable","tenant":"t2","model":"alt-1","extra":1}`, 400, "invalid", ""},
		{`{"operation":"support.pickable","tenant":"t2","model":"emb-1"}`, 400, "pick_not_allowed",
			"model emb-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1"},
		{`{"operation":"support.private","tenant":"t2","model":"alt-1"}`, 400, "pick_not_allowed", "operation support.private allows no picks"},
	} {
		resp, body := putPick(t, srv, "", c.body)
		wantError(t, resp, body, c.status, c.code, c.message)
	}
	resp, body := putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	if picks := listPicks(t, srv, ""); len(picks) != 0 {
		t.Fatalf("refused writes stored picks: %+v", picks)
	}
	if n := len(pickChangeRows(t, srv)); n != 0 {
		t.Fatalf("refused writes wrote %d changes", n)
	}

	// The operation's own model needs no list.
	mustPutPick(t, srv, `{"operation":"support.private","tenant":"t2","model":"private-1"}`)
	if picks := listPicks(t, srv, "operation=support.private"); len(picks) != 1 || picks[0].Model != "private-1" {
		t.Fatalf("the own-model pick: %+v", picks)
	}

	// A listed model that does not serve the operation's type. The registry may refuse such a list (its own check);
	// when it takes it, the pick is refused here.
	if _, stderr, code := srv.CLI(t, "op", "set", "support.pickable", "--pick", "alt-1", "--pick", "own-1=own-key", "--pick", "emb-1",
		"--reason", "list emb-1"); code != 0 {
		t.Logf("the registry refused a list holding emb-1 (%s); the type check is covered by TestPickAllowed", strings.TrimSpace(stderr))
		return
	}
	resp, body = putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t2","model":"emb-1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "pick_not_allowed", "model emb-1 does not serve chat calls")
}

func TestPickOverrideScope(t *testing.T) {
	srv := newPickSlice(t)
	srv.MustCLI(t, "override", "add", "t5-byok", "--tenant", "t5", "--op", "support.pickable", "--pick", "byok-1")
	mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t5","model":"byok-1"}`)
	resp, body := putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t6","model":"byok-1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "pick_not_allowed",
		"model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1")
	// The override replaced the list for t5: alt-1 is not in it.
	resp, body = putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t5","model":"alt-1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "pick_not_allowed",
		"model alt-1 is not allowed for operation support.pickable; allowed: small-1, byok-1")
	wantResolve(t, srv, "operation=support.pickable&tenant=t5", "byok-1", "byok-1")
	callServedBy(t, srv, "support.pickable", "t5", "byok-1")
}

func TestPickGroupScope(t *testing.T) {
	srv := newPickSlice(t)
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"alt-1"}]}}}`, "--reason", "test")
	ans := mustPutPick(t, srv, `{"group":"support","tenant":"t7","model":"alt-1"}`)
	if at(ans, "pick", "group") != "support" || at(ans, "change", "name") != "group=support tenant=t7" {
		t.Fatalf("the group pick: %v", ans)
	}
	// support.reply has no list of its own, so it inherits the group's.
	wantResolve(t, srv, "operation=support.reply&tenant=t7", "alt-1", "alt-1")
	callServedBy(t, srv, "support.reply", "t7", "alt-1")
	wantResolve(t, srv, "operation=support.reply&tenant=t8", "small-1", "")

	srv.MustCLI(t, "op", "set", "support.reply", "--no-picks", "--reason", "no picks")
	wantResolve(t, srv, "operation=support.reply&tenant=t7", "small-1", "alt-1")
	callServedBy(t, srv, "support.reply", "t7", "small-1")

	resp, body := putPick(t, srv, "", `{"group":"support","tenant":"t7","model":"byok-1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "pick_not_allowed", "model byok-1 is not allowed for group support; allowed: alt-1")
	resp, body = putPick(t, srv, "", `{"group":"support","tenant":"t7","model":"alt-9"}`)
	wantError(t, resp, body, http.StatusBadRequest, "pick_not_allowed", "model alt-9 is not allowed for group support; allowed: alt-1")
}

func TestPickDryRun(t *testing.T) {
	srv := newPickSlice(t)
	resp, body := putPick(t, srv, "?dry_run=true", `{"operation":"support.pickable","tenant":"t2","entity":"e9","model":"alt-1"}`, core.HeaderOnBehalf, "OPS-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	ch, _ := at(v, "change").(map[string]any)
	if ch == nil || ch["id"] != 0.0 || ch["kind"] != "pick" || ch["name"] != "operation=support.pickable tenant=t2 entity=e9" ||
		ch["version"] != 1.0 || ch["before"] != nil || ch["actor"] != "admin" || ch["reason"] != "test" || ch["on_behalf_of"] != "OPS-1" ||
		!sameJSON(t, ch["after"], `{"operation":"support.pickable","tenant":"t2","entity":"e9","model":"alt-1"}`) {
		t.Fatalf("dry run change: %s", body)
	}
	if at(v, "pick", "model") != "alt-1" || at(v, "pick", "set_by") != "admin" {
		t.Fatalf("dry run pick: %s", body)
	}
	if picks := listPicks(t, srv, ""); len(picks) != 0 || len(pickChangeRows(t, srv)) != 0 {
		t.Fatalf("a dry run wrote: %+v", picks)
	}

	mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	// A dry run of the same pick answers no change; of another model, version 2 with the stored pick before.
	resp, body = putPick(t, srv, "?dry_run=true", `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || !hasKey(decode(t, body), "change") || at(decode(t, body), "change") != nil {
		t.Fatalf("a dry run of the same pick: %d %s", resp.StatusCode, body)
	}
	resp, body = putPick(t, srv, "?dry_run=true", `{"operation":"support.pickable","tenant":"t2","model":"own-1"}`)
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "change", "version") != 2.0 ||
		!sameJSON(t, at(v, "change", "before"), `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`) {
		t.Fatalf("a dry run of another model: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2&dry_run=true", "", core.HeaderReason, "test")
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "change", "id") != 0.0 || at(v, "change", "after") != nil ||
		at(v, "change", "version") != 2.0 || at(v, "pick", "model") != "alt-1" ||
		!sameJSON(t, at(v, "change", "before"), `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`) {
		t.Fatalf("a delete dry run: %d %s", resp.StatusCode, body)
	}
	if picks := listPicks(t, srv, ""); len(picks) != 1 || len(pickChangeRows(t, srv)) != 1 {
		t.Fatalf("a delete dry run wrote: %+v", picks)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t9&dry_run=true", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "there is no stored pick for this scope")
}

func TestPickUnchanged(t *testing.T) {
	srv := newPickSlice(t)
	first := mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	if at(first, "change", "id") == nil || at(first, "change", "id") == 0.0 {
		t.Fatalf("the first put: %v", first)
	}
	second := mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	if !hasKey(second, "change") || second["change"] != nil || at(second, "pick", "model") != "alt-1" {
		t.Fatalf("the same put again: %v", second)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?kind=pick", "")
	if changes, _ := decode(t, body)["changes"].([]any); resp.StatusCode != http.StatusOK || len(changes) != 1 {
		t.Fatalf("changes of kind pick: %d %s", resp.StatusCode, body)
	}
}

func TestPickDeleteAndList(t *testing.T) {
	srv := newPickSlice(t)
	mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","entity":"e9","model":"small-1"}`)
	mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t3","model":"alt-1"}`)
	if picks := listPicks(t, srv, "tenant=t2"); len(picks) != 2 || picks[0].Entity != "" || picks[1].Entity != "e9" {
		t.Fatalf("t2's picks: %+v", picks)
	}
	if picks := listPicks(t, srv, "tenant=t2&limit=1"); len(picks) != 1 {
		t.Fatalf("a page of one: %+v", picks)
	}
	for _, q := range []string{"limit=0", "limit=501", "limit=x", "cursor=xyz", "tenant=" + strings.Repeat("t", 257)} {
		resp, body := srv.Do(t, "GET", "/admin/v1/picks?"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}

	resp, body := srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2", "", core.HeaderReason, "test")
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "pick", "model") != "alt-1" || at(v, "change", "kind") != "pick" ||
		at(v, "change", "after") != nil || at(v, "change", "name") != "operation=support.pickable tenant=t2" {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	wantResolve(t, srv, "operation=support.pickable&tenant=t2", "small-1", "")
	callServedBy(t, srv, "support.pickable", "t2", "small-1")
	if picks := listPicks(t, srv, "tenant=t2"); len(picks) != 1 || picks[0].Entity != "e9" {
		t.Fatalf("t2's picks after the delete: %+v", picks)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "there is no stored pick for this scope")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a pick names a tenant, an entity or both")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t3", "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// A pick of an operation that is gone can still be deleted.
	srv.MustCLI(t, "op", "add", "support.gone", "--group", "support", "--model", "small-1")
	mustPutPick(t, srv, `{"operation":"support.gone","tenant":"t2","model":"small-1"}`)
	srv.MustCLI(t, "delete", "operation", "support.gone", "--reason", "gone")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.gone&tenant=t2", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deleting the pick of a deleted operation: %d %s", resp.StatusCode, body)
	}
}

func TestPickNotRevertible(t *testing.T) {
	srv := newPickSlice(t)
	ans := mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	id, _ := at(ans, "change", "id").(float64)
	resp, body := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", int64(id)), "", core.HeaderReason, "undo")
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("revert of a pick change: %d %s, want a 4xx", resp.StatusCode, body)
	}
	if picks := listPicks(t, srv, ""); len(picks) != 1 || picks[0].Model != "alt-1" {
		t.Fatalf("the pick after the refused revert: %+v", picks)
	}
	if n := len(pickChangeRows(t, srv)); n != 1 {
		t.Fatalf("%d pick changes, want 1", n)
	}
}

func TestPickCLI(t *testing.T) {
	srv := newPickSlice(t)
	if out := srv.MustCLI(t, "pick", "list"); out != "no stored picks\n" {
		t.Fatalf("pick list with none: %q", out)
	}
	if out := srv.MustCLI(t, "pick", "set", "--op", "support.pickable", "--tenant", "t2", "--model", "alt-1"); out != "Set pick: operation support.pickable, tenant t2 picks alt-1.\n" {
		t.Fatalf("pick set: %q", out)
	}
	if out := srv.MustCLI(t, "pick", "set", "--op", "support.pickable", "--tenant", "t2", "--model", "alt-1"); !strings.HasPrefix(out, "Pick unchanged") {
		t.Fatalf("pick set again: %q", out)
	}
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"alt-1"}]}}}`, "--reason", "test")
	srv.MustCLI(t, "pick", "set", "--group", "support", "--entity", "e1", "--model", "alt-1")
	out := srv.MustCLI(t, "pick", "list")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "SCOPE") || !strings.HasPrefix(lines[1], "group support") ||
		!strings.Contains(lines[1], "e1") || !strings.HasPrefix(lines[2], "operation support.pickable") || !strings.Contains(lines[2], "alt-1") {
		t.Fatalf("pick list:\n%s", out)
	}
	var page struct {
		Picks []core.Pick `json:"picks"`
	}
	if out := srv.MustCLI(t, "pick", "list", "--tenant", "t2", "--json"); json.Unmarshal([]byte(out), &page) != nil ||
		len(page.Picks) != 1 || page.Picks[0].Model != "alt-1" || page.Picks[0].SetBy != "admin" {
		t.Fatalf("pick list --json: %s", out)
	}
	if out := srv.MustCLI(t, "pick", "set", "--op", "support.pickable", "--tenant", "t3", "--model", "alt-1", "--dry-run"); !strings.HasPrefix(out, "dry run: ") {
		t.Fatalf("pick set --dry-run: %q", out)
	}
	if out := srv.MustCLI(t, "pick", "delete", "--op", "support.pickable", "--tenant", "t2", "--dry-run"); !strings.HasPrefix(out, "dry run: the pick of alt-1") {
		t.Fatalf("pick delete --dry-run: %q", out)
	}
	if out := srv.MustCLI(t, "pick", "delete", "--op", "support.pickable", "--tenant", "t2"); out != "Deleted pick: operation support.pickable, tenant t2 no longer picks alt-1.\n" {
		t.Fatalf("pick delete: %q", out)
	}
	if picks := listPicks(t, srv, ""); len(picks) != 1 || picks[0].Group != "support" {
		t.Fatalf("picks left: %+v", picks)
	}
}

func TestPickMCPTools(t *testing.T) {
	srv := newPickSlice(t)
	status, out := mcpSend(t, srv, "tools/list", nil)
	tools, _ := at(out, "result", "tools").([]any)
	var names []string
	for _, tool := range tools {
		if name, ok := at(tool, "name").(string); ok {
			names = append(names, name)
		}
	}
	for _, want := range []string{"pick_set", "pick_list", "pick_delete"} {
		if status != http.StatusOK || !slices.Contains(names, want) {
			t.Fatalf("tools/list: %d, no %s in %q", status, want, names)
		}
	}
	changeKey := tenancyKey(t, srv, "agent", core.RoleChange)
	status, out = mcpSend(t, srv, "tools/call", map[string]any{"name": "pick_set",
		"arguments": map[string]any{"op": "support.pickable", "tenant": "t4", "model": "small-1", "reason": "test", "on-behalf-of": "OPS-1"}}, "Authorization", "Bearer "+changeKey)
	if status != http.StatusOK || at(out, "result", "isError") == true {
		t.Fatalf("tools/call pick_set: %d %v", status, out)
	}
	changes := pickChangeRows(t, srv)
	if len(changes) != 1 || changes[0].Kind != core.KindPick || changes[0].Actor != "agent" || changes[0].Name != "operation=support.pickable tenant=t4" {
		t.Fatalf("pick changes after the tool: %+v", changes)
	}
}

// A call key bound to tenant acme sets, lists and deletes only acme's picks: a pick with no tenant becomes acme's,
// another tenant is 403 forbidden on every picks route, and its list holds acme's picks only.
func TestPickTenantBoundKey(t *testing.T) {
	srv := newPickSlice(t)
	mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"beta","model":"alt-1"}`)
	acme := tbNewKey(t, srv, `{"name":"acme-app","role":"call","tenant":"acme"}`)

	resp, body := putPick(t, srv, "", `{"operation":"support.pickable","tenant":"acme","model":"alt-1"}`, rolesAs(acme)...)
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "pick", "tenant") != "acme" || at(v, "change", "actor") != "acme-app" {
		t.Fatalf("acme's own pick: %d %s", resp.StatusCode, body)
	}
	resp, body = putPick(t, srv, "", `{"operation":"support.pickable","entity":"e1","model":"small-1"}`, rolesAs(acme)...)
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "pick", "tenant") != "acme" || at(v, "pick", "entity") != "e1" {
		t.Fatalf("a pick with no tenant: %d %s", resp.StatusCode, body)
	}
	resp, body = putPick(t, srv, "", `{"operation":"support.pickable","tenant":"beta","model":"small-1"}`, rolesAs(acme)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=beta", "", rolesAs(acme, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/picks?tenant=beta", "", rolesAs(acme)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	for _, q := range []string{"", "tenant=acme"} {
		picks := listPicks(t, srv, q, rolesAs(acme)...)
		if len(picks) != 2 || picks[0].Tenant != "acme" || picks[1].Tenant != "acme" {
			t.Fatalf("acme's list %q: %+v", q, picks)
		}
	}
	tbStatus(t, srv, http.StatusOK, "DELETE", "/admin/v1/picks?operation=support.pickable", "", rolesAs(acme, core.HeaderReason, "test")...)
	if picks := listPicks(t, srv, "operation=support.pickable"); len(picks) != 2 || picks[0].Tenant != "acme" || picks[0].Entity != "e1" || picks[1].Tenant != "beta" {
		t.Fatalf("after acme deleted its tenant pick: %+v", picks)
	}
}
