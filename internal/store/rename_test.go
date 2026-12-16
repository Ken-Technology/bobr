// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func objPut(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

func renamePut(kind core.Kind, from, to, spec string) core.PutObject {
	p := objPut(kind, to, spec)
	p.RenameFrom = from
	return p
}

func renameStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	ctx := context.Background()
	for _, p := range []core.PutObject{objPut(core.KindGroup, "support", `{}`), objPut(core.KindGroup, "billing", `{}`)} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	// Three versions of group support.
	for _, spec := range []string{`{"owners":["a@example.com"]}`, `{"owners":["b@example.com"]}`} {
		if _, _, err := st.Put(ctx, objPut(core.KindGroup, "support", spec)); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestRenameMovesObjectAndHistory(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	_, changes, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "support", "help", `{"owners":["b@example.com"]}`)})
	if err != nil || len(changes) != 1 || changes[0].Name != "help" || changes[0].RenamedFrom != "support" || changes[0].Version != 4 {
		t.Fatalf("rename: %+v %v", changes, err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "support"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the old name still holds an object: %v", err)
	}
	obj, err := st.GetObject(ctx, "demo", core.KindGroup, "help")
	if err != nil || obj.Version != 4 {
		t.Fatalf("help: %+v %v", obj, err)
	}
	hist, err := st.ListChanges(ctx, "demo", core.KindGroup, "help", 0, 50)
	if err != nil || len(hist) != 4 || hist[3].Version != 1 {
		t.Fatalf("history under the new name: %d %v", len(hist), err)
	}
	if old, _ := st.ListChanges(ctx, "demo", core.KindGroup, "support", 0, 50); len(old) != 0 {
		t.Fatalf("%d changes left under the old name", len(old))
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if cur, ok := snap.FormerNames.Current(core.KindGroup, "support"); !ok || cur != "help" {
		t.Fatalf("former name: %q %v", cur, ok)
	}
	// Renamed back: allowed, and support is live again.
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "help", "support", `{"owners":["b@example.com"]}`)}); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	if obj, err := st.GetObject(ctx, "demo", core.KindGroup, "support"); err != nil || obj.Version != 5 {
		t.Fatalf("support after the rename back: %+v %v", obj, err)
	}
}

func TestRenameRefusals(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	for _, tc := range []struct {
		in   core.PutObject
		is   error
		want string
	}{
		{renamePut(core.KindGroup, "ghost", "help", `{}`), core.ErrNotFound, "group ghost does not exist"},
		{renamePut(core.KindGroup, "support", "billing", `{}`), core.ErrConflict, "group billing already exists"},
		{renamePut(core.KindGroup, "support", "support", `{}`), core.ErrInvalid, "group support is already named support"},
	} {
		if _, _, err := st.PutMany(ctx, []core.PutObject{tc.in}); !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s -> %s: %v, want %q", tc.in.RenameFrom, tc.in.Name, err, tc.want)
		}
	}
	// A name deleted before keeps its history: it cannot be taken by a rename.
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "billing", Delete: true, Reason: "t", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "support", "billing", `{}`)}); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "group billing was deleted, and its history keeps the name; pick another name") {
		t.Fatalf("deleted name: %v", err)
	}
	// A former name of another live object cannot be taken.
	if _, _, err := st.Put(ctx, objPut(core.KindGroup, "sales", `{}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "sales", "deals", `{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "support", "sales", `{}`)}); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "group sales is a former name of group deals, and calls to it run there; pick another name") {
		t.Fatalf("former name of another object: %v", err)
	}
	// One batch cannot rename an object and write its old name too.
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "support", "help", `{}`), objPut(core.KindGroup, "support", `{}`)}); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "group support is written twice in one batch") {
		t.Fatalf("rename and write the old name: %v", err)
	}
	// A rename that leaves a name pointing nowhere is refused: the batch's end state no longer holds the old name.
	if _, _, err := st.Put(ctx, objPut(core.KindOperation, "support.reply", `{"group":"support","type":"chat"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "support", "help", `{}`)}); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "group support is still used by operation support.reply") {
		t.Fatalf("rename of a group still named: %v", err)
	}
	// Nothing above was written: support keeps its name and its version.
	if obj, err := st.GetObject(ctx, "demo", core.KindGroup, "support"); err != nil || obj.Version != 3 {
		t.Fatalf("support after the refusals: %+v %v", obj, err)
	}
}

func TestCreateUnderFormerName(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindGroup, "support", "help", `{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, objPut(core.KindGroup, "support", `{}`)); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "group support is a former name of group help, and calls to it run there; pick another name") {
		t.Fatalf("create under a former name: %v", err)
	}
	// A model and a family answer to one name: a family may not take a model's former name either.
	pst := privStore(t)
	if _, _, err := pst.PutMany(ctx, []core.PutObject{renamePut(core.KindModel, "alt-1", "alt-2", privModel("fake-a"))}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pst.Put(ctx, privPut(core.KindFamily, "alt-1", `{"catalog_family":"acme/alt","current":"alt-2"}`)); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "model alt-1 is a former name of model alt-2") {
		t.Fatalf("a family under a model's former name: %v", err)
	}
	// Once help is gone, support is free again.
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "help", Delete: true, Reason: "t", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, objPut(core.KindGroup, "support", `{}`)); err != nil {
		t.Fatalf("create once the current object is gone: %v", err)
	}
}

