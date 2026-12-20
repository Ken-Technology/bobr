// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var renameKeyAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

// keyRenameStore is project demo with keys ci-bot (call) and ops-runner (change), budget bot-month counting
// ci-bot and nightly-job, budget ops-month counting ops-runner alone, and ci-bot's quota budget. It returns ci-bot's id.
func keyRenameStore(t *testing.T) (*store.PG, string) {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	var botID string
	for i, k := range []struct {
		name string
		role core.Role4Key
	}{{"ci-bot", core.RoleCall}, {"ops-runner", core.RoleChange}} {
		key := core.APIKey{ID: core.NewID(), Project: "demo", Name: k.name, Role: k.role, Prefix: "bobr_" + k.name}
		if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 200+i), renameKeyAudit); err != nil {
			t.Fatal(err)
		}
		if k.name == "ci-bot" {
			botID = key.ID
		}
	}
	for name, spec := range map[string]string{
		"bot-month":                              `{"limit":50,"match":{"caller":["ci-bot","nightly-job"]}}`,
		"ops-month":                              `{"limit":50,"match":{"caller":["ops-runner"]}}`,
		core.QuotaBudgetName("caller", "ci-bot"): `{"limit":5,"match":{"caller":["ci-bot"]},"hard":true}`,
	} {
		p := core.PutObject{Project: "demo", Kind: core.KindBudget, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("budget %s: %v", name, err)
		}
	}
	return st, botID
}

// keyID is the id of key name in project demo.
func keyID(t *testing.T, st *store.PG, name string) string {
	t.Helper()
	keys, err := st.ListKeys(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Name == name {
			return k.ID
		}
	}
	t.Fatalf("no key %s", name)
	return ""
}

