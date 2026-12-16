// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// changesWrite is srv.Do with X-Bobr-Reason "test".
func changesWrite(t *testing.T, srv *servertest.Server, method, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, method, path, body, append([]string{core.HeaderReason, "test"}, header...)...)
}

// changesWritten reads the answer of a write that wrote something, 200 {"object", "change"}:
// changesWritten(t)(changesWrite(...)).
func changesWritten(t *testing.T) func(*http.Response, []byte) (core.Object, core.Change) {
	return func(resp *http.Response, body []byte) (core.Object, core.Change) {
		t.Helper()
		var ans struct {
			Object core.Object `json:"object"`
			Change core.Change `json:"change"`
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", resp.StatusCode, body)
		}
		if err := json.Unmarshal(body, &ans); err != nil {
			t.Fatal(err)
		}
		if ans.Change.ID == 0 {
			t.Fatalf("no change was written: %s", body)
		}
		return ans.Object, ans.Change
	}
}

// changesPage is GET /admin/v1/changes?query, which must answer 200.
func changesPage(t *testing.T, srv *servertest.Server, query string) ([]core.Change, string) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("changes?%s: %d %s", query, resp.StatusCode, body)
	}
	var page struct {
		Changes    []core.Change `json:"changes"`
		NextCursor string        `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	return page.Changes, page.NextCursor
}

// changesLast is the project's newest change id.
func changesLast(t *testing.T, srv *servertest.Server) int64 {
	t.Helper()
	id, err := srv.Store.LastChangeID(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestChangesList(t *testing.T) {
	srv := servertest.Start(t)
	for _, name := range []string{"support", "billing", "sales"} {
		changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/"+name, `{"spec":{}}`))
	}

	page, next := changesPage(t, srv, "kind=group&limit=2")
	if len(page) != 2 || page[0].Name != "sales" || page[1].Name != "billing" || next != fmt.Sprint(page[1].ID) {
		t.Fatalf("first page: %+v, next %q", page, next)
	}
	page, next = changesPage(t, srv, "kind=group&limit=2&cursor="+next)
	if len(page) != 1 || page[0].Name != "support" || next != "" {
		t.Fatalf("second page: %+v, next %q", page, next)
	}
	if page, _ := changesPage(t, srv, "kind=group&name=billing"); len(page) != 1 || page[0].Name != "billing" {
		t.Fatalf("one object: %+v", page)
	}
	page, _ = changesPage(t, srv, "kind=key")
	if len(page) == 0 {
		t.Fatal("no key change, but project demo was created with an admin key")
	}
	for _, c := range page {
		if c.Kind != core.KindKey {
			t.Fatalf("kind=key answered a %s change", c.Kind)
		}
	}

	for query, msg := range map[string]string{
		"kind=nope":   `unknown kind "nope"`,
		"limit=0":     "limit must be a number from 1 to 500",
		"limit=501":   "limit must be a number from 1 to 500",
		"limit=x":     "limit must be a number from 1 to 500",
		"cursor=abc":  "cursor is not valid",
		"cursor=0":    "cursor is not valid",
		"cursor=%2B5": "cursor is not valid",
		"limit=%2B5":  "limit must be a number from 1 to 500",
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/changes?"+query, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", msg)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/changes?kind=override", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"changes":[],"next_cursor":""}` {
		t.Fatalf("no changes: %d %s", resp.StatusCode, body)
	}
}

