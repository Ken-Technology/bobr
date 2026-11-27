// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// checkKey creates a key with the role through `bobr key create <name> --role <role>` and returns it.
func checkKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &out); err != nil || out.Key == "" {
		t.Fatalf("create %s key %s: %v", role, name, err)
	}
	return out.Key
}

// checkCall makes one chat call of the operation for the tenant ("" for none) and fails unless it answers 200.
func checkCall(t *testing.T, srv *servertest.Server, op, model, tenant string) {
	t.Helper()
	header := []string{core.HeaderOperation, op}
	if tenant != "" {
		header = append(header, core.HeaderTenant, tenant)
	}
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"Say hi"}]}`, header...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call %s for tenant %q: %d %s", op, tenant, resp.StatusCode, body)
	}
}

// getCheck sends GET /admin/v1/budget-check with the query, as key, and decodes a 200 answer both as a
// BudgetCheck and as a plain map, for the keys it holds.
func getCheck(t *testing.T, srv *servertest.Server, key string, q url.Values) (core.BudgetCheck, map[string]any) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/budget-check?"+q.Encode(), "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("budget check %s: %d %s", q.Encode(), resp.StatusCode, body)
	}
	var c core.BudgetCheck
	var raw map[string]any
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if c.Budgets == nil {
		t.Fatalf("budget check %s: budgets is not a list: %s", q.Encode(), body)
	}
	return c, raw
}

// checkQuery is the query of a check of the operation for the tenant ("" for none).
func checkQuery(op, tenant string) url.Values {
	q := url.Values{"operation": {op}}
	if tenant != "" {
		q.Set("tenant", tenant)
	}
	return q
}

// capSpec is budget cap: hard on support.reply, one bucket per tenant, spent by one call.
const capSpec = `{"match":{"operation":["support.reply"]},"split_by":["tenant"],"limit":0.000001,"hard":true}`

// spendSoft sets the budget to soft, makes the call that spends it, waits until the call is counted, and
// then sets the budget to hard. A hard budget holds a call's expected cost before the call is sent and
// refuses a call its bucket cannot cover, so one call can spend a limit below that cost only while the
// budget is soft. The count hash leaves out hard, so the spend carries over.
func spendSoft(t *testing.T, srv *servertest.Server, name, soft, hard string, call func()) {
	t.Helper()
	srv.MustCLI(t, "set", "budget", name, "--spec", soft, "--reason", "test")
	call()
	srv.Settle(t)
	srv.MustCLI(t, "set", "budget", name, "--spec", hard, "--reason", "test")
}

// capSoftSpec is capSpec, soft.
const capSoftSpec = `{"match":{"operation":["support.reply"]},"split_by":["tenant"],"limit":0.000001}`

func TestBudgetCheckSpentTenant(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	spendSoft(t, srv, "cap", capSoftSpec, capSpec, func() {
		checkCall(t, srv, "support.reply", "small-1", "t-new") // 12 input and 5 output tokens: 0.000022
	})

	c, raw := getCheck(t, srv, key, checkQuery("support.reply", "t-new"))
	if c.Operation != "support.reply" || c.Tenant != "t-new" || c.WouldAdmit || len(c.Budgets) != 1 {
		t.Fatalf("check for t-new: %+v; want support.reply, t-new, would_admit false and one row", c)
	}
	row := c.Budgets[0]
	if row.Budget != "cap" || row.Bucket != "tenant=t-new" || row.Metric != core.BudgetUSD || row.Remaining != 0 || !row.Hard ||
		row.Mode != core.BudgetEnforce || row.WouldAdmit || row.ResetsAt == nil || row.Limit != 0.000001 || !(row.Spent >= 0.000022) {
		t.Errorf("row %+v; want cap, tenant=t-new, usd, spent 0.000022, limit 0.000001, remaining 0, hard, enforce, would_admit false, resets_at", row)
	}
	if _, ok := raw["switch_to"]; ok {
		t.Errorf("check with no switch has switch_to: %v", raw)
	}

	c, _ = getCheck(t, srv, key, checkQuery("support.reply", "t-other"))
	if !c.WouldAdmit || len(c.Budgets) != 1 {
		t.Fatalf("check for t-other: %+v; want would_admit true and one row", c)
	}
	if row := c.Budgets[0]; row.Bucket != "tenant=t-other" || row.Spent != 0 || row.Remaining != 0.000001 || !row.WouldAdmit {
		t.Errorf("t-other row %+v; want tenant=t-other, spent 0, remaining 0.000001, would_admit true", row)
	}

	// The CLI, with a read key, prints the same answer.
	read := checkKey(t, srv, "reader", core.RoleRead)
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = read
	out, errOut, code := srv.CLI(t, "budget", "check", "--op", "support.reply", "--tenant", "t-new", "--json")
	srv.Env["BOBR_KEY"] = admin
	if code != 0 {
		t.Fatalf("bobr budget check: exit %d: %s", code, errOut)
	}
	var viaCLI core.BudgetCheck
	if err := json.Unmarshal([]byte(out), &viaCLI); err != nil {
		t.Fatal(err)
	}
	direct, _ := getCheck(t, srv, key, checkQuery("support.reply", "t-new"))
	if a, b := mustJSON(t, viaCLI), mustJSON(t, direct); a != b {
		t.Errorf("bobr budget check printed %s, the route answers %s", a, b)
	}
	srv.Env["BOBR_KEY"] = read
	text := srv.MustCLI(t, "budget", "check", "--op", "support.reply", "--tenant", "t-new")
	srv.Env["BOBR_KEY"] = admin
	if !strings.HasPrefix(text, "would admit: no\n") || !strings.Contains(text, "BUDGET") || !strings.Contains(text, "tenant=t-new") {
		t.Errorf("bobr budget check printed %q; want would admit: no, then the table", text)
	}
}

func TestBudgetCheckRerouteIsAdmitted(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	spendSoft(t, srv, "a-cap", `{"match":{"vendor":["fake-a"]},"limit":0.000001}`, `{"match":{"vendor":["fake-a"]},"limit":0.000001,"hard":true}`,
		func() { checkCall(t, srv, "support.reply", "small-1", "") })

	c, _ := getCheck(t, srv, key, checkQuery("support.reply", ""))
	if !c.WouldAdmit || len(c.Budgets) != 1 {
		t.Fatalf("check: %+v; want would_admit true, since fake-b is left, and one row", c)
	}
	if row := c.Budgets[0]; row.Budget != "a-cap" || row.Bucket != "" || row.Remaining != 0 || !row.Hard || row.WouldAdmit {
		t.Errorf("row %+v; want a-cap, bucket \"\", remaining 0, hard, would_admit false", row)
	}
}

// switchResolver stands in for task 21's switch: while on, it sets BudgetSwitch on a copy of the inner answer.
type switchResolver struct {
	inner core.Resolver
	on    *atomic.Bool
}

func (r switchResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := r.inner.Resolve(ctx, snap, in)
	if err != nil || !r.on.Load() {
		return res, err
	}
	cp := *res
	cp.BudgetSwitch = &core.BudgetSwitch{From: "big-1", To: "small-1", Budgets: []string{"cap"}}
	return &cp, nil
}

func TestBudgetCheckSwitched(t *testing.T) {
	on := &atomic.Bool{}
	srv := servertest.Start(t, func(p *api.Parts) { p.Resolver = switchResolver{inner: p.Resolver, on: on} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	spendSoft(t, srv, "cap", capSoftSpec, capSpec, func() { checkCall(t, srv, "support.reply", "small-1", "t-new") })

	on.Store(true)
	c, _ := getCheck(t, srv, key, checkQuery("support.reply", "t-new"))
	if c.SwitchTo != "small-1" || !c.WouldAdmit || len(c.Budgets) != 1 {
		t.Fatalf("switched check: %+v; want switch_to small-1, would_admit true and one row", c)
	}
	if row := c.Budgets[0]; row.Budget != "cap" || row.Remaining != 0 || row.WouldAdmit {
		t.Errorf("row %+v; want cap with remaining 0 and would_admit false", row)
	}

	on.Store(false)
	c, raw := getCheck(t, srv, key, checkQuery("support.reply", "t-new"))
	if _, ok := raw["switch_to"]; ok || c.WouldAdmit {
		t.Errorf("check with no switch: %v; want no switch_to key and would_admit false", raw)
	}
}

func TestBudgetCheckSoftAndObserve(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	srv.MustCLI(t, "set", "budget", "soft-cap", "--spec", `{"match":{"operation":["support.reply"]},"limit":0.000001}`, "--reason", "test")
	srv.MustCLI(t, "set", "budget", "watch", "--spec", `{"match":{"operation":["support.reply"]},"limit":0.000001,"mode":"observe"}`, "--reason", "test")
	checkCall(t, srv, "support.reply", "small-1", "")
	srv.Settle(t)

	c, _ := getCheck(t, srv, key, checkQuery("support.reply", ""))
	if !c.WouldAdmit || len(c.Budgets) != 2 {
		t.Fatalf("check: %+v; want would_admit true and two rows", c)
	}
	for i, want := range []struct {
		name string
		mode core.BudgetMode
	}{{"soft-cap", core.BudgetEnforce}, {"watch", core.BudgetObserve}} {
		row := c.Budgets[i]
		if row.Budget != want.name || row.Mode != want.mode || row.Hard || row.Remaining != 0 || !row.WouldAdmit {
			t.Errorf("row %d %+v; want %s, mode %s, soft, remaining 0, would_admit true", i, row, want.name, want.mode)
		}
	}
}

func TestBudgetCheckRefusals(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	for _, tc := range []struct {
		what, query, auth string
		status            int
		code              string
	}{
		{"no operation", "tenant=t-new", "Bearer " + key, http.StatusBadRequest, "invalid"},
		{"a 300-byte tenant", "operation=support.reply&tenant=" + strings.Repeat("t", 300), "Bearer " + key, http.StatusBadRequest, "invalid"},
		{"no key", "operation=support.reply", "", http.StatusUnauthorized, "unauthorized"},
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/budget-check?"+tc.query, "", "Authorization", tc.auth)
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if resp.StatusCode != tc.status || e.Error.Code != tc.code {
			t.Errorf("%s: %d %s; want %d %s", tc.what, resp.StatusCode, body, tc.status, tc.code)
		}
	}
}

// resolveJSON answers GET /admin/v1/resolve for the operation, as key, as a plain map.
func resolveJSON(t *testing.T, srv *servertest.Server, key, op string) map[string]any {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation="+url.QueryEscape(op), "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve %s: %d %s", op, resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestResolveNoDirectFallback(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	srv.MustCLI(t, "set", "budget", "cap", "--spec", capSpec, "--reason", "test")
	if v := resolveJSON(t, srv, key, "support.reply")["no_direct_fallback"]; v != true {
		t.Errorf("resolve support.reply under hard budget cap: no_direct_fallback %v, want true", v)
	}

	srv.MustCLI(t, "op", "add", "support.other", "--group", "support", "--model", "small-1")
	if v, ok := resolveJSON(t, srv, key, "support.other")["no_direct_fallback"]; ok {
		t.Errorf("resolve support.other, under no hard budget: no_direct_fallback %v, want no such key", v)
	}
	srv.MustCLI(t, "set", "budget", "other-soft", "--spec", `{"match":{"operation":["support.other"]},"limit":0.000001}`, "--reason", "test")
	if v, ok := resolveJSON(t, srv, key, "support.other")["no_direct_fallback"]; ok {
		t.Errorf("resolve support.other, under a soft budget: no_direct_fallback %v, want no such key", v)
	}

	srv.MustCLI(t, "delete", "budget", "cap", "--reason", "test")
	if v, ok := resolveJSON(t, srv, key, "support.reply")["no_direct_fallback"]; ok {
		t.Errorf("resolve support.reply after cap was deleted: no_direct_fallback %v, want no such key", v)
	}
}

// TestBudgetCheckAcceptanceStep12 is acceptance step 12: tenant-cap, a hard budget on support.metered split by
// tenant with limit 3, spent 3 for t-new.
func TestBudgetCheckAcceptanceStep12(t *testing.T) {
	srv, _, _ := budgetSlice(t) // a call of support.metered costs exactly 1
	key := checkKey(t, srv, "app", core.RoleCall)
	putBudget(t, srv, "tenant-cap", `{"match":{"operation":["support.metered"]},"split_by":["tenant"],"limit":3,"hard":true}`)
	srv.WaitBudgetState(t)
	for range 3 {
		checkCall(t, srv, "support.metered", "metered-1", "t-new")
	}
	srv.Settle(t)

	c, _ := getCheck(t, srv, key, checkQuery("support.metered", "t-new"))
	if c.WouldAdmit || len(c.Budgets) != 1 {
		t.Fatalf("check: %+v; want would_admit false and one row", c)
	}
	if row := c.Budgets[0]; row.Budget != "tenant-cap" || row.Bucket != "tenant=t-new" || row.Spent != 3 || row.Remaining != 0 || !row.Hard || row.WouldAdmit {
		t.Errorf("row %+v; want tenant-cap, tenant=t-new, spent 3, remaining 0, hard, would_admit false", row)
	}
	if v := resolveJSON(t, srv, key, "support.metered")["no_direct_fallback"]; v != true {
		t.Errorf("resolve support.metered: no_direct_fallback %v, want true", v)
	}
	if v, ok := resolveJSON(t, srv, key, "support.reply")["no_direct_fallback"]; ok {
		t.Errorf("resolve support.reply: no_direct_fallback %v, want no such key", v)
	}
}

// A tenant over 128 characters, or one with a comma, names no bucket. A hard budget refuses the call then,
// so the check lists it with bucket "" and would_admit false; a soft budget counts nothing and is not listed.
func TestBudgetCheckUnbucketed(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	srv.MustCLI(t, "set", "budget", "cap", "--spec", capSpec, "--reason", "test")
	srv.MustCLI(t, "set", "budget", "soft-cap", "--spec", capSoftSpec, "--reason", "test")
	for _, tenant := range []string{strings.Repeat("a", 129), "a,b"} {
		c, _ := getCheck(t, srv, key, checkQuery("support.reply", tenant))
		if c.WouldAdmit || len(c.Budgets) != 1 {
			t.Fatalf("check for %.10q: %+v; want would_admit false and one row", tenant, c)
		}
		if row := c.Budgets[0]; row.Budget != "cap" || row.Bucket != "" || row.Spent != 0 || row.Remaining != 0 || !row.Hard || row.WouldAdmit {
			t.Errorf("row for %.10q: %+v; want cap, bucket \"\", spent 0, remaining 0, hard, would_admit false", tenant, row)
		}
	}
}

// noLockStore fails a read of the budget state that takes the budgets lock, which ledger batches hold
// while they count.
type noLockStore struct{ core.Store }

func (noLockStore) BudgetState(ctx context.Context, project string, keys []core.BudgetKey) ([]core.BudgetCount, uint64, error) {
	return nil, 0, errors.New("the budget check took the budgets lock")
}

// The check reads the counters without the budgets lock, so it never waits on ledger batches.
func TestBudgetCheckTakesNoLock(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = noLockStore{p.Store} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := checkKey(t, srv, "app", core.RoleCall)
	srv.MustCLI(t, "set", "budget", "cap", "--spec", capSoftSpec, "--reason", "test")
	checkCall(t, srv, "support.reply", "small-1", "t-new")
	srv.Settle(t)
	c, _ := getCheck(t, srv, key, checkQuery("support.reply", "t-new"))
	if len(c.Budgets) != 1 || !(c.Budgets[0].Spent >= 0.000022) {
		t.Fatalf("check: %+v; want one row with the call's spend", c)
	}
}
