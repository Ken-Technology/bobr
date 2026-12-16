// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

type quotaAnswer struct {
	ChangeSet *core.ChangeSet `json:"change_set"`
	Quotas    []core.Quota    `json:"quotas"`
	Changes   []core.Change   `json:"changes"`
}

func putQuotas(t *testing.T, srv *servertest.Server, query, body string, wantStatus int) (quotaAnswer, string) {
	t.Helper()
	resp, raw := srv.Do(t, "PUT", "/admin/v1/quotas"+query, body, core.HeaderReason, "quota test")
	if resp.StatusCode != wantStatus {
		t.Fatalf("PUT /admin/v1/quotas%s %s: %d %s, want %d", query, body, resp.StatusCode, raw, wantStatus)
	}
	var out quotaAnswer
	if wantStatus == http.StatusOK {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, string(raw)
}

func getQuotas(t *testing.T, srv *servertest.Server) []core.Quota {
	t.Helper()
	resp, raw := srv.Do(t, "GET", "/admin/v1/quotas", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/quotas: %d %s", resp.StatusCode, raw)
	}
	var out struct {
		Quotas []core.Quota `json:"quotas"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Quotas == nil {
		t.Fatalf("GET /admin/v1/quotas: %s (%v)", raw, err)
	}
	return out.Quotas
}

// TestQuotaBlocksCaller is the acceptance: a block quota on one key refuses its call past the limit, and no one
// else's; the quota list shows the bar full.
func TestQuotaBlocksCaller(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot, job := newCallKey(t, srv, "ci-bot"), newCallKey(t, srv, "nightly-job")
	ans, _ := putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":2,"window":"month","at_limit":"block"}`, http.StatusOK)
	if ans.ChangeSet != nil || len(ans.Changes) != 1 || len(ans.Quotas) != 1 || ans.Quotas[0].Budget != "quota.caller.ci-bot" {
		t.Fatalf("one quota: %+v", ans)
	}
	srv.WaitBudgetState(t)
	for call := 1; call <= 2; call++ {
		if resp, body := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
			t.Fatalf("ci-bot call %d: %d %s", call, resp.StatusCode, body)
		}
	}
	resp, body := callAs(t, srv, bot)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "budget_exceeded") {
		t.Fatalf("ci-bot call 3: %d %s", resp.StatusCode, body)
	}
	if resp, body := callAs(t, srv, job); resp.StatusCode != http.StatusOK {
		t.Fatalf("nightly-job: %d %s", resp.StatusCode, body)
	}
	srv.WaitBudgetState(t)
	q := getQuotas(t, srv)
	if len(q) != 1 || q[0].Caller != "ci-bot" || q[0].AtLimit != core.QuotaBlock || q[0].SpentUSD != 2 || q[0].Share != 1 {
		t.Fatalf("quotas %+v, want ci-bot spent 2 of 2", q)
	}
}

// TestQuotaSetAgainChangesNothing: a quota set with no alert, set again from the drawer (which sends the 0.8 it reads),
// changes nothing.
func TestQuotaSetAgainChangesNothing(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	newCallKey(t, srv, "ci-bot")
	putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":5,"window":"month","at_limit":"block"}`, http.StatusOK)
	ans, raw := putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":5,"window":"month","alert_at":0.8,"at_limit":"block"}`, http.StatusOK)
	if len(ans.Changes) != 0 || ans.ChangeSet != nil {
		t.Fatalf("set again: %s, want no change", raw)
	}
	// A quota whose budget names an alert still changes to 0.8 when asked: only the alert it reads already is no change.
	for _, alert := range []string{"0.5", "0.8"} {
		ans, raw = putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":5,"window":"month","alert_at":`+alert+`,"at_limit":"block"}`, http.StatusOK)
		if len(ans.Changes) != 1 {
			t.Fatalf("alert at %s: %s, want one change", alert, raw)
		}
	}
}

