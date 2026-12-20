// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// budgetSpent reads GET /admin/v1/budgets/{name}: its status code and what the budget has spent.
func budgetSpent(t *testing.T, srv *servertest.Server, name string) (int, float64) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/budgets/"+name, "")
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, 0
	}
	var st core.BudgetStatus
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, st.Spent
}

// TestKeyRenameKeepsQuotaAndBudgets: a renamed key keeps working, its budget and its quota count its calls from
// before and after the rename, the quota moves to the new name, and spend by caller shows one row under it.
func TestKeyRenameKeepsQuotaAndBudgets(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot, row := rolesNewKey(t, srv, "ci-bot", core.RoleCall)
	putBudget(t, srv, "bot-month", `{"match":{"caller":["ci-bot"]},"limit":50}`)
	resp, raw := srv.Do(t, "PUT", "/admin/v1/quotas", `{"callers":["ci-bot"],"limit_usd":5,"window":"month","at_limit":"block"}`, core.HeaderReason, "cap the bot")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("quota: %d %s", resp.StatusCode, raw)
	}
	srv.WaitBudgetState(t)
	call := func(when string) {
		t.Helper()
		if resp, raw := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
			t.Fatalf("call %s: %d %s", when, resp.StatusCode, raw)
		}
	}
	call("before the rename")
	srv.Settle(t)

	// A dry run answers the same, with ids 0, and writes nothing.
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename?dry_run=true", `{"to":"ci-runner"}`, core.HeaderReason, "clearer name")
	v := decode(t, raw)
	if resp.StatusCode != http.StatusOK || at(v, "key", "name") != "ci-runner" || at(v, "change_set", "id") != 0.0 ||
		at(v, "change_set", "title") != "Rename key ci-bot to ci-runner" {
		t.Fatalf("dry run: %d %s", resp.StatusCode, raw)
	}
	if changes := rolesKeyChanges(t, srv, "ci-bot"); len(changes) != 1 {
		t.Fatalf("the dry run wrote: %+v", changes)
	}

	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename", `{"to":"ci-runner"}`, core.HeaderReason, "clearer name")
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Key       core.APIKey     `json:"key"`
		Changes   []core.Change   `json:"changes"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil || resp.StatusCode != http.StatusOK || ans.Key.Name != "ci-runner" || ans.Key.ID != row.ID ||
		ans.ChangeSet == nil || ans.ChangeSet.ID == 0 || ans.ChangeSet.Title != "Rename key ci-bot to ci-runner" || len(ans.Changes) != 4 ||
		ans.Changes[0].RenamedFrom != "ci-bot" || strings.Contains(string(raw), `"warnings"`) {
		t.Fatalf("rename: %d %s", resp.StatusCode, raw)
	}
	// The key's history moved to its new name.
	if changes := rolesKeyChanges(t, srv, "ci-runner"); len(changes) != 2 || changes[0].Version != 2 || changes[0].Actor != "admin" {
		t.Fatalf("the key's history: %+v", changes)
	}

	call("after the rename") // the key still works
	srv.Settle(t)
	for _, name := range []string{"bot-month", "quota.caller.ci-runner"} {
		if resp, raw := srv.Do(t, "POST", "/admin/v1/budgets/"+name+"/recount", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("recount %s: %d %s", name, resp.StatusCode, raw)
		}
		if code, spent := budgetSpent(t, srv, name); code != http.StatusOK || spent != 2 {
			t.Fatalf("%s after the rename: %d spent %g, want 2", name, code, spent)
		}
	}
	if code, _ := budgetSpent(t, srv, "quota.caller.ci-bot"); code != http.StatusNotFound {
		t.Fatalf("the old quota budget answers %d, want 404", code)
	}
	resp, raw = srv.Do(t, "GET", "/admin/v1/quotas", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"caller":"ci-runner"`) || strings.Contains(string(raw), `"caller":"ci-bot"`) {
		t.Fatalf("quotas after the rename: %s", raw)
	}
	rows := spendGet(t, srv, "?by=caller")
	if keys := payerKeys(rows); !slices.Contains(keys, "ci-runner") || slices.Contains(keys, "ci-bot") {
		t.Fatalf("spend by caller: %+v", rows)
	}
	for _, r := range rows {
		if r.Key == "ci-runner" && (r.Calls != 2 || r.CostUSD != 2) {
			t.Fatalf("spend of ci-runner: %+v, want 2 calls costing 2", r)
		}
	}
	if one := spendGet(t, srv, "?by=operation&caller=ci-runner"); len(one) != 1 || one[0].Calls != 2 {
		t.Fatalf("spend of caller ci-runner: %+v, want its 2 calls", one)
	}
}