func TestRenameMovesSideState(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share, saving_usd_day, active, created_at)
		VALUES ('demo', 'support.reply', 'default', '{}', 0.5, 1, true, now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO picks (project, operation, group_name, model, set_by)
		VALUES ('demo', 'support.reply', '', 'small-1', 'admin'), ('demo', '', 'support', 'small-1', 'admin')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, objPut(core.KindOperation, "support.reply", `{"group":"support","type":"chat"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindOperation, "support.reply", "support.answer", `{"group":"support","type":"chat"}`)}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM cache_plans WHERE project = 'demo' AND operation = 'support.answer' AND active`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the active cache plan did not move: %d %v", n, err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM picks WHERE project = 'demo' AND operation = 'support.answer'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the operation's pick did not move: %d %v", n, err)
	}
	// A dry run moves nothing.
	dry := renamePut(core.KindOperation, "support.answer", "support.triage", `{"group":"support","type":"chat"}`)
	dry.DryRun = true
	if _, changes, err := st.PutMany(ctx, []core.PutObject{dry}); err != nil || len(changes) != 1 || changes[0].ID != 0 {
		t.Fatalf("dry run: %+v %v", changes, err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM picks WHERE project = 'demo' AND operation = 'support.answer'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the dry run moved the pick: %d %v", n, err)
	}
	// A group's picks move with the group.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		renamePut(core.KindGroup, "support", "help", `{"owners":["b@example.com"]}`),
		objPut(core.KindOperation, "support.answer", `{"group":"help","type":"chat"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM picks WHERE project = 'demo' AND group_name = 'help'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the group's pick did not move: %d %v", n, err)
	}
}

// TestRenameIsNoLoosening: the checks that compare a batch's state before and after by name read a rename as the
// same object under a new name, so a change key may rename an operation that requires zdr, and a model keeps a
// stored value its checks only let a write carry over.
func TestRenameIsNoLoosening(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	asChange := func(p core.PutObject) core.PutObject {
		p.ActorRole = core.RoleChange
		return p
	}
	op := renamePut(core.KindOperation, "support.private", "support.secret",
		`{"group":"support","type":"chat","settings":{"model":"private-1","privacy":{"zdr":true}}}`)
	if _, _, err := st.PutMany(ctx, []core.PutObject{asChange(op)}); err != nil {
		t.Fatalf("a change key renames an operation that requires zdr: %v", err)
	}
	// Deleting it still loosens: the rename did not open a way around the rule.
	del := privPut(core.KindOperation, "support.secret", ``)
	del.Delete = true
	if _, _, err := st.Put(ctx, asChange(del)); !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("a change key deletes the renamed operation: %v, want forbidden", err)
	}

	// A first_token_ms above timeout_ms that the model already holds, as a catalog pass may leave it.
	spec := `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"fake-a-m","timeout_ms":1000,"first_token_ms":2000}]}]}`
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = $1 WHERE project = 'demo' AND kind = 'model' AND name = 'alt-1'`,
		spec); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, privPut(core.KindModel, "alt-2", spec)); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a new model with first_token_ms above timeout_ms: %v, want invalid", err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindModel, "alt-1", "alt-2", spec)}); err != nil {
		t.Fatalf("rename a model that keeps its stored timeouts: %v", err)
	}
}