// TestQuotaPreviewAndSet: a dry run answers the spend so far and writes nothing; the write is one change set; bad
// requests are refused with their sentence; a second write changes the action in place and keeps a note set by
// hand; only an admin writes quotas.
func TestQuotaPreviewAndSet(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot := newCallKey(t, srv, "ci-bot")
	newCallKey(t, srv, "nightly-job")
	if resp, body := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	if q := getQuotas(t, srv); len(q) != 0 {
		t.Fatalf("quotas before any: %+v", q)
	}
	req := `{"callers":["ci-bot","nightly-job"],"limit_usd":4,"window":"month","at_limit":"alert"}`
	dry, _ := putQuotas(t, srv, "?dry_run=true", req, http.StatusOK)
	if dry.ChangeSet == nil || dry.ChangeSet.ID != 0 || dry.ChangeSet.Size != 2 || dry.ChangeSet.Title != "Set quota for 2 callers" ||
		len(dry.Quotas) != 2 || dry.Quotas[0].SpentUSD != 1 || dry.Quotas[0].Share != 0.25 || dry.Quotas[1].SpentUSD != 0 ||
		len(dry.Changes) != 2 || dry.Changes[0].ID != 0 {
		t.Fatalf("dry run: %+v", dry)
	}
	if q := getQuotas(t, srv); len(q) != 0 {
		t.Fatalf("a dry run wrote quotas: %+v", q)
	}
	mixed, _ := putQuotas(t, srv, "?dry_run=true",
		`{"callers":["ci-bot"],"tenants":["t-acme"],"limit_usd":4,"window":"day","at_limit":"block"}`, http.StatusOK)
	if mixed.ChangeSet == nil || mixed.ChangeSet.Title != "Set quota for 1 caller and 1 tenant" || len(mixed.Quotas) != 2 ||
		mixed.Quotas[1].Budget != "quota.tenant.t-acme" || mixed.Quotas[1].Tenant != "t-acme" {
		t.Fatalf("callers and tenants: %+v", mixed)
	}

	set, _ := putQuotas(t, srv, "", req, http.StatusOK)
	if set.ChangeSet == nil || set.ChangeSet.ID == 0 || set.ChangeSet.Size != 2 || len(set.Changes) != 2 ||
		set.Changes[0].ChangeSet == nil || *set.Changes[0].ChangeSet != set.ChangeSet.ID || set.Quotas[0].SpentUSD != 1 {
		t.Fatalf("write: %+v", set)
	}
	if q := getQuotas(t, srv); len(q) != 2 || q[0].Budget != "quota.caller.ci-bot" || q[0].AtLimit != core.QuotaAlert ||
		q[0].AlertAt != 0.8 || q[1].Budget != "quota.caller.nightly-job" {
		t.Fatalf("quotas %+v", q)
	}
	for body, want := range map[string]string{
		`{"limit_usd":1,"window":"month","at_limit":"block"}`:                                             "name at least one caller or tenant",
		`{"callers":["ci-bot"],"limit_usd":1,"window":"week","at_limit":"block"}`:                         `window must be day or month, not \"week\"`,
		`{"callers":["ci-bot"],"limit_usd":1,"window":"month","at_limit":"switch"}`:                       "switch_to is required when at_limit is switch",
		`{"callers":["ci-bot"],"limit_usd":1,"window":"month","at_limit":"switch","switch_to":"large-9"}`: "large-9, which does not exist",
		`{"callers":["ci-bot"],"limit_usd":1,"window":"month","at_limit":"block","split_by":["model"]}`:   "split_by",
	} {
		if _, raw := putQuotas(t, srv, "", body, http.StatusBadRequest); !strings.Contains(raw, want) {
			t.Errorf("%s: %s, want it to hold %q", body, raw, want)
		}
	}

	// A note set by hand on a quota's budget stays when the quota is written again.
	resp, raw := srv.Do(t, "GET", "/admin/v1/objects/budget/quota.caller.ci-bot", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get budget: %d %s", resp.StatusCode, raw)
	}
	var obj struct {
		Spec map[string]any `json:"spec"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	obj.Spec["note"] = "the build bot"
	spec, _ := json.Marshal(obj.Spec)
	putBudget(t, srv, "quota.caller.ci-bot", string(spec))
	one, _ := putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":4,"window":"month","at_limit":"switch","switch_to":"small-1"}`, http.StatusOK)
	if one.ChangeSet != nil || len(one.Changes) != 1 || one.Quotas[0].AtLimit != core.QuotaSwitch || one.Quotas[0].SwitchTo != "small-1" ||
		!strings.Contains(string(one.Changes[0].After), `"note":"the build bot"`) {
		t.Fatalf("switch: %+v", one)
	}
	if q := getQuotas(t, srv); len(q) != 2 || q[0].AtLimit != core.QuotaSwitch || q[0].SwitchTo != "small-1" {
		t.Fatalf("quotas after the switch: %+v", q)
	}

	if resp, raw := srv.Do(t, "PUT", "/admin/v1/quotas", req, core.HeaderReason, "quota test", "Authorization", "Bearer "+bot); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a call key's quota write: %d %s, want 403", resp.StatusCode, raw)
	}
}