func TestChangesRevertByID(t *testing.T) {
	srv := servertest.Start(t)
	_, create := changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/billing", `{"spec":{}}`))
	revert := func(id int64, header ...string) (*http.Response, []byte) {
		return changesWrite(t, srv, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", id), "", header...)
	}

	// Reverting the create deletes the object.
	obj, undo := changesWritten(t)(revert(create.ID))
	if !obj.Deleted || undo.RevertOf == nil || *undo.RevertOf != create.ID || undo.After != nil || undo.Reason != "test" {
		t.Fatalf("revert of the create: object %+v, change %+v", obj, undo)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/group/billing", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")

	// Reverting the create again, once the object is gone, changes nothing. The answer has the version the
	// object was deleted at.
	resp, body = revert(create.ID)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "changed") != false ||
		at(decode(t, body), "error", "code") != "no_change" || at(decode(t, body), "error", "message") != "group billing is already deleted" ||
		at(decode(t, body), "object", "deleted") != true || at(decode(t, body), "object", "version") != float64(undo.Version) {
		t.Fatalf("revert of a create already undone: %d %s", resp.StatusCode, body)
	}
	if _, has := decode(t, body)["object"].(map[string]any)["spec"]; has {
		t.Fatalf("an already deleted object has a spec: %s", body)
	}

	// Reverting the revert writes the object back, as the next version.
	obj, redo := changesWritten(t)(revert(undo.ID))
	if obj.Deleted || obj.Version != 3 || redo.RevertOf == nil || *redo.RevertOf != undo.ID || redo.Before != nil {
		t.Fatalf("revert of the revert: object %+v, change %+v", obj, redo)
	}

	// A dry run writes nothing.
	last := changesLast(t, srv)
	resp, body = srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert?dry_run=true", create.ID), "", core.HeaderReason, "try")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "id") != float64(0) || changesLast(t, srv) != last {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	if _, err := srv.Store.GetObject(context.Background(), "demo", core.KindGroup, "billing"); err != nil {
		t.Fatalf("the dry run deleted the object: %v", err)
	}

	resp, body = srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", create.ID), "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	for _, id := range []string{"abc", "0", "-1", "+5", "%2B5"} {
		resp, body = changesWrite(t, srv, "POST", "/admin/v1/changes/"+id+"/revert", "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "change id must be a positive number")
	}
	resp, body = revert(last + 1000)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")

	keys, _ := changesPage(t, srv, "kind=key")
	resp, body = revert(keys[0].ID)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a key change cannot be reverted")

	resp, body = changesWrite(t, srv, "PUT", "/admin/v1/secrets/hook-secret", `{"value":"s3cret"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("secret: %d %s", resp.StatusCode, body)
	}
	secrets, _ := changesPage(t, srv, "kind=secret")
	resp, body = revert(secrets[0].ID)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a secret change cannot be reverted")
}

func TestChangesAdminCheck(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	// A change key, made in the store directly.
	plaintext := core.KeyPrefix + strings.Repeat("c", 40)
	sum := sha256.Sum256([]byte(plaintext))
	changer := core.APIKey{ID: core.NewID(), Project: "demo", Name: "changer", Role: core.RoleChange, Prefix: plaintext[:12]}
	if _, err := srv.Store.CreateKey(ctx, changer, hex.EncodeToString(sum[:]), core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	asChanger := func(method, path, body string) (*http.Response, []byte) {
		return changesWrite(t, srv, method, path, body, "Authorization", "Bearer "+plaintext, core.HeaderOnBehalf, "OPS-1")
	}

	vendor, _ := changesPage(t, srv, "kind=vendor&name=fake-a&limit=1")
	last := changesLast(t, srv)
	resp, body := asChanger("POST", fmt.Sprintf("/admin/v1/changes/%d/revert", vendor[0].ID), "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to vendor fake-a needs the admin role")
	for _, patch := range []string{`{"sensitive":true}`, `{"settings":{"capture":false}}`} {
		resp, body = asChanger("PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":`+patch+`}`)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to operation support.reply needs the admin role")
	}
	if changesLast(t, srv) != last {
		t.Fatal("a refused write wrote a change")
	}

	_, ch := changesWritten(t)(asChanger("PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"max_tokens":256}}}`))
	if ch.Actor != "changer" {
		t.Fatalf("patch change: %+v", ch)
	}
	changesWritten(t)(asChanger("POST", fmt.Sprintf("/admin/v1/changes/%d/revert", ch.ID), ""))

	// Reverting the create of a vendor that is already deleted still needs admin: the role check runs before
	// the answer that there is nothing to delete.
	srv.MustCLI(t, "vendor", "add", "fake-z", "--adapter", "openai", "--base-url", "http://127.0.0.1:9/v1")
	_, create := changesWritten(t)(changesWrite(t, srv, "DELETE", "/admin/v1/objects/vendor/fake-z", ""))
	created, _ := changesPage(t, srv, fmt.Sprintf("kind=vendor&name=fake-z&cursor=%d", create.ID))
	if len(created) != 1 || created[0].Before != nil {
		t.Fatalf("the vendor's create: %+v", created)
	}
	resp, body = asChanger("POST", fmt.Sprintf("/admin/v1/changes/%d/revert", created[0].ID), "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to vendor fake-z needs the admin role")
	resp, body = changesWrite(t, srv, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", created[0].ID), "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "error", "code") != "no_change" ||
		at(decode(t, body), "object", "version") != float64(create.Version) {
		t.Fatalf("an admin's revert of the deleted vendor's create: %d %s", resp.StatusCode, body)
	}
}

// staleStore answers GetObject with the object one version older than it is, as if a write
// landed between the read and the write.
type staleStore struct{ core.Store }

func (s staleStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := s.Store.GetObject(ctx, project, kind, name)
	if obj != nil {
		obj.Version--
	}
	return obj, err
}

// TestWriteBelowAdminIsPinned checks that a write below admin with no expected version is pinned
// to the version the role check read: with a stale read, each write answers conflict.
func TestWriteBelowAdminIsPinned(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = staleStore{p.Store} })
	changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`))
	changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/billing", `{"spec":{}}`))

	plaintext := core.KeyPrefix + strings.Repeat("p", 40)
	sum := sha256.Sum256([]byte(plaintext))
	changer := core.APIKey{ID: core.NewID(), Project: "demo", Name: "changer", Role: core.RoleChange, Prefix: plaintext[:12]}
	if _, err := srv.Store.CreateKey(ctx, changer, hex.EncodeToString(sum[:]), core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	asChanger := func(method, path, body string) (*http.Response, []byte) {
		return changesWrite(t, srv, method, path, body, "Authorization", "Bearer "+plaintext, core.HeaderOnBehalf, "OPS-1")
	}

	last := changesLast(t, srv)
	for _, w := range []struct{ method, path, body string }{
		{"PUT", "/admin/v1/objects/group/support", `{"spec":{"owners":["a@example.test"]}}`},
		{"DELETE", "/admin/v1/objects/group/billing", ""},
		{"POST", "/admin/v1/objects/group/billing/revert", ""},
		{"PATCH", "/admin/v1/objects/group/support", `{"patch":{"owners":["b@example.test"]}}`},
	} {
		resp, body := asChanger(w.method, w.path, w.body)
		if resp.StatusCode != http.StatusConflict || at(decode(t, body), "error", "code") != "conflict" {
			t.Fatalf("%s %s with a stale read: %d %s, want 409 conflict", w.method, w.path, resp.StatusCode, body)
		}
	}
	if changesLast(t, srv) != last {
		t.Fatal("a write that answered conflict wrote a change")
	}

	// An admin skips the read, so nothing pins its write.
	changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/support", `{"spec":{"owners":["a@example.test"]}}`))
}

// TestChangesWebhookNoRedirect checks the client wire.go gives the webhook: it follows no redirect. A 3xx is a failed
// delivery, tried again after a backoff, never at its Location.
func TestChangesWebhookNoRedirect(t *testing.T) {
	var mu sync.Mutex
	first, second := 0, 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		second++
		mu.Unlock()
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		first++
		mu.Unlock()
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirect.Close()

	srv := servertest.Start(t)
	hook, ok := srv.Parts.Store.(*changehook.Store)
	if !ok {
		t.Fatalf("Parts.Store is %T, want *changehook.Store", srv.Parts.Store)
	}
	changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/settings/project",
		fmt.Sprintf(`{"spec":{"change_webhook_url":%q}}`, redirect.URL)))
	hook.Wait()
	mu.Lock()
	defer mu.Unlock()
	if first < 1 || second != 0 {
		t.Fatalf("%d requests at the redirect and %d at its Location, want at least 1 and 0", first, second)
	}
}

func TestChangesRevertObject(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := changesWrite(t, srv, "POST", "/admin/v1/objects/operation/nope/revert", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "operation nope has no change to revert")
	resp, body = changesWrite(t, srv, "POST", "/admin/v1/objects/key/admin/revert", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/objects/group/support/revert", "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// Reverting twice undoes the first revert.
	changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`))
	obj, undo := changesWritten(t)(changesWrite(t, srv, "POST", "/admin/v1/objects/group/support/revert", ""))
	if !obj.Deleted {
		t.Fatalf("revert of the create: %+v", obj)
	}
	obj, redo := changesWritten(t)(changesWrite(t, srv, "POST", "/admin/v1/objects/group/support/revert", ""))
	if obj.Deleted || obj.Version != 3 || redo.RevertOf == nil || *redo.RevertOf != undo.ID {
		t.Fatalf("second revert: object %+v, change %+v", obj, redo)
	}
}

