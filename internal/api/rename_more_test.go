// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// liveSpec is GET /admin/v1/objects/{kind}/{name} as text, which holds the spec as compact JSON.
func liveSpec(t *testing.T, srv *servertest.Server, kind, name string) string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/"+kind+"/"+name, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
	return string(body)
}

// TestRenameVendorEverywhere: a renamed vendor is named by every route, budget and alert filter that named it, keeps
// its key where key_ref points, and serves calls under the new name. Its old name is no vendor any more.
func TestRenameVendorEverywhere(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	routePut(t, srv, "budget", "vendor-month", `{"match":{"vendor":["fake-a"]},"limit":100}`)
	routePut(t, srv, "budget", "by-vendor", `{"split_by":["vendor"],"limit":10,"bucket_limits":{"fake-a":50}}`)
	routePut(t, srv, "alert", "vendor-errors", `{"measure":"errors","where":"vendor:fake-a","window":"5m","condition":{"op":">=","value":3}}`)
	code, ans, raw := rename(t, srv, "vendor", "fake-a", "fake-c", "")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Title != "Rename vendor fake-a to fake-c" {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if ans.Changes[0].Kind != core.KindVendor || ans.Changes[0].Name != "fake-c" || ans.Changes[0].RenamedFrom != "fake-a" {
		t.Fatalf("the rename's own change comes first: %s", raw)
	}
	if got := liveSpec(t, srv, "model", "small-1"); !strings.Contains(got, `"vendor":"fake-c"`) || strings.Contains(got, `"vendor":"fake-a"`) {
		t.Fatalf("model after the rename: %s", got)
	}
	if got := liveSpec(t, srv, "budget", "vendor-month"); !strings.Contains(got, `"vendor":["fake-c"]`) ||
		!strings.Contains(got, `"former_names":{"vendor":{"fake-a":"fake-c"}}`) {
		t.Fatalf("budget after the rename: %s", got)
	}
	if got := liveSpec(t, srv, "budget", "by-vendor"); !strings.Contains(got, `"bucket_limits":{"fake-c":50}`) {
		t.Fatalf("budget split by vendor after the rename: %s", got)
	}
	if got := liveSpec(t, srv, "alert", "vendor-errors"); !strings.Contains(got, `"where":"vendor:fake-c"`) {
		t.Fatalf("alert after the rename: %s", got)
	}
	// The key stays in the secret key_ref names, which the fake vendor demands.
	if got := liveSpec(t, srv, "vendor", "fake-c"); !strings.Contains(got, `"key_ref":"fake-a"`) {
		t.Fatalf("vendor after the rename: %s", got)
	}
	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-c" {
		t.Fatalf("call after the rename: %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	// A write that names the old name names a vendor that does not exist.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/model/small-9",
		`{"spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}}`, core.HeaderReason, "old name")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "routes to vendor fake-a, which does not exist") {
		t.Fatalf("a model on the old vendor name: %d %s", resp.StatusCode, body)
	}
}