// TestQuotaBlocksTenant: a block quota on a tenant refuses that tenant's call past the limit and no other tenant's,
// and the list shows it as the tenant's quota.
func TestQuotaBlocksTenant(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	callFor := func(tenant string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"metered-1","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.metered", core.HeaderTenant, tenant)
	}
	ans, _ := putQuotas(t, srv, "", `{"tenants":["t-acme"],"limit_usd":2,"window":"day","at_limit":"block"}`, http.StatusOK)
	if len(ans.Quotas) != 1 || ans.Quotas[0].Budget != "quota.tenant.t-acme" || ans.Quotas[0].Tenant != "t-acme" || ans.Quotas[0].Caller != "" {
		t.Fatalf("tenant quota: %+v", ans)
	}
	srv.WaitBudgetState(t)
	for call := 1; call <= 2; call++ {
		if resp, body := callFor("t-acme"); resp.StatusCode != http.StatusOK {
			t.Fatalf("t-acme call %d: %d %s", call, resp.StatusCode, body)
		}
	}
	if resp, body := callFor("t-acme"); resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "budget_exceeded") {
		t.Fatalf("t-acme call 3: %d %s", resp.StatusCode, body)
	}
	if resp, body := callFor("t-nimbus"); resp.StatusCode != http.StatusOK {
		t.Fatalf("t-nimbus: %d %s", resp.StatusCode, body)
	}
	srv.WaitBudgetState(t)
	if q := getQuotas(t, srv); len(q) != 1 || q[0].Tenant != "t-acme" || q[0].Window != core.BudgetDay || q[0].SpentUSD != 2 || q[0].Share != 1 {
		t.Fatalf("quotas %+v, want t-acme spent 2 of 2", q)
	}
}

// TestQuotaSpendAsTheBudgetCounts: a quota written again keeps the timezone, fail and exempt set by hand on its
// budget, and the spend its answer shows is what the budget counts, exempt models left out, as the list shows it.
func TestQuotaSpendAsTheBudgetCounts(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot := newCallKey(t, srv, "ci-bot")
	req := `{"callers":["ci-bot"],"limit_usd":4,"window":"month","at_limit":"alert"}`
	putQuotas(t, srv, "", req, http.StatusOK)
	if resp, body := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	putBudget(t, srv, "quota.caller.ci-bot", `{"match":{"caller":["ci-bot"]},"limit":4,"mode":"observe","timezone":"UTC","fail":"closed",`+
		`"exempt":[{"models":["metered-1"],"until":"2999-01-01T00:00:00Z"}]}`)
	srv.WaitBudgetState(t)
	q := getQuotas(t, srv)
	if len(q) != 1 || q[0].SpentUSD != 0 {
		t.Fatalf("listed %+v, want ci-bot's exempt call not counted", q)
	}
	for _, query := range []string{"?dry_run=true", ""} {
		ans, _ := putQuotas(t, srv, query, `{"callers":["ci-bot"],"limit_usd":8,"window":"month","at_limit":"alert"}`, http.StatusOK)
		if len(ans.Quotas) != 1 || ans.Quotas[0].SpentUSD != q[0].SpentUSD || ans.Quotas[0].LimitUSD != 8 {
			t.Fatalf("%s: answered %+v, want the spend the list shows, %v", query, ans.Quotas, q[0].SpentUSD)
		}
		if len(ans.Changes) != 1 || !strings.Contains(string(ans.Changes[0].After), `"exempt":[{"models":["metered-1"]`) ||
			!strings.Contains(string(ans.Changes[0].After), `"fail":"closed"`) || !strings.Contains(string(ans.Changes[0].After), `"timezone":"UTC"`) {
			t.Fatalf("%s: hand fields lost: %+v", query, ans.Changes)
		}
	}
}