func TestRenameKey(t *testing.T) {
	ctx := context.Background()
	st, id := keyRenameStore(t)
	quotaBot, quotaRunner := core.QuotaBudgetName("caller", "ci-bot"), core.QuotaBudgetName("caller", "ci-runner")
	if quotaBot != "quota.caller.ci-bot" || quotaRunner != "quota.caller.ci-runner" {
		t.Fatalf("quota names %s %s", quotaBot, quotaRunner)
	}
	before, err := st.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}

	// A dry run answers what the rename would write, with ids 0, and writes nothing.
	set, key, changes, err := st.RenameKey(ctx, "demo", id, "ci-runner", renameKeyAudit, true)
	if err != nil || set == nil || set.ID != 0 || set.Title != "Rename key ci-bot to ci-runner" || key.Name != "ci-runner" || len(changes) != 4 {
		t.Fatalf("dry run: %+v %+v %d %v", set, key, len(changes), err)
	}
	for _, ch := range changes {
		if ch.ID != 0 || ch.ChangeSet != nil {
			t.Fatalf("dry run change: %+v", ch)
		}
	}
	if after, _ := st.LastChangeID(ctx, "demo"); after != before {
		t.Fatalf("the dry run wrote changes: %d -> %d", before, after)
	}
	if keyID(t, st, "ci-bot") != id {
		t.Fatal("the dry run renamed the key")
	}

	set, key, changes, err = st.RenameKey(ctx, "demo", id, "ci-runner", renameKeyAudit, false)
	if err != nil || set == nil || set.ID == 0 || set.Title != "Rename key ci-bot to ci-runner" || set.Size != 4 || set.Note != "test" {
		t.Fatalf("rename: %+v %v", set, err)
	}
	if key.ID != id || key.Name != "ci-runner" || key.Role != core.RoleCall || key.Prefix != "bobr_ci-bot" || key.RevokedAt != nil {
		t.Fatalf("renamed key: %+v", key)
	}
	// The key's change, bot-month's rewrite, the old quota's delete and the new quota's create, in that order.
	want := []struct {
		kind    core.Kind
		name    string
		deleted bool
	}{{core.KindKey, "ci-runner", false}, {core.KindBudget, "bot-month", false}, {core.KindBudget, quotaBot, true}, {core.KindBudget, quotaRunner, false}}
	if len(changes) != len(want) {
		t.Fatalf("changes: %+v", changes)
	}
	for i, w := range want {
		ch := changes[i]
		if ch.Kind != w.kind || ch.Name != w.name || (ch.After == nil) != w.deleted || ch.ID == 0 || ch.ChangeSet == nil || *ch.ChangeSet != set.ID {
			t.Fatalf("change %d: %+v, want %s %s", i, ch, w.kind, w.name)
		}
	}
	if k := changes[0]; k.RenamedFrom != "ci-bot" || k.Version != 2 || string(k.Before) != `{"name":"ci-bot","role":"call"}` ||
		string(k.After) != `{"name":"ci-runner","role":"call"}` {
		t.Fatalf("the key's change: %+v before %s after %s", k, k.Before, k.After)
	}

	// The key's history moved to its new name: the create and the rename, the rename stamped with the old name.
	hist, err := st.ListChanges(ctx, "demo", core.KindKey, "ci-runner", 0, 10)
	if err != nil || len(hist) != 2 || hist[0].Version != 2 || hist[0].RenamedFrom != "ci-bot" || hist[1].Version != 1 ||
		hist[0].ChangeSet == nil || *hist[0].ChangeSet != set.ID {
		t.Fatalf("the key's history under its new name: %+v %v", hist, err)
	}
	if old, err := st.ListChanges(ctx, "demo", core.KindKey, "ci-bot", 0, 10); err != nil || len(old) != 0 {
		t.Fatalf("history left under the old name: %+v %v", old, err)
	}
	if _, stored, err := st.GetChangeSet(ctx, "demo", set.ID); err != nil || len(stored) != 4 {
		t.Fatalf("the change set's changes: %d %v", len(stored), err)
	}

	// bot-month names the new caller and remembers the old one; ops-month does not name ci-bot and is untouched.
	obj, err := st.GetObject(ctx, "demo", core.KindBudget, "bot-month")
	if err != nil || !strings.Contains(string(obj.Spec), `"caller":["ci-runner","nightly-job"]`) ||
		!strings.Contains(string(obj.Spec), `"former_names":{"caller":{"ci-bot":"ci-runner"}}`) || obj.Version != 2 {
		t.Fatalf("bot-month: %s %v", obj.Spec, err)
	}
	if ops, err := st.GetObject(ctx, "demo", core.KindBudget, "ops-month"); err != nil || ops.Version != 1 {
		t.Fatalf("ops-month changed: %+v %v", ops, err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindBudget, quotaBot); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the old quota budget is still there: %v", err)
	}
	q, err := st.GetObject(ctx, "demo", core.KindBudget, quotaRunner)
	if err != nil {
		t.Fatalf("the new quota budget: %v", err)
	}
	var qs core.BudgetSpec
	if err := json.Unmarshal(q.Spec, &qs); err != nil {
		t.Fatal(err)
	}
	if quota, ok := core.QuotaOf(quotaRunner, qs); !ok || quota.Caller != "ci-runner" || quota.AtLimit != core.QuotaBlock || quota.LimitUSD != 5 ||
		qs.FormerNames["caller"]["ci-bot"] != "ci-runner" {
		t.Fatalf("the new quota budget is not ci-runner's quota: %s", q.Spec)
	}

	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if cur, ok := snap.FormerNames.Current(core.KindKey, "ci-bot"); !ok || cur != "ci-runner" {
		t.Fatalf("former name: %q %v", cur, ok)
	}

	// A rename with no budget naming the key is one change, with no set.
	set, _, changes, err = st.RenameKey(ctx, "demo", keyID(t, st, "admin"), "admin-1", renameKeyAudit, false)
	if err != nil || set != nil || len(changes) != 1 || changes[0].ChangeSet != nil || changes[0].RenamedFrom != "admin" {
		t.Fatalf("a lone rename: %+v %+v %v", set, changes, err)
	}
}