// TestRenameRefusesAliasClash: a model renamed onto a name another model holds as an alias is refused as a create of
// that name is, since a call naming it would mean two models.
func TestRenameRefusesAliasClash(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	model := func(name, aliases string) core.PutObject {
		return objPut(core.KindModel, name, `{"types":["chat"],"aliases":`+aliases+`,"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)
	}
	for _, p := range []core.PutObject{model("swift-3", `["fast"]`), model("solo-1", `[]`)} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	_, _, err := st.Put(ctx, model("fast", `[]`))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "alias fast is already model fast's name") {
		t.Fatalf("a create onto an alias: %v, want invalid", err)
	}
	moved := renamePut(core.KindModel, "solo-1", "fast", `{"types":["chat"],"aliases":[],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)
	if _, _, err := st.PutMany(ctx, []core.PutObject{moved}); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "alias fast is already model fast's name") {
		t.Fatalf("a rename onto another model's alias: %v, want invalid", err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindModel, "solo-1"); err != nil {
		t.Fatalf("the refused rename moved solo-1: %v", err)
	}
	// A problem the model already had, a route to a vendor that is gone, is the same problem under the new name.
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,vendor}', '"ghost"')
		WHERE project = 'demo' AND kind = 'model' AND name = 'solo-1'`); err != nil {
		t.Fatal(err)
	}
	ghost := renamePut(core.KindModel, "solo-1", "solo-2", `{"types":["chat"],"aliases":[],"route":[{"vendors":[{"vendor":"ghost","vendor_model":"a-1"}]}]}`)
	if _, _, err := st.PutMany(ctx, []core.PutObject{ghost}); err != nil {
		t.Fatalf("a rename of a model with a problem it already had: %v", err)
	}
}

// TestRenameModelMovesPicks: a model's stored picks move with it; a pick of another model stays.
func TestRenameModelMovesPicks(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	if _, _, err := st.Put(ctx, objPut(core.KindModel, "solo-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO picks (project, operation, model, set_by)
		VALUES ('demo', 'support.reply', 'solo-1', 'admin'), ('demo', 'support.other', 'small-1', 'admin')`); err != nil {
		t.Fatal(err)
	}
	moved := renamePut(core.KindModel, "solo-1", "solo-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)
	if _, _, err := st.PutMany(ctx, []core.PutObject{moved}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.Pool().Query(ctx, `SELECT operation, model FROM picks WHERE project = 'demo' ORDER BY operation`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var op, m string
		if err := rows.Scan(&op, &m); err != nil {
			t.Fatal(err)
		}
		got = append(got, op+"="+m)
	}
	if strings.Join(got, ",") != "support.other=small-1,support.reply=solo-2" {
		t.Fatalf("picks after the rename: %v", got)
	}
}

// TestRenameMovesVendorBudgetAlertState: a vendor, a budget and an alert each take their live state to the new name.
// A budget's spend moves, and its budget_defs rows are dropped, so the recount job counts it once from the ledger.
func TestRenameMovesVendorBudgetAlertState(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	const vendorSpec = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	const budgetSpec = `{"limit":100}`
	const alertSpec = `{"measure":"errors","window":"5m","condition":{"op":">=","value":3}}`
	for _, p := range []core.PutObject{objPut(core.KindVendor, "fake-a", vendorSpec), objPut(core.KindBudget, "support-month", budgetSpec),
		objPut(core.KindAlert, "errors", alertSpec)} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("put %s %s: %v", p.Kind, p.Name, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO vendor_capacity (credential, vendor_model, node, project, vendor) VALUES ('c1', 'a-1', 'n1', 'demo', 'fake-a')`,
		`INSERT INTO vendor_holds (project, vendor, key_id, reason, held_until) VALUES ('demo', 'fake-a', '', 'test', now() + interval '1 hour')`,
		`INSERT INTO vendor_bills (project, vendor, day, amount_usd) VALUES ('demo', 'fake-a', current_date, 3)`,
		`INSERT INTO vendor_listings (project, vendor, vendor_model, first_seen, last_seen) VALUES ('demo', 'fake-a', 'a-1', now(), now())`,
		`INSERT INTO tenant_keys (id, project, tenant, vendor, hint, verified, created_by) VALUES ('tk1', 'demo', 't-acme', 'fake-a', 'sk-...a', 'ok', 'admin')`,
		`INSERT INTO cache_calibrations (project, vendor, vendor_model, replicas, stickiness, error, calls, window_start, window_end, computed_at)
			VALUES ('demo', 'fake-a', 'a-1', 2, 0.5, 0.1, 10, now() - interval '1 hour', now(), now())`,
		`INSERT INTO budget_defs (project, budget, def_hash) VALUES ('demo', 'support-month', 'h1')`,
		`INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent) VALUES ('demo', 'support-month', 'h1', date_trunc('month', now()), '', 5)`,
		`INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, expires_at)
			VALUES ('demo', 'support-month', 'h1', date_trunc('month', now()), '', 'n1', now() + interval '1 minute')`,
		`INSERT INTO budget_alerts (project, budget, def_hash, window_start, kind, payload) VALUES ('demo', 'support-month', 'h1', date_trunc('month', now()), 'threshold', '{}')`,
		`INSERT INTO alert_states (project, alert, series, state, since) VALUES ('demo', 'errors', '', 'firing', now())`,
		`INSERT INTO alert_events (project, alert, series, from_state, to_state, at) VALUES ('demo', 'errors', '', 'ok', 'firing', now())`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, p := range []core.PutObject{renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec),
		renamePut(core.KindBudget, "support-month", "help-month", budgetSpec), renamePut(core.KindAlert, "errors", "support-errors", alertSpec)} {
		if _, _, err := st.PutMany(ctx, []core.PutObject{p}); err != nil {
			t.Fatalf("rename %s %s: %v", p.Kind, p.RenameFrom, err)
		}
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := st.Pool().QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM vendor_capacity WHERE project = 'demo' AND vendor = 'fake-c'`:                     1,
		`SELECT count(*) FROM vendor_holds WHERE project = 'demo' AND vendor = 'fake-c'`:                        1,
		`SELECT count(*) FROM vendor_bills WHERE project = 'demo' AND vendor = 'fake-c'`:                        1,
		`SELECT count(*) FROM vendor_listings WHERE project = 'demo' AND vendor = 'fake-c'`:                     1,
		`SELECT count(*) FROM tenant_keys WHERE project = 'demo' AND vendor = 'fake-c'`:                         1,
		`SELECT count(*) FROM cache_calibrations WHERE project = 'demo' AND vendor = 'fake-c'`:                  1,
		`SELECT count(*) FROM vendor_holds WHERE project = 'demo' AND vendor = 'fake-a'`:                        0,
		`SELECT count(*) FROM budget_spend WHERE project = 'demo' AND budget = 'help-month' AND spent = 5`:      1,
		`SELECT count(*) FROM budget_spend WHERE project = 'demo' AND budget = 'support-month'`:                 0,
		`SELECT count(*) FROM budget_leases WHERE project = 'demo' AND budget = 'help-month'`:                   1,
		`SELECT count(*) FROM budget_alerts WHERE project = 'demo' AND budget = 'help-month'`:                   1,
		`SELECT count(*) FROM budget_defs WHERE project = 'demo' AND budget IN ('support-month', 'help-month')`: 0,
		`SELECT count(*) FROM alert_states WHERE project = 'demo' AND alert = 'support-errors'`:                 1,
		`SELECT count(*) FROM alert_events WHERE project = 'demo' AND alert = 'support-errors'`:                 1,
		`SELECT count(*) FROM alert_events WHERE project = 'demo' AND alert = 'errors'`:                         0,
	} {
		if got := count(q); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
}

// TestRenameVendorWithTenantKeys: a tenant key is sealed to its vendor's name, so a vendor that holds one that is not
// revoked is not renamed, dry run or not. Once the key is revoked it holds nothing sealed, and the vendor renames.
func TestRenameVendorWithTenantKeys(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	const vendorSpec = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	if _, _, err := st.Put(ctx, objPut(core.KindVendor, "fake-a", vendorSpec)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		VALUES ('tk1', 'demo', 't-acme', 'fake-a', '\x01'::bytea, 'sk-...a', 'ok', 'admin')`); err != nil {
		t.Fatal(err)
	}
	dry := renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec)
	dry.DryRun = true
	for _, p := range []core.PutObject{dry, renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec)} {
		_, _, err := st.PutMany(ctx, []core.PutObject{p})
		if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(),
			"vendor fake-a holds 1 tenant key, each sealed to the vendor's name; revoke them, rename the vendor, then add them again under the new name") {
			t.Fatalf("dry run %v: %v", p.DryRun, err)
		}
	}
	// Two keys say so.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		VALUES ('tk2', 'demo', 't-nimbus', 'fake-a', '\x01'::bytea, 'sk-...b', 'ok', 'admin')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec)}); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "vendor fake-a holds 2 tenant keys, each sealed") {
		t.Fatalf("two keys: %v", err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindVendor, "fake-a"); err != nil {
		t.Fatalf("the refused rename moved the vendor: %v", err)
	}
	// Once revoked, the keys hold nothing sealed and the vendor renames, their rows with it.
	if _, err := st.Pool().Exec(ctx, `UPDATE tenant_keys SET sealed = NULL, revoked_at = now(), revoked_by = 'admin'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec)}); err != nil {
		t.Fatalf("rename after the revoke: %v", err)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM tenant_keys WHERE project = 'demo' AND vendor = 'fake-c'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("revoked keys under the new name: %d %v", n, err)
	}
}