// TestQuotaLeavesPlainBudgets: a budget that is not a quota, even one on the same caller, is not listed, and a quota
// write leaves it as it was, still enforcing. A budget named as a quota is refused out of a quota's shape, so a
// quota never stops showing while it still counts.
func TestQuotaLeavesPlainBudgets(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot := newCallKey(t, srv, "ci-bot")
	putBudget(t, srv, "ci-bot-cap", `{"match":{"caller":["ci-bot"]},"limit":1,"hard":true}`)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/budget/quota.caller.nightly-job",
		`{"spec":{"match":{"caller":["nightly-job"]},"split_by":["model"],"limit":5,"hard":true}}`, core.HeaderReason, "budget test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "budget quota.caller.nightly-job is named as a quota") {
		t.Fatalf("a quota name out of shape: %d %s", resp.StatusCode, body)
	}
	budgetSpec := func(name string) string {
		t.Helper()
		resp, raw := srv.Do(t, "GET", "/admin/v1/objects/budget/"+name, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get budget %s: %d %s", name, resp.StatusCode, raw)
		}
		var obj struct {
			Spec json.RawMessage `json:"spec"`
		}
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatal(err)
		}
		return string(obj.Spec)
	}
	capBefore := budgetSpec("ci-bot-cap")
	if q := getQuotas(t, srv); len(q) != 0 {
		t.Fatalf("plain budgets listed as quotas: %+v", q)
	}
	ans, _ := putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":50,"window":"month","at_limit":"alert"}`, http.StatusOK)
	if len(ans.Changes) != 1 || ans.Changes[0].Name != "quota.caller.ci-bot" {
		t.Fatalf("changes %+v, want only quota.caller.ci-bot", ans.Changes)
	}
	if got := budgetSpec("ci-bot-cap"); got != capBefore {
		t.Fatalf("ci-bot-cap changed: %s, was %s", got, capBefore)
	}
	// An edit that takes the quota out of its shape is refused: it stays listed.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/budget/quota.caller.ci-bot",
		`{"spec":{"match":{"caller":["ci-bot"]},"limit":50,"window":"week","mode":"observe"}}`, core.HeaderReason, "budget test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "budget quota.caller.ci-bot is named as a quota") {
		t.Fatalf("a week window on a quota: %d %s", resp.StatusCode, body)
	}
	if q := getQuotas(t, srv); len(q) != 1 || q[0].Budget != "quota.caller.ci-bot" {
		t.Fatalf("quotas %+v, want quota.caller.ci-bot alone", q)
	}
	srv.WaitBudgetState(t)
	if resp, body := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
		t.Fatalf("ci-bot call 1: %d %s", resp.StatusCode, body)
	}
	resp, body = callAs(t, srv, bot)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "ci-bot-cap") {
		t.Fatalf("ci-bot call 2: %d %s, want the plain budget ci-bot-cap still to block it", resp.StatusCode, body)
	}
}

// TestQuotaShapeThroughChangeSets: Budgets > Edit writes through a change set, so a quota keeps its shape there
// too, on a dry run as on the write; a new limit alone goes through, and a budget not named as a quota is written
// in any shape, as before.
func TestQuotaShapeThroughChangeSets(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	putQuotas(t, srv, "", `{"callers":["ci-bot"],"limit_usd":50,"window":"month","at_limit":"block"}`, http.StatusOK)
	week := `{"title":"Edit 1 budget","writes":[{"kind":"budget","name":"quota.caller.ci-bot","patch":{"window":"week"}}]}`
	for _, query := range []string{"dry_run=true", ""} {
		code, _, raw := postChangeSet(t, srv, query, week)
		if code != http.StatusBadRequest || !strings.Contains(raw, "budget quota.caller.ci-bot is named as a quota") {
			t.Fatalf("a week window through a change set (%q): %d %s", query, code, raw)
		}
	}
	limit := `{"title":"Edit 1 budget","writes":[{"kind":"budget","name":"quota.caller.ci-bot","patch":{"limit":80}}]}`
	if code, _, raw := postChangeSet(t, srv, "", limit); code != http.StatusOK {
		t.Fatalf("a new limit: %d %s", code, raw)
	}
	if q := getQuotas(t, srv); len(q) != 1 || q[0].LimitUSD != 80 || q[0].Window != core.BudgetMonth || q[0].AtLimit != core.QuotaBlock {
		t.Fatalf("quotas %+v, want quota.caller.ci-bot at 80 a month, blocking", q)
	}
	for _, name := range []string{"quota-ci-bot", "quotas.ci-bot", "ci-bot-week"} {
		putBudget(t, srv, name, `{"match":{"caller":["ci-bot"]},"limit":5,"window":"week","alert_at":[0.5,0.8],"hard":true}`)
	}
	if q := getQuotas(t, srv); len(q) != 1 {
		t.Fatalf("quotas %+v, want quota.caller.ci-bot alone", q)
	}
}

// TestQuotaFormerNameOnlyForCallers: a quota on a key's former name is refused on a dry run too, and only for a
// caller: a tenant may share the name.
func TestQuotaFormerNameOnlyForCallers(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	_, row := rolesNewKey(t, srv, "ci-bot", core.RoleCall)
	if resp, raw := srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename", `{"to":"ci-runner"}`, core.HeaderReason, "clearer name"); resp.StatusCode != http.StatusOK {
		t.Fatalf("rename: %d %s", resp.StatusCode, raw)
	}
	_, raw := putQuotas(t, srv, "?dry_run=true", `{"callers":["ci-bot"],"limit_usd":8,"window":"month","at_limit":"block"}`, http.StatusBadRequest)
	if !strings.Contains(raw, "caller ci-bot is a former name of key ci-runner") {
		t.Fatalf("a dry run on the old name: %s", raw)
	}
	ans, _ := putQuotas(t, srv, "", `{"tenants":["ci-bot"],"limit_usd":8,"window":"month","at_limit":"block"}`, http.StatusOK)
	if len(ans.Changes) != 1 || ans.Changes[0].Name != "quota.tenant.ci-bot" {
		t.Fatalf("a tenant named as the old caller: %+v", ans.Changes)
	}
}
