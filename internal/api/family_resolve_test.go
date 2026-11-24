// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// familySlice is the slice with model swift-2 (catalog acme/swift-2), family swift on it, support.reply naming the
// family and support.pinned naming the model.
func familySlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv, fv := slice(t)
	srv.MustCLI(t, "model", "add", "swift-2", "--tier", "fake-a", "--catalog", "acme/swift-2", "--price-input", "2", "--price-output", "8",
		"--thinking-levels", "low,medium,high")
	srv.MustCLI(t, "set", "family", "swift", "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}`, "--reason", "r")
	srv.MustCLI(t, "op", "set", "support.reply", "--model", "swift", "--reason", "r")
	srv.MustCLI(t, "op", "add", "support.pinned", "--group", "support", "--model", "swift-2")
	return srv, fv
}

// familyCalls makes n chat calls to op, each answered 200 with X-Bobr-Model model.
func familyCalls(t *testing.T, srv *servertest.Server, op string, n int, model string) {
	t.Helper()
	for range n {
		resp, body := chat(t, srv, sayHi, core.HeaderOperation, op)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != model {
			t.Fatalf("%s: %d %s=%q: %s", op, resp.StatusCode, core.HeaderModel, resp.Header.Get(core.HeaderModel), body)
		}
	}
}

// familyRows returns the rows of op's calls, newest first.
func familyRows(t *testing.T, srv *servertest.Server, op string) []core.CallRow {
	t.Helper()
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{Operation: op})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestFamilyFollowEndToEnd(t *testing.T) {
	srv, fv := familySlice(t)
	familyCalls(t, srv, "support.reply", 3, "swift-2")
	familyCalls(t, srv, "support.pinned", 3, "swift-2")

	for _, c := range []struct{ op, family string }{{"support.reply", "swift"}, {"support.pinned", ""}} {
		rows := familyRows(t, srv, c.op)
		if len(rows) != 3 {
			t.Fatalf("%s: %d rows", c.op, len(rows))
		}
		for _, r := range rows {
			if r.Status != "ok" || r.Model != "swift-2" || r.Family != c.family || r.CatalogModel != "acme/swift-2" {
				t.Fatalf("%s row: model %q family %q catalog model %q status %q", c.op, r.Model, r.Family, r.CatalogModel, r.Status)
			}
		}
	}
	for _, req := range fv.Requests() {
		var sent struct{ Model string }
		if err := json.Unmarshal(req.Body, &sent); err != nil || sent.Model != "swift-2" {
			t.Fatalf("the fake vendor got model %q: %v", sent.Model, err)
		}
	}

	// The family moves: an operation naming it follows, one naming the model stays.
	srv.MustCLI(t, "model", "add", "swift-3", "--tier", "fake-a", "--catalog", "acme/swift-3", "--price-input", "2", "--price-output", "8",
		"--thinking-levels", "low,medium,high")
	srv.MustCLI(t, "set", "family", "swift", "--patch", `{"current": "swift-3"}`, "--reason", "r")
	familyCalls(t, srv, "support.reply", 1, "swift-3")
	familyCalls(t, srv, "support.pinned", 1, "swift-2")
	if r := familyRows(t, srv, "support.reply")[0]; r.Model != "swift-3" || r.Family != "swift" || r.CatalogModel != "acme/swift-3" {
		t.Fatalf("support.reply after the move: model %q family %q catalog model %q", r.Model, r.Family, r.CatalogModel)
	}
	if r := familyRows(t, srv, "support.pinned")[0]; r.Model != "swift-2" || r.Family != "" {
		t.Fatalf("support.pinned after the move: model %q family %q", r.Model, r.Family)
	}
}

func TestFamilyResolveRoute(t *testing.T) {
	srv, _ := familySlice(t)
	resp, body := resolveGet(t, srv, "operation=support.reply")
	res := resolveConfig(t, resp, body)
	if res.ModelName != "swift-2" || res.Settings.Model != "swift-2" || res.Model.Family != "swift" || res.Model.Catalog != "acme/swift-2" {
		t.Fatalf("resolved = %s", body)
	}
	if v := decode(t, body); at(v, "model", "family") != "swift" {
		t.Fatalf("model.family = %v", at(v, "model", "family"))
	}
}

func TestFamilyEmbeddingE2E(t *testing.T) {
	srv, fv := familySlice(t)
	const refused = "embedding operations name a model, not a family"
	if _, stderr, code := srv.CLI(t, "op", "add", "support.embed", "--group", "support", "--type", "embedding", "--model", "swift"); code == 0 ||
		!strings.Contains(stderr, refused) {
		t.Fatalf("op add support.embed: exit %d, stderr %q", code, stderr)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.embed",
		`{"spec":{"group":"support","type":"embedding","settings":{"model":"swift"}}}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "operation support.embed: "+refused) {
		t.Fatalf("message %q", msg)
	}

	sent := len(fv.Requests())
	resp, body = srv.Do(t, "POST", "/v1/embeddings", `{"model": "swift", "input": "hi"}`, core.HeaderOperation, "docs.vectors")
	wantOpenAIError(t, resp, body, http.StatusBadRequest, "invalid", refused)
	if n := len(fv.Requests()); n != sent {
		t.Fatalf("the vendor got %d requests", n-sent)
	}
}

func TestFamilyDeleteWhileNamed(t *testing.T) {
	srv, _ := familySlice(t)
	_, stderr, code := srv.CLI(t, "delete", "family", "swift", "--reason", "r")
	if code == 0 || !strings.Contains(stderr, "family swift is still used by operation support.reply") {
		t.Fatalf("delete family swift: exit %d, stderr %q", code, stderr)
	}
	resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/family/swift", "", core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusConflict, "conflict", "family swift is still used by operation support.reply")
}
