// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// resolveGet sends GET /admin/v1/resolve with the query and returns the response and its body.
func resolveGet(t *testing.T, srv *servertest.Server, query string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "GET", "/admin/v1/resolve?"+query, "")
}

// resolveConfig decodes a 200 answer of GET /admin/v1/resolve.
func resolveConfig(t *testing.T, resp *http.Response, body []byte) core.Resolved {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var res core.Resolved
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return res
}

func TestResolveRoute(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	resp, body := resolveGet(t, srv, "operation=support.reply")
	res := resolveConfig(t, resp, body)
	if res.ModelName != "small-1" || res.Variant != core.DefaultVariant || res.Group != "support" || res.Settings.MaxTokens != 512 ||
		len(res.ConfigHash) != 16 || len(res.Vendors) != 2 || res.Vendors["fake-a"].Adapter != "openai" || res.Vendors["fake-b"].Adapter != "anthropic" {
		t.Fatalf("resolved = %s", body)
	}
	if strings.Contains(string(body), "key_ref") || strings.Contains(string(body), `"headers"`) {
		t.Fatalf("the answer holds a key reference or headers: %s", body)
	}

	// An unknown operation resolves on the caller's model, and a GET registers nothing.
	resp, body = resolveGet(t, srv, "operation=support.new&model=small-1")
	if res := resolveConfig(t, resp, body); res.Group != core.UnsortedGroup || res.ModelName != "small-1" {
		t.Fatalf("unknown operation: %s", body)
	}
	if _, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.new"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GET /admin/v1/resolve registered support.new: %v", err)
	}

	resp, body = resolveGet(t, srv, "")
	wantError(t, resp, body, 400, "invalid", "")
	resp, body = resolveGet(t, srv, "operation=support.reply&type=nope")
	wantError(t, resp, body, 400, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, "type must be one of chat, embedding") {
		t.Fatalf("type message %q", msg)
	}
	resp, body = resolveGet(t, srv, "operation=support.reply&type=embedding")
	wantError(t, resp, body, 400, "invalid", "operation support.reply is a chat operation, not embedding")
	resp, body = resolveGet(t, srv, "operation=support.new&model=small-1&type=embedding")
	wantError(t, resp, body, 400, "invalid", "model small-1 does not serve embedding calls")
	resp, body = resolveGet(t, srv, "operation=support.new&model=nope")
	wantError(t, resp, body, 404, "not_found", "model nope is not registered")
	resp, body = resolveGet(t, srv, "operation=Support%20Reply&model=small-1")
	wantError(t, resp, body, 400, "invalid", "")
	resp, body = resolveGet(t, srv, "operation=support.reply&variant="+strings.Repeat("v", 257))
	wantError(t, resp, body, 400, "invalid", "variant must be at most 256 bytes of plain text")
	resp, body = resolveGet(t, srv, "operation=support.reply&tenant=%ff")
	wantError(t, resp, body, 400, "invalid", "tenant must be at most 256 bytes of plain text")

	// A vendor order set by an override reaches the route, and changes the hash.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/override/b-first",
		`{"spec":{"tenant":"t3","operation":"support.reply","settings":{"vendors":["fake-b","fake-a"]}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put override: %d %s", resp.StatusCode, body)
	}
	resp, body = resolveGet(t, srv, "operation=support.reply&tenant=t3")
	t3 := resolveConfig(t, resp, body)
	if r := t3.Model.Route; len(r) != 2 || len(r[0].Vendors) != 1 || r[0].Vendors[0].Vendor != "fake-b" || r[1].Vendors[0].Vendor != "fake-a" {
		t.Fatalf("tenant t3 route = %+v", r)
	}
	resp, body = resolveGet(t, srv, "operation=support.reply&tenant=t2")
	if t2 := resolveConfig(t, resp, body); t2.ConfigHash == t3.ConfigHash || t2.Model.Route[0].Vendors[0].Vendor != "fake-a" {
		t.Fatalf("tenant t2 %+v has the hash of tenant t3 %s", t2, t3.ConfigHash)
	}

	// The type defaults to the operation's own.
	put(t, srv, "model", "embed-1", `{"types":["embedding"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"e-1"}]}]}`)
	put(t, srv, "group", "docs", `{}`)
	put(t, srv, "operation", "docs.embed", `{"group":"docs","type":"embedding","settings":{"model":"embed-1"}}`)
	resp, body = resolveGet(t, srv, "operation=docs.embed")
	if res := resolveConfig(t, resp, body); res.Type != core.TypeEmbedding || res.ModelName != "embed-1" || res.Group != "docs" {
		t.Fatalf("docs.embed: %s", body)
	}

	// bobr resolve prints the same config.
	out := srv.MustCLI(t, "resolve", "--op", "support.reply", "--json")
	var cli core.Resolved
	if err := json.Unmarshal([]byte(out), &cli); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if cli.ConfigHash != res.ConfigHash || cli.ModelName != "small-1" {
		t.Fatalf("bobr resolve --json: %s; GET answered %+v", out, res)
	}
	out = srv.MustCLI(t, "resolve", "--op", "support.reply", "--tenant", "t3")
	for _, line := range []string{"operation support.reply", "group support", "variant default", "model small-1 (version 1)",
		"thinking low", "max tokens 512", "config hash " + t3.ConfigHash, "vendors fake-b, fake-a"} {
		if !strings.Contains(out, line+"\n") {
			t.Fatalf("bobr resolve: no line %q in\n%s", line, out)
		}
	}
}

// A call that names no operation is served on its own model, as an unsorted call.
func TestResolveCallWithoutOperation(t *testing.T) {
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	srv.RegisterSlice(t, fv, nil)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("status %d, %s %q: %s", resp.StatusCode, core.HeaderModel, resp.Header.Get(core.HeaderModel), body)
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: resp.Header.Get(core.HeaderCallID)})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Operation != "" || rows[0].Group != core.UnsortedGroup || len(rows[0].ConfigHash) != 16 {
		t.Fatalf("rows = %+v", rows)
	}
}

// TestResolutionEndToEnd is acceptance steps 10 and 12: an operation nobody registered is served on the
// caller's model and registered under unsorted, and a tenant pin moves one tenant to another model.
func TestResolutionEndToEnd(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2",
		"--thinking-levels", "low,medium,high")

	// Step 10: twice, a call names an operation the registry has never seen.
	for i := 1; i <= 2; i++ {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions",
			`{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`, core.HeaderOperation, "support.triage")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: status %d: %s", i, resp.StatusCode, body)
		}
		if got := resp.Header.Get(core.HeaderModel); got != "small-1" {
			t.Fatalf("call %d: %s = %q, want small-1", i, core.HeaderModel, got)
		}
	}
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.triage")
	if err != nil {
		t.Fatalf("support.triage was not registered: %v", err)
	}
	var op core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &op); err != nil {
		t.Fatal(err)
	}
	if op.Group != core.UnsortedGroup || op.Type != core.TypeChat || op.Settings.Model != "" {
		t.Fatalf("registered spec = %s", obj.Spec)
	}
	changes, err := srv.Store.ListChanges(ctx, "demo", core.KindOperation, "support.triage", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Actor != registry.RegisterActor || changes[0].ActorKind != "system" ||
		changes[0].Reason != registry.RegisterReason {
		t.Fatalf("changes = %+v, want one by %s", changes, registry.RegisterActor)
	}
	for _, row := range resolveRows(t, srv, "support.triage", 2) {
		if row.Group != core.UnsortedGroup || row.Model != "small-1" || len(row.ConfigHash) != 16 {
			t.Fatalf("row = %+v", row)
		}
	}

	// Step 12: pin tenant t1 to small-2 on support.reply.
	srv.MustCLI(t, "override", "add", "t1-small-2", "--tenant", "t1", "--op", "support.reply", "--model", "small-2")
	for _, c := range []struct{ tenant, want string }{{"t1", "small-2"}, {"t2", "small-1"}} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions",
			`{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
			core.HeaderOperation, "support.reply", core.HeaderTenant, c.tenant)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tenant %s: status %d: %s", c.tenant, resp.StatusCode, body)
		}
		if got := resp.Header.Get(core.HeaderModel); got != c.want {
			t.Fatalf("tenant %s: served by %q, want %q", c.tenant, got, c.want)
		}
	}
	rows := resolveRows(t, srv, "support.reply", 2)
	if rows[0].Tenant == rows[1].Tenant || rows[0].ConfigHash == rows[1].ConfigHash {
		t.Fatalf("rows: tenants %q %q, config hashes %q %q", rows[0].Tenant, rows[1].Tenant, rows[0].ConfigHash, rows[1].ConfigHash)
	}

	// The override commands: a bad spec is refused, list shows the pin, delete removes it.
	_, stderr, code := srv.CLI(t, "override", "add", "bad", "--op", "support.reply", "--model", "small-2")
	if code == 0 || !strings.Contains(stderr, "error: invalid:") {
		t.Fatalf("override with no tenant or entity: exit %d, stderr %q", code, stderr)
	}
	out := srv.MustCLI(t, "override", "list")
	if !strings.Contains(out, "t1-small-2") || !strings.Contains(out, "operation support.reply") || !strings.Contains(out, `{"model":"small-2"}`) ||
		strings.Contains(out, "bad") {
		t.Fatalf("override list:\n%s", out)
	}
	if out := srv.MustCLI(t, "override", "delete", "t1-small-2"); !strings.Contains(out, "override t1-small-2 was deleted") {
		t.Fatalf("override delete: %s", out)
	}
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderTenant, "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("tenant t1 after the delete: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}
}

// resolveRows returns the ledger rows of the operation, newest first, and fails unless there are n.
func resolveRows(t *testing.T, srv *servertest.Server, operation string, n int) []core.CallRow {
	t.Helper()
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{Operation: operation})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != n {
		t.Fatalf("%d ledger rows of %s, want %d", len(rows), operation, n)
	}
	return rows
}