func TestRenameKeyRefusals(t *testing.T) {
	ctx := context.Background()
	st, id := keyRenameStore(t)
	for _, tc := range []struct {
		id, to string
		is     error
		want   string
	}{
		{"nope", "x", core.ErrNotFound, "key nope does not exist"},
		{id, "ci-bot", core.ErrInvalid, "key ci-bot is already named ci-bot"},
		{id, "a,b", core.ErrInvalid, core.KeyNameRule},
		{id, "", core.ErrInvalid, core.KeyNameRule},
		{id, strings.Repeat("x", 129), core.ErrInvalid, core.KeyNameRule},
		{id, "ops-runner", core.ErrConflict, "key ops-runner already exists"},
	} {
		if _, _, _, err := st.RenameKey(ctx, "demo", tc.id, tc.to, renameKeyAudit, false); !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s -> %s: %v, want %q", tc.id, tc.to, err, tc.want)
		}
	}
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "ci-runner", core.Audit{Reason: "test", ActorKind: "key"}, false); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a rename with no actor: %v", err)
	}
	// A key of another project is not found.
	newProject(t, st, "other")
	if _, _, _, err := st.RenameKey(ctx, "other", id, "ci-runner", renameKeyAudit, false); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a key of another project: %v", err)
	}
	// A revoked key's name is taken too: key names are never reused in a project.
	gone := core.APIKey{ID: core.NewID(), Project: "demo", Name: "gone-bot", Role: core.RoleCall, Prefix: "bobr_gone"}
	if _, err := st.CreateKey(ctx, gone, fmt.Sprintf("%064x", 290), renameKeyAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RevokeKey(ctx, "demo", gone.ID, renameKeyAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "gone-bot", renameKeyAudit, false); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "key gone-bot already exists") {
		t.Errorf("the name of a revoked key: %v", err)
	}
	// A live budget under the new name's quota name, the quota of a caller already named so, is not overwritten:
	// the rename is refused as a whole.
	taken := core.PutObject{Project: "demo", Kind: core.KindBudget, Name: core.QuotaBudgetName("caller", "ci-taken"),
		Spec: json.RawMessage(`{"limit":9,"match":{"caller":["ci-taken"]},"hard":true}`), Reason: "test", Actor: "admin", ActorKind: "key"}
	if _, _, err := st.Put(ctx, taken); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "ci-taken", renameKeyAudit, false); !errors.Is(err, core.ErrVersionConflict) ||
		!strings.Contains(err.Error(), "budget quota.caller.ci-taken already exists") {
		t.Errorf("a taken quota name: %v", err)
	}
	if keyID(t, st, "ci-bot") != id {
		t.Fatal("a refused rename renamed the key")
	}
	// None of the refusals wrote anything.
	if hist, err := st.ListChanges(ctx, "demo", core.KindKey, "ci-bot", 0, 10); err != nil || len(hist) != 1 {
		t.Fatalf("ci-bot's history after the refusals: %+v %v", hist, err)
	}

	// ci-bot -> ci-runner; then ops-runner may not take ci-bot.
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "ci-runner", renameKeyAudit, false); err != nil {
		t.Fatal(err)
	}
	opsID := keyID(t, st, "ops-runner")
	if _, _, _, err := st.RenameKey(ctx, "demo", opsID, "ci-bot", renameKeyAudit, true); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "key ci-bot is a former name of key ci-runner, and its calls count there; pick another name") {
		t.Fatalf("former name: %v", err)
	}
	// Renamed back by its own key: allowed, and ci-runner becomes its former name.
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "ci-bot", renameKeyAudit, false); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.FormerNames.Current(core.KindKey, "ci-bot"); ok {
		t.Fatal("ci-bot is still a former name after the rename back")
	}
	if cur, ok := snap.FormerNames.Current(core.KindKey, "ci-runner"); !ok || cur != "ci-bot" {
		t.Fatalf("ci-runner after the rename back: %q %v", cur, ok)
	}
	// The quota came back to its first name, and bot-month names ci-bot again.
	if _, err := st.GetObject(ctx, "demo", core.KindBudget, core.QuotaBudgetName("caller", "ci-bot")); err != nil {
		t.Fatalf("the quota after the rename back: %v", err)
	}
	if obj, err := st.GetObject(ctx, "demo", core.KindBudget, "bot-month"); err != nil ||
		!strings.Contains(string(obj.Spec), `"caller":["ci-bot","nightly-job"]`) ||
		!strings.Contains(string(obj.Spec), `"former_names":{"caller":{"ci-runner":"ci-bot"}}`) {
		t.Fatalf("bot-month after the rename back: %s %v", obj.Spec, err)
	}

	if _, _, err := st.RevokeKey(ctx, "demo", id, renameKeyAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "ci-old", renameKeyAudit, false); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "key ci-bot is revoked; a revoked key keeps its name") {
		t.Fatalf("revoked: %v", err)
	}
}