func TestChangesPatch(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	const path = "/admin/v1/objects/operation/support.reply"

	obj, ch := changesWritten(t)(changesWrite(t, srv, "PATCH", path, `{"patch":{"settings":{"thinking":null}}}`))
	var op core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &op); err != nil {
		t.Fatal(err)
	}
	if op.Settings.Thinking != "" || op.Settings.Model != "small-1" || op.Settings.MaxTokens != 512 || op.Group != "support" {
		t.Fatalf("after the patch: %s", obj.Spec)
	}
	if ch.Before == nil || ch.After == nil || ch.Version != obj.Version {
		t.Fatalf("patch change: %+v", ch)
	}

	for _, body := range []string{`{"patch":[1]}`, `{"patch":null}`, `{"expected_version":1}`, `{"patch":"x"}`} {
		resp, b := changesWrite(t, srv, "PATCH", path, body)
		wantError(t, resp, b, http.StatusBadRequest, "invalid", "patch must be a JSON object")
	}
	resp, body := changesWrite(t, srv, "PATCH", "/admin/v1/objects/operation/nope", `{"patch":{}}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = changesWrite(t, srv, "PATCH", "/admin/v1/objects/key/admin", `{"patch":{}}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = srv.Do(t, "PATCH", path, `{"patch":{}}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	resp, body = changesWrite(t, srv, "PATCH", path, `{"patch":{"settings":{"max_tokens":100}},"expected_version":99}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	resp, body = changesWrite(t, srv, "PATCH", path, `{"patch":{"group":null}}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = changesWrite(t, srv, "PATCH", path, `{"patch":{"settings":{"model":"small-1","max_tokens":512}}}`)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "changed") != false || at(decode(t, body), "error", "code") != "no_change" {
		t.Fatalf("a patch that changes nothing: %d %s", resp.StatusCode, body)
	}
	// A dry run writes nothing.
	last := changesLast(t, srv)
	resp, body = srv.Do(t, "PATCH", path+"?dry_run=true", `{"patch":{"settings":{"max_tokens":100}}}`, core.HeaderReason, "try")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "id") != float64(0) || changesLast(t, srv) != last {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	if got, _ := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply"); got.Version != obj.Version {
		t.Fatalf("the dry run wrote version %d", got.Version)
	}

	_, stderr, code := srv.CLI(t, "op", "set", "support.reply", "--reason", "test")
	if code == 0 || !strings.Contains(stderr, "give at least one of --model, --thinking, --max-tokens, --temperature") {
		t.Fatalf("op set with no setting: exit %d, %s", code, stderr)
	}
	// With no --note the write is made, and its change has no note.
	if _, stderr, code = srv.CLI(t, "op", "set", "support.reply", "--max-tokens", "300"); code != 0 {
		t.Fatalf("op set with no note: exit %d, %s", code, stderr)
	}
	if chs, err := srv.Store.ListChanges(ctx, "demo", core.KindOperation, "support.reply", 0, 1); err != nil || len(chs) != 1 || chs[0].Reason != "" {
		t.Fatalf("op set with no note: newest change %+v, %v; want no note", chs, err)
	}
}

func TestChangesAuditCLI(t *testing.T) {
	srv := servertest.Start(t)
	_, create := changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`))

	out := srv.MustCLI(t, "audit", "revert", fmt.Sprint(create.ID))
	if !strings.Contains(out, "group support was deleted (change ") {
		t.Fatalf("audit revert printed %q", out)
	}
	if _, _, code := srv.CLI(t, "audit", "revert", "abc"); code == 0 {
		t.Fatal("audit revert abc exited 0")
	}

	out = srv.MustCLI(t, "audit", "list", "--limit", "1")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	// The revert was given no note, so its NOTE column holds only the change it reverts.
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "ID") || !strings.HasSuffix(lines[0], "NOTE") ||
		!strings.Contains(lines[1], "group") || !strings.HasSuffix(lines[1], fmt.Sprintf("admin  (revert of %d)", create.ID)) ||
		!strings.HasPrefix(lines[2], "next page: --cursor ") {
		t.Fatalf("audit list printed %q", out)
	}
	cursor := strings.TrimPrefix(lines[2], "next page: --cursor ")
	if next := srv.MustCLI(t, "audit", "list", "--cursor", cursor, "--kind", "group"); !strings.Contains(next, "support") {
		t.Fatalf("the next page printed %q", next)
	}
}