// TestRenameModelMovesBatchChunks: a batch chunk names the model its ledger rows will carry, so it follows a rename.
func TestRenameModelMovesBatchChunks(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	const spec = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`
	if _, _, err := st.Put(ctx, objPut(core.KindModel, "solo-1", spec)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind)
			VALUES ('00000000-0000-0000-0000-000000000001', 'demo', 'support.reply', 'running', '{}', 'admin', 'key')`,
		`INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state)
			VALUES ('00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000001', 'demo', 'batch', 'solo-1', 'fake-a', 'a-1', 'running')`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindModel, "solo-1", "solo-2", spec)}); err != nil {
		t.Fatal(err)
	}
	var model string
	if err := st.Pool().QueryRow(ctx, `SELECT model FROM batch_chunks WHERE project = 'demo'`).Scan(&model); err != nil || model != "solo-2" {
		t.Fatalf("the chunk's model after the rename: %q %v", model, err)
	}
}

// TestRenameBackOverStaleRows: a process that has not read a rename yet can still write live state under the old
// name (a lease renewal, an alert evaluation). Renaming the object back to that name, as an undo does, keeps the
// object's own rows and drops the stale ones they would collide with, instead of failing.
func TestRenameBackOverStaleRows(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	const vendorSpec = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	const budgetSpec = `{"limit":100}`
	const alertSpec = `{"measure":"errors","window":"5m","condition":{"op":">=","value":3}}`
	for _, p := range []core.PutObject{objPut(core.KindVendor, "fake-a", vendorSpec), objPut(core.KindBudget, "support-month", budgetSpec),
		objPut(core.KindAlert, "errors", alertSpec)} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("put %s %s: %v", p.Kind, p.Name, err)
		}
	}
	own := []string{
		`INSERT INTO vendor_holds (project, vendor, key_id, reason, held_until) VALUES ('demo', 'fake-a', '', 'own', now() + interval '1 hour')`,
		`INSERT INTO vendor_listings (project, vendor, vendor_model, first_seen, last_seen, matched_by) VALUES ('demo', 'fake-a', 'a-1', now(), now(), 'own')`,
		`INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent) VALUES ('demo', 'support-month', 'h1', date_trunc('month', now()), '', 5)`,
		`INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, amount, expires_at)
			VALUES ('demo', 'support-month', 'h1', date_trunc('month', now()), '', 'n1', 2, now() + interval '1 minute')`,
		`INSERT INTO alert_states (project, alert, series, state, since) VALUES ('demo', 'errors', '', 'firing', now())`,
	}
	for _, q := range own {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	renames := []core.PutObject{renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec),
		renamePut(core.KindBudget, "support-month", "help-month", budgetSpec), renamePut(core.KindAlert, "errors", "support-errors", alertSpec)}
	for _, p := range renames {
		if _, _, err := st.PutMany(ctx, []core.PutObject{p}); err != nil {
			t.Fatalf("rename %s %s: %v", p.Kind, p.RenameFrom, err)
		}
	}
	// A process still on the old snapshot writes the same keys under the old names.
	for _, q := range own {
		q = strings.ReplaceAll(strings.ReplaceAll(q, "'own'", "'stale'"), ", 5)", ", 0)")
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, p := range renames {
		back := renamePut(p.Kind, p.Name, p.RenameFrom, string(p.Spec))
		if _, _, err := st.PutMany(ctx, []core.PutObject{back}); err != nil {
			t.Fatalf("rename %s %s back: %v", p.Kind, p.Name, err)
		}
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := st.Pool().QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM vendor_holds WHERE project = 'demo' AND vendor = 'fake-a' AND reason = 'own'`:        1,
		`SELECT count(*) FROM vendor_holds WHERE project = 'demo'`:                                                 1,
		`SELECT count(*) FROM vendor_listings WHERE project = 'demo' AND vendor = 'fake-a' AND matched_by = 'own'`: 1,
		`SELECT count(*) FROM budget_spend WHERE project = 'demo' AND budget = 'support-month' AND spent = 5`:      1,
		`SELECT count(*) FROM budget_spend WHERE project = 'demo'`:                                                 1,
		`SELECT count(*) FROM budget_leases WHERE project = 'demo' AND budget = 'support-month' AND amount = 2`:    1,
		`SELECT count(*) FROM alert_states WHERE project = 'demo' AND alert = 'errors'`:                            1,
	} {
		if got := count(q); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
}

// TestRenameBackOverStaleCachePlan: a planner that has not read an operation's rename yet can still activate a plan
// under the old name. Renaming the operation back to it, as an undo does, keeps the operation's own active plan of
// each variant and ends the stale one as replaced, instead of failing on cache_plans_one_active. A stale plan of a
// variant the operation has no active plan for collides with nothing and stays.
func TestRenameBackOverStaleCachePlan(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	const opSpec = `{"group":"support","type":"chat"}`
	if _, _, err := st.Put(ctx, objPut(core.KindOperation, "support.reply", opSpec)); err != nil {
		t.Fatal(err)
	}
	plan := func(variant, reason string) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share, saving_usd_day, reason, active, created_at)
			VALUES ('demo', 'support.reply', $1, '{}', 0.5, 1, $2, true, now())`, variant, reason); err != nil {
			t.Fatalf("plan %s %s: %v", variant, reason, err)
		}
	}
	plan("default", "own")
	plan("short", "own")
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindOperation, "support.reply", "support.answer", opSpec)}); err != nil {
		t.Fatal(err)
	}
	// A planner still on the old snapshot activates plans under the old name: one for a variant the operation has an
	// active plan for, one for a variant it has none for.
	plan("default", "stale")
	plan("long", "stale")
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindOperation, "support.answer", "support.reply", opSpec)}); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := st.Pool().QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	const plans = `SELECT count(*) FROM cache_plans WHERE project = 'demo' AND `
	for q, want := range map[string]int{
		plans + `operation = 'support.reply' AND variant = 'default' AND active AND reason = 'own'`:                                                            1,
		plans + `operation = 'support.reply' AND variant = 'default' AND NOT active AND reason = 'stale' AND end_reason = 'replaced' AND ended_at IS NOT NULL`: 1,
		plans + `operation = 'support.reply' AND variant = 'short' AND active AND reason = 'own'`:                                                              1,
		plans + `operation = 'support.reply' AND variant = 'long' AND active AND reason = 'stale'`:                                                             1,
		plans + `operation = 'support.answer'`: 0,
		plans + `true`:                         4,
	} {
		if got := count(q); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
}