// TestKeyRenameRefusals: the refusals answer their codes and write nothing, and a new key may not take a former name.
func TestKeyRenameRefusals(t *testing.T) {
	srv := servertest.Start(t)
	_, bot := rolesNewKey(t, srv, "ci-bot", core.RoleCall)
	_, ops := rolesNewKey(t, srv, "ops-runner", core.RoleChange)
	rename := func(id, body string, header ...string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/keys/"+id+"/rename", body, append([]string{core.HeaderReason, "test"}, header...)...)
	}
	resp, body := rename("nope", `{"to":"x"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "key nope does not exist")
	resp, body = rename(bot.ID, `{"to":"ci-bot"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "key ci-bot is already named ci-bot")
	// The rule key create follows: a person's email is that person's caller, never a key's name.
	for _, to := range []string{"a,b", "ops@acme.example", "CI-Runner"} {
		resp, body = rename(bot.ID, `{"to":"`+to+`"}`)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", core.KeyNameRule)
	}
	resp, body = rename(bot.ID, `{"name":"ci-runner"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = rename(bot.ID, `{"to":"ops-runner"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "key ops-runner already exists")

	if resp, body := rename(bot.ID, `{"to":"ci-runner"}`); resp.StatusCode != http.StatusOK || at(decode(t, body), "change_set") != nil {
		t.Fatalf("rename: %d %s", resp.StatusCode, body)
	}
	resp, body = rename(ops.ID, `{"to":"ci-bot"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "key ci-bot is a former name of key ci-runner, and its calls count there; pick another name")
	for _, dry := range []string{"", "?dry_run=true"} {
		resp, body = srv.Do(t, "POST", "/admin/v1/keys"+dry, `{"name":"ci-bot","role":"call"}`, core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusConflict, "conflict", "key ci-bot is a former name of key ci-runner, and its calls count there; pick another name")
	}

	// Only an admin renames a key.
	change, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	resp, body = srv.Do(t, "POST", "/admin/v1/keys/"+ops.ID+"/rename", `{"to":"ops-main"}`, rolesAs(change, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	if _, _, err := srv.Store.RevokeKey(t.Context(), "demo", ops.ID, core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	resp, body = rename(ops.ID, `{"to":"ops-old"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "key ops-runner is revoked; a revoked key keeps its name")
}

// TestQuotaAfterKeyRename: after a key with a quota is renamed, the quota review counts the calls made under the old
// name as the budget and the list do, and a quota on the old name is refused, naming the key.
func TestQuotaAfterKeyRename(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot, row := rolesNewKey(t, srv, "ci-bot", core.RoleCall)
	putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":5,"window":"month","at_limit":"block"}`, http.StatusOK)
	srv.WaitBudgetState(t)
	if resp, raw := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, raw)
	}
	srv.Settle(t)
	if resp, raw := srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename", `{"to":"ci-runner"}`, core.HeaderReason, "clearer name"); resp.StatusCode != http.StatusOK {
		t.Fatalf("rename: %d %s", resp.StatusCode, raw)
	}
	// The quota written again under the new name counts its window once recounted.
	if resp, raw := srv.Do(t, "POST", "/admin/v1/budgets/quota.caller.ci-runner/recount", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("recount: %d %s", resp.StatusCode, raw)
	}
	listed := getQuotas(t, srv)
	if len(listed) != 1 || listed[0].Caller != "ci-runner" || listed[0].SpentUSD == 0 {
		t.Fatalf("listed %+v, want ci-runner with the call made as ci-bot", listed)
	}
	ans, _ := putQuotas(t, srv, "?dry_run=true", `{"callers":["ci-runner"],"limit_usd":8,"window":"month","at_limit":"block"}`, http.StatusOK)
	if len(ans.Quotas) != 1 || ans.Quotas[0].SpentUSD != listed[0].SpentUSD {
		t.Fatalf("review %+v, want the spend the list shows, %v", ans.Quotas, listed[0].SpentUSD)
	}
	_, raw := putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":8,"window":"month","at_limit":"block"}`, http.StatusBadRequest)
	if !strings.Contains(raw, "caller ci-bot is a former name of key ci-runner, and its calls count there; set the quota on ci-runner") {
		t.Fatalf("a quota on the old name: %s", raw)
	}
}

// TestOwnCallerNamesAreNoKeys: evals and catalog are the callers of bobr's own work, so no key is created or renamed
// to either.
func TestOwnCallerNamesAreNoKeys(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	for _, name := range []string{"evals", "catalog"} {
		resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+name+`","role":"call"}`, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "key name "+name+" is kept for bobr's own calls") {
			t.Errorf("create %s: %d %s", name, resp.StatusCode, body)
		}
	}
	_, row := rolesNewKey(t, srv, "ci-bot", core.RoleCall)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename", `{"to":"catalog"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "key name catalog is kept for bobr's own calls") {
		t.Fatalf("rename to catalog: %d %s", resp.StatusCode, body)
	}
}

// TestOwnCallerNamesOnlyThemselves: only evals and catalog themselves are kept, on a dry run as on the write; a key
// named like them is made and renamed as before, and a quota on bobr's own caller is set as any caller's.
func TestOwnCallerNamesOnlyThemselves(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys?dry_run=true", `{"name":"evals","role":"call"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "key name evals is kept for bobr's own calls") {
		t.Fatalf("a dry run of evals: %d %s", resp.StatusCode, body)
	}
	_, row := rolesNewKey(t, srv, "evals-bot", core.RoleCall)
	rolesNewKey(t, srv, "catalog-sync", core.RoleRead)
	resp, body = srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename?dry_run=true", `{"to":"evals"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "key name evals is kept for bobr's own calls") {
		t.Fatalf("a dry run of a rename to evals: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename", `{"to":"evals.runner"}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("a rename to evals.runner: %d %s", resp.StatusCode, body)
	}
	ans, _ := putQuotas(t, srv, "", `{"callers":["evals","catalog"],"limit_usd":50,"window":"day","at_limit":"alert"}`, http.StatusOK)
	if len(ans.Changes) != 2 {
		t.Fatalf("quotas on bobr's own callers: %+v", ans.Changes)
	}
}