func TestCreateKeyUnderFormerName(t *testing.T) {
	ctx := context.Background()
	st, id := keyRenameStore(t)
	if _, _, _, err := st.RenameKey(ctx, "demo", id, "ci-runner", renameKeyAudit, false); err != nil {
		t.Fatal(err)
	}
	key := core.APIKey{ID: core.NewID(), Project: "demo", Name: "ci-bot", Role: core.RoleCall, Prefix: "bobr_again"}
	if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 299), renameKeyAudit); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "key ci-bot is a former name of key ci-runner, and its calls count there; pick another name") {
		t.Fatalf("create under a former name: %v", err)
	}
	// Another name is fine.
	key.Name = "ci-other"
	if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 299), renameKeyAudit); err != nil {
		t.Fatalf("create under a new name: %v", err)
	}
}

// TestSpendByCallerFormerNames: spend by caller sums a former key name's rows into its current name, a caller filter
// matches the former name's rows too, and a budget's former_names.caller counts them in the ledger SQL.
func TestSpendByCallerFormerNames(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	var rows []core.CallRow
	for i, r := range []struct {
		caller string
		cost   float64
	}{{"ci-bot", 0.5}, {"ci-runner", 0.25}, {"nightly-job", 2}} {
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at.Add(time.Duration(i) * time.Second),
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
			VendorModel: "small-1", Status: "ok", CostUSD: r.cost, CostSource: core.CostPriceTable, CacheStatus: core.CacheOff,
			Trusted: true, Source: core.SourceGateway, Caller: r.caller})
	}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != 3 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	if err := st.RecordRename(ctx, "demo", core.KindKey, "ci-bot", "ci-runner"); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}

	got, err := st.Spend(ctx, "demo", core.SpendFilter{By: "caller", FormerNames: snap.FormerNames})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]float64{}
	for _, r := range got {
		if !r.Total {
			byKey[r.Key] = r.CostUSD
		}
	}
	if !maps.Equal(byKey, map[string]float64{"ci-runner": 0.75, "nightly-job": 2}) {
		t.Fatalf("spend by caller: %v", byKey)
	}
	// With no former names, each name keeps its own row, as before.
	plain, err := st.Spend(ctx, "demo", core.SpendFilter{By: "caller"})
	if err != nil || len(plain) != 4 {
		t.Fatalf("spend by caller with no former names: %+v %v", plain, err)
	}

	one, err := st.Spend(ctx, "demo", core.SpendFilter{By: "operation", Caller: "ci-runner", FormerNames: snap.FormerNames})
	if err != nil || len(one) != 2 || one[1].Total != true || one[1].CostUSD != 0.75 || one[1].Calls != 2 {
		t.Fatalf("spend of caller ci-runner: %+v %v", one, err)
	}
	if old, err := st.Spend(ctx, "demo", core.SpendFilter{By: "operation", Caller: "ci-bot", FormerNames: snap.FormerNames}); err != nil ||
		old[len(old)-1].CostUSD != 0.5 {
		t.Fatalf("spend of the former name alone: %+v %v", old, err)
	}

	// The ledger SQL counts a former caller's rows through the budget's own former_names.
	var spec core.BudgetSpec
	if err := json.Unmarshal([]byte(`{"limit":5,"match":{"caller":["ci-runner"]},"former_names":{"caller":{"ci-bot":"ci-runner"}}}`), &spec); err != nil {
		t.Fatal(err)
	}
	start, _ := spec.Defaults().WindowAt(at)
	if sum, _, err := st.LedgerSum(ctx, "demo", spec, start); err != nil || !maps.Equal(sum, map[string]float64{"": 0.75}) {
		t.Fatalf("ledger sum of a budget on ci-runner: %v %v", sum, err)
	}
	if !spec.MatchesRow(rows[0]) || !spec.MatchesRow(rows[1]) || spec.MatchesRow(rows[2]) {
		t.Fatal("MatchesRow disagrees with the ledger SQL")
	}
}