// TestRenameBackCachePlanLeavesTheRest: renaming an operation back ends only the stale active plan its own active plan
// replaces. A stale active plan of a variant the operation has only ended plans for stays active; ended plans, the
// stale ones and the operation's own, keep how and when they ended; a dry run of the rename back ends and moves
// nothing; and another project's plans under either name stay as they are.
func TestRenameBackCachePlanLeavesTheRest(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	newProject(t, st, "other")
	const opSpec = `{"group":"support","type":"chat"}`
	if _, _, err := st.Put(ctx, objPut(core.KindOperation, "support.reply", opSpec)); err != nil {
		t.Fatal(err)
	}
	plan := func(project, operation, variant, reason string, active bool, endReason string) {
		t.Helper()
		var ended *time.Time
		if !active {
			at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			ended = &at
		}
		if _, err := st.Pool().Exec(ctx, `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share,
				saving_usd_day, reason, active, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, '{}', 0.5, 1, $4, $5, now(), $6, $7)`, project, operation, variant, reason, active, ended, endReason); err != nil {
			t.Fatalf("plan %s %s %s: %v", project, operation, reason, err)
		}
	}
	plan("demo", "support.reply", "default", "own", true, "")
	plan("demo", "support.reply", "default", "own-old", false, "replaced")
	plan("demo", "support.reply", "short", "own-short", false, "off")
	plan("other", "support.reply", "default", "other", true, "")
	plan("other", "support.answer", "default", "other", true, "")
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindOperation, "support.reply", "support.answer", opSpec)}); err != nil {
		t.Fatal(err)
	}
	plan("demo", "support.reply", "default", "stale", true, "")
	plan("demo", "support.reply", "default", "stale-old", false, "off")
	plan("demo", "support.reply", "short", "stale-short", true, "")

	count := func(q string) int {
		t.Helper()
		var n int
		if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM cache_plans WHERE `+q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	check := func(when string, want map[string]int) {
		t.Helper()
		for q, n := range want {
			if got := count(q); got != n {
				t.Errorf("%s: %s = %d, want %d", when, q, got, n)
			}
		}
	}
	const endedAsSeeded = ` AND NOT active AND ended_at = '2026-01-02T03:04:05Z'`
	other := map[string]int{
		`project = 'other' AND operation = 'support.reply' AND active`:  1,
		`project = 'other' AND operation = 'support.answer' AND active`: 1,
		`project = 'other' AND NOT active`:                              0,
	}

	dry := renamePut(core.KindOperation, "support.answer", "support.reply", opSpec)
	dry.DryRun = true
	if _, changes, err := st.PutMany(ctx, []core.PutObject{dry}); err != nil || len(changes) != 1 || changes[0].ID != 0 {
		t.Fatalf("dry run: %+v %v", changes, err)
	}
	check("after the dry run", map[string]int{
		`project = 'demo' AND operation = 'support.answer'`:                                      3,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'stale' AND active`:       1,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'stale-short' AND active`: 1,
		`project = 'demo' AND operation = 'support.reply' AND end_reason = 'replaced'`:           0,
		`project = 'demo' AND reason = 'stale-old' AND end_reason = 'off'` + endedAsSeeded:       1,
		`project = 'demo' AND reason = 'own-old' AND end_reason = 'replaced'` + endedAsSeeded:    1,
	})
	check("after the dry run", other)

	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindOperation, "support.answer", "support.reply", opSpec)}); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	check("after the rename back", map[string]int{
		`project = 'demo' AND operation = 'support.answer'`:                                                                   0,
		`project = 'demo' AND operation = 'support.reply' AND active`:                                                         2,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'own' AND active`:                                      1,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'stale-short' AND active`:                              1,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'own-short' AND end_reason = 'off'` + endedAsSeeded:    1,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'stale' AND end_reason = 'replaced' AND NOT active`:    1,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'stale-old' AND end_reason = 'off'` + endedAsSeeded:    1,
		`project = 'demo' AND operation = 'support.reply' AND reason = 'own-old' AND end_reason = 'replaced'` + endedAsSeeded: 1,
		`project = 'demo'`: 6,
	})
	check("after the rename back", other)
}