// TestAuditRevertWebhookEndToEnd is acceptance step 5, with the change webhook watching.
func TestAuditRevertWebhookEndToEnd(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	var bodies [][]byte
	var sigs []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies, sigs = append(bodies, b), append(sigs, r.Header.Get(core.HeaderSignature))
		mu.Unlock()
	}))
	defer receiver.Close()
	events := func() ([][]byte, []string) {
		mu.Lock()
		defer mu.Unlock()
		return append([][]byte(nil), bodies...), append([]string(nil), sigs...)
	}

	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2",
		"--thinking-levels", "low,medium,high")
	hook, ok := srv.Parts.Store.(*changehook.Store)
	if !ok {
		t.Fatalf("Parts.Store is %T, want *changehook.Store", srv.Parts.Store)
	}

	// The webhook, signed with a secret.
	resp, body := srv.Do(t, "PUT", "/admin/v1/secrets/hook-secret", `{"value":"s3cret"}`, core.HeaderReason, "sign changes")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("secret: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/settings/project",
		fmt.Sprintf(`{"spec":{"change_webhook_url":%q,"webhook_secret_ref":"hook-secret"}}`, receiver.URL),
		core.HeaderReason, "send changes")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	hook.Wait()
	before, _ := events() // the settings change itself

	// Switch.
	out := srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-2", "--reason", "test")
	if !strings.Contains(out, "operation support.reply is now version") {
		t.Fatalf("op set printed %q", out)
	}
	hook.Wait() // so the switch's event arrives before the revert's
	changesCall(t, srv, "small-2")

	// The audit list shows it, with its reason.
	var list struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	set := list.Changes[0]
	if set.Kind != core.KindOperation || set.Name != "support.reply" || set.Reason != "test" || set.Actor != "admin" {
		t.Fatalf("newest change = %+v", set)
	}
	if human := srv.MustCLI(t, "audit", "list"); !strings.Contains(human, "support.reply") || !strings.Contains(human, "test") {
		t.Fatalf("audit list printed %q", human)
	}

	// Revert puts small-1 back.
	srv.MustCLI(t, "op", "revert", "support.reply")
	changesCall(t, srv, "small-1")
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	var op core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &op); err != nil {
		t.Fatal(err)
	}
	if op.Settings.Model != "small-1" || op.Settings.Thinking != core.ThinkingLow || op.Settings.MaxTokens != 512 {
		t.Fatalf("after revert: %s", obj.Spec)
	}

	// A dry run sends nothing.
	srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-2", "--reason", "try", "--dry-run")
	hook.Wait()

	// Exactly two events since the settings: the switch and its revert, each signed.
	all, allSigs := events()
	got, gotSigs := all[len(before):], allSigs[len(before):]
	if len(got) != 2 {
		t.Fatalf("%d webhook events, want 2", len(got))
	}
	var first, second core.Change
	if err := json.Unmarshal(got[0], &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got[1], &second); err != nil {
		t.Fatal(err)
	}
	if first.ID != set.ID || second.RevertOf == nil || *second.RevertOf != set.ID {
		t.Fatalf("events: %+v then %+v", first, second)
	}
	// The revert was given no note: its event still carries reason, empty.
	if first.Reason != "test" || second.Reason != "" || !strings.Contains(string(got[1]), `"reason":""`) {
		t.Fatalf("the events' notes: %s then %s", got[0], got[1])
	}
	for i, b := range got {
		if gotSigs[i] != changehook.Sign([]byte("s3cret"), b) {
			t.Fatalf("event %d: signature %q", i, gotSigs[i])
		}
	}
}

// changesCall makes one chat call on support.reply and checks the model that served it.
func changesCall(t *testing.T, srv *servertest.Server, want string) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get(core.HeaderModel); got != want {
		t.Fatalf("served by %q, want %q", got, want)
	}
}