// TestRenameKeyBudgetsItNames: a budget that only excludes the key is rewritten too, and a key's tenant and grants
// stay and show in its change. Budgets that do not name the key as a caller are left as they are: a tenant's quota
// of the same name, a caller whose name only starts with the key's, and another caller's quota.
func TestRenameKeyBudgetsItNames(t *testing.T) {
	ctx := context.Background()
	st, id := keyRenameStore(t)
	other := core.QuotaBudgetName("caller", "ops@acme.example")
	untouched := []string{"bot-2-month", core.QuotaBudgetName("tenant", "ci-bot"), other}
	for name, spec := range map[string]string{
		"not-bot":    `{"limit":50,"exclude":{"caller":["ci-bot"]}}`,
		untouched[0]: `{"limit":50,"match":{"caller":["ci-bot-2"]}}`,
		untouched[1]: `{"limit":5,"match":{"tenant":["ci-bot"]},"hard":true}`,
		untouched[2]: `{"limit":5,"match":{"caller":["ops@acme.example"]},"hard":true}`,
	} {
		p := core.PutObject{Project: "demo", Kind: core.KindBudget, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("budget %s: %v", name, err)
		}
	}

	_, _, changes, err := st.RenameKey(ctx, "demo", id, "ci-runner", renameKeyAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ch := range changes {
		names = append(names, string(ch.Kind)+" "+ch.Name)
	}
	if want := []string{"key ci-runner", "budget bot-month", "budget not-bot", "budget quota.caller.ci-bot", "budget quota.caller.ci-runner"}; !slices.Equal(names, want) {
		t.Fatalf("changes %v, want %v", names, want)
	}
	obj, err := st.GetObject(ctx, "demo", core.KindBudget, "not-bot")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.BudgetSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(spec.Exclude.Caller, []string{"ci-runner"}) || spec.FormerNames["caller"]["ci-bot"] != "ci-runner" {
		t.Fatalf("not-bot after the rename: %s", obj.Spec)
	}
	if spec.MatchesRow(core.CallRow{Trusted: true, Caller: "ci-bot"}) || !spec.MatchesRow(core.CallRow{Trusted: true, Caller: "nightly-job"}) {
		t.Fatalf("not-bot counts the wrong rows: %s", obj.Spec)
	}
	for _, name := range untouched {
		if o, err := st.GetObject(ctx, "demo", core.KindBudget, name); err != nil || o.Version != 1 || strings.Contains(string(o.Spec), "former_names") {
			t.Errorf("%s changed: %+v %v", name, o, err)
		}
	}

	// A key bound to a tenant, with grants, keeps both, and its change shows them before and after.
	bound := core.APIKey{ID: core.NewID(), Project: "demo", Name: "tenant-bot", Role: core.RoleCall, Prefix: "bobr_tenant",
		Tenant: "t1", Grants: []string{core.GrantTenantKeys}}
	if _, err := st.CreateKey(ctx, bound, fmt.Sprintf("%064x", 298), renameKeyAudit); err != nil {
		t.Fatal(err)
	}
	_, key, changes, err := st.RenameKey(ctx, "demo", bound.ID, "tenant-runner", renameKeyAudit, false)
	if err != nil || key.Tenant != "t1" || !slices.Equal(key.Grants, []string{core.GrantTenantKeys}) || len(changes) != 1 {
		t.Fatalf("rename of a bound key: %+v %d %v", key, len(changes), err)
	}
	if b, a := string(changes[0].Before), string(changes[0].After); b != `{"name":"tenant-bot","role":"call","tenant":"t1","grants":["tenant_keys"]}` ||
		a != `{"name":"tenant-runner","role":"call","tenant":"t1","grants":["tenant_keys"]}` {
		t.Fatalf("the bound key's change: before %s after %s", b, a)
	}
}

// TestRenameKeyNameRule: a new name follows the rule a created key's name follows, so a rename never gives a key a
// name no key could be created with, such as a person's email: that person's calls carry it as their caller, and
// the two would share budgets, quotas and spend.
func TestRenameKeyNameRule(t *testing.T) {
	ctx := context.Background()
	st, id := keyRenameStore(t)
	for _, to := range []string{"ops@acme.example", "CI-Runner", "ci runner", ".ci", "a,b", "", strings.Repeat("x", 129)} {
		if _, _, _, err := st.RenameKey(ctx, "demo", id, to, renameKeyAudit, true); !errors.Is(err, core.ErrInvalid) ||
			err.Error() != core.KeyNameRule {
			t.Errorf("%q: %v", to, err)
		}
	}
	for _, to := range []string{"ci.runner_2", strings.Repeat("x", 128)} {
		if _, _, _, err := st.RenameKey(ctx, "demo", id, to, renameKeyAudit, true); err != nil {
			t.Errorf("%q: %v", to, err)
		}
	}
}