// TestRenameLeavesOtherProjects: a vendor rename moves only its own project's rows. Another project's vendor of the
// same name keeps its state, and that project's live tenant keys do not hold the rename back.
func TestRenameLeavesOtherProjects(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	newProject(t, st, "other")
	const vendorSpec = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	if _, _, err := st.Put(ctx, objPut(core.KindVendor, "fake-a", vendorSpec)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO vendor_holds (project, vendor, key_id, reason, held_until) VALUES ('demo', 'fake-a', '', 'demo', now() + interval '1 hour')`,
		`INSERT INTO vendor_holds (project, vendor, key_id, reason, held_until) VALUES ('other', 'fake-a', '', 'other', now() + interval '1 hour')`,
		`INSERT INTO vendor_holds (project, vendor, key_id, reason, held_until) VALUES ('other', 'fake-c', '', 'other', now() + interval '1 hour')`,
		`INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
			VALUES ('tk1', 'other', 't-acme', 'fake-a', '\x01'::bytea, 'sk-...a', 'ok', 'admin')`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindVendor, "fake-a", "fake-c", vendorSpec)}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM vendor_holds WHERE project = 'demo' AND vendor = 'fake-c'`:  1,
		`SELECT count(*) FROM vendor_holds WHERE project = 'other' AND vendor = 'fake-a'`: 1,
		`SELECT count(*) FROM vendor_holds WHERE project = 'other' AND vendor = 'fake-c'`: 1,
		`SELECT count(*) FROM tenant_keys WHERE project = 'other' AND vendor = 'fake-a'`:  1,
	} {
		var n int
		if err := st.Pool().QueryRow(ctx, q).Scan(&n); err != nil || n != want {
			t.Errorf("%s = %d (%v), want %d", q, n, err, want)
		}
	}
}