// TestRenameBudgetKeepsSpend: a renamed budget shows the spend it had at once, counts it again from the ledger to the
// same amount, and keeps counting under the new name; its old name is no budget.
func TestRenameBudgetKeepsSpend(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	putBudget(t, srv, "support-month", `{"match":{"operation":["support.metered"]},"limit":100}`)
	srv.WaitBudgetState(t)
	if resp, body := budgetCall(t, srv, "support.metered", "metered-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	srv.Settle(t)
	if code, spent := budgetSpent(t, srv, "support-month"); code != http.StatusOK || spent != 1 {
		t.Fatalf("before the rename: %d spent %g", code, spent)
	}
	if code, _, raw := rename(t, srv, "budget", "support-month", "help-month", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if code, _ := budgetSpent(t, srv, "support-month"); code != http.StatusNotFound {
		t.Fatalf("the old name still answers: %d", code)
	}
	if code, spent := budgetSpent(t, srv, "help-month"); code != http.StatusOK || spent != 1 {
		t.Fatalf("right after the rename: %d spent %g", code, spent)
	}
	if resp, body := srv.Do(t, "POST", "/admin/v1/budgets/help-month/recount", "", core.HeaderReason, "recount"); resp.StatusCode != http.StatusOK {
		t.Fatalf("recount: %d %s", resp.StatusCode, body)
	}
	if _, spent := budgetSpent(t, srv, "help-month"); spent != 1 {
		t.Fatalf("after the recount: spent %g", spent)
	}
	srv.WaitBudgetState(t)
	if resp, body := budgetCall(t, srv, "support.metered", "metered-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("second call: %d %s", resp.StatusCode, body)
	}
	srv.Settle(t)
	if _, spent := budgetSpent(t, srv, "help-month"); spent != 2 {
		t.Fatalf("after a call under the new name: spent %g", spent)
	}
}

// TestRenameBudgetQuotaNames: a quota's budget is named after its caller or tenant, so it is not renamed, and no
// budget takes a name kept for quotas.
func TestRenameBudgetQuotaNames(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	routePut(t, srv, "budget", "support-month", `{"limit":100}`)
	routePut(t, srv, "budget", "quota.caller.ci-bot", `{"match":{"caller":["ci-bot"]},"limit":5,"hard":true}`)
	for _, tc := range []struct{ name, to, want string }{
		{"quota.caller.ci-bot", "ci-month", "budget quota.caller.ci-bot is a quota, named after its caller or tenant; it cannot be renamed"},
		{"support-month", "quota.caller.helper", `budget names that start with \"quota.\" are kept for quotas; pick another name`},
	} {
		if code, _, raw := rename(t, srv, "budget", tc.name, tc.to, ""); code != http.StatusBadRequest || !strings.Contains(raw, tc.want) {
			t.Errorf("rename %s to %s: %d %s", tc.name, tc.to, code, raw)
		}
	}
}

// TestRenameAlertAndRateLimit: an alert renames alone; a rate limit renames with the route entries that name it.
func TestRenameAlertAndRateLimit(t *testing.T) {
	srv, _, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")
	routePut(t, srv, "alert", "errors", `{"measure":"errors","window":"5m","condition":{"op":">=","value":3}}`)
	code, ans, raw := rename(t, srv, "alert", "errors", "support-errors", "")
	if code != http.StatusOK || ans.ChangeSet != nil || len(ans.Changes) != 1 {
		t.Fatalf("rename alert: %d %s", code, raw)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/alert/errors", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("old alert name: %d", resp.StatusCode)
	}
	liveSpec(t, srv, "alert", "support-errors")
	code, ans, raw = rename(t, srv, "rate_limit", "per-entry", "per-route", "")
	if code != http.StatusOK || len(ans.Changes) != 2 {
		t.Fatalf("rename rate limit: %d %s", code, raw)
	}
	if got := liveSpec(t, srv, "model", "small-1"); !strings.Contains(got, `"rate_limit":"per-route"`) {
		t.Fatalf("model after the rate limit rename: %s", got)
	}
}

// TestRenameRewritesFiltersAndBucketLimits: an operation rename reaches the alert filters that name it, by its alias
// too, and the bucket_limits keys of a budget and a rate limit split by operation, in one change set. A prefix value
// and another key stay as written.
func TestRenameRewritesFiltersAndBucketLimits(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	routePut(t, srv, "alert", "reply-errors", `{"measure":"errors","where":"op:support.reply,support.classify -model:small-1","window":"5m","condition":{"op":">=","value":3}}`)
	routePut(t, srv, "alert", "support-errors", `{"measure":"errors","where":"operation:support.*","window":"5m","condition":{"op":">=","value":3}}`)
	routePut(t, srv, "budget", "per-op", `{"split_by":["operation"],"limit":10,"bucket_limits":{"support.reply":50}}`)
	routePut(t, srv, "rate_limit", "per-op", `{"split_by":["operation"],"rpm":100,"bucket_limits":{"support.reply":5}}`)
	code, ans, raw := rename(t, srv, "operation", "support.reply", "support.answer", "")
	if code != http.StatusOK || ans.ChangeSet == nil {
		t.Fatalf("rename: %d %s", code, raw)
	}
	changed := map[string]bool{}
	for _, c := range ans.Changes {
		changed[string(c.Kind)+" "+c.Name] = true
	}
	for _, k := range []string{"alert reply-errors", "budget per-op", "rate_limit per-op"} {
		if !changed[k] {
			t.Fatalf("%s is not in the set: %s", k, raw)
		}
	}
	if changed["alert support-errors"] {
		t.Fatalf("an alert with a prefix value changed: %s", raw)
	}
	if got := liveSpec(t, srv, "alert", "reply-errors"); !strings.Contains(got, `"where":"op:support.answer,support.classify -model:small-1"`) {
		t.Fatalf("alert where: %s", got)
	}
	if got := liveSpec(t, srv, "budget", "per-op"); !strings.Contains(got, `"bucket_limits":{"support.answer":50}`) {
		t.Fatalf("budget bucket_limits: %s", got)
	}
	if got := liveSpec(t, srv, "rate_limit", "per-op"); !strings.Contains(got, `"bucket_limits":{"support.answer":5}`) {
		t.Fatalf("rate limit bucket_limits: %s", got)
	}
	// The undo puts the filter back as it was.
	if code, _, raw := undo(t, srv, ans.ChangeSet.ID, ""); code != http.StatusOK {
		t.Fatalf("undo: %d %s", code, raw)
	}
	if got := liveSpec(t, srv, "alert", "reply-errors"); !strings.Contains(got, `"where":"op:support.reply,support.classify -model:small-1"`) {
		t.Fatalf("alert where after the undo: %s", got)
	}
}

// TestRenameVendorTenantKeysAPI: a vendor that holds a live tenant key answers conflict, on a dry run too, and stays.
func TestRenameVendorTenantKeysAPI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if _, err := srv.Store.Pool().Exec(context.Background(), `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		VALUES ('tk1', 'demo', 't-acme', 'fake-a', '\x01'::bytea, 'sk-...a', 'ok', 'admin'),
		       ('tk2', 'demo', 't-nimbus', 'fake-a', '\x01'::bytea, 'sk-...b', 'ok', 'admin')`); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"dry_run=true", ""} {
		code, _, raw := rename(t, srv, "vendor", "fake-a", "fake-c", query)
		if code != http.StatusConflict || !strings.Contains(raw,
			"vendor fake-a holds 2 tenant keys, each sealed to the vendor's name; revoke them, rename the vendor, then add them again under the new name") {
			t.Fatalf("rename %q: %d %s", query, code, raw)
		}
	}
	liveSpec(t, srv, "vendor", "fake-a")
}

// TestRenameModelLeavesVendorModel: a model's name and its vendors' model ids are different names that may read
// alike. A model rename rewrites model: in an alert filter, and leaves vendor_model: and the route's vendor_model
// as written.
func TestRenameModelLeavesVendorModel(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	routePut(t, srv, "alert", "small-errors", `{"measure":"errors","where":"model:small-1 vendor_model:small-1","window":"5m","condition":{"op":">=","value":3}}`)
	before := liveSpec(t, srv, "model", "small-1")
	if !strings.Contains(before, `"vendor_model":"small-1"`) {
		t.Fatalf("the slice's route names no vendor model small-1: %s", before)
	}
	if code, _, raw := rename(t, srv, "model", "small-1", "small-2", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if got := liveSpec(t, srv, "alert", "small-errors"); !strings.Contains(got, `"where":"model:small-2 vendor_model:small-1"`) {
		t.Fatalf("alert after the rename: %s", got)
	}
	if got := liveSpec(t, srv, "model", "small-2"); strings.Count(got, `"vendor_model":"small-1"`) != strings.Count(before, `"vendor_model":"small-1"`) {
		t.Fatalf("the route's vendor models changed: %s, was %s", got, before)
	}
}

// TestRenameAlertFilterChangeKey: a change key may write alerts, so its rename of an operation an alert filters on
// rewrites the filter in the same set, with the key's on-behalf-of, and needs no admin.
func TestRenameAlertFilterChangeKey(t *testing.T) {
	srv := renameSlice(t)
	routePut(t, srv, "alert", "sort-errors", `{"measure":"errors","where":"op:support.classify","window":"5m","condition":{"op":">=","value":3}}`)
	keys := rolesKeys(t, srv)
	resp, got := srv.Do(t, "POST", "/admin/v1/objects/operation/support.classify/rename", `{"to":"support.sort"}`,
		rolesAs(keys[core.RoleChange], core.HeaderReason, "clearer name")...)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), `"kind":"alert","name":"sort-errors"`) {
		t.Fatalf("a change key renamed an operation an alert filters on: %d %s", resp.StatusCode, got)
	}
	if got := liveSpec(t, srv, "alert", "sort-errors"); !strings.Contains(got, `"where":"op:support.sort"`) {
		t.Fatalf("alert after the rename: %s", got)
	}
}
