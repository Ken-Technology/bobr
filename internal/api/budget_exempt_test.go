// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// exemptSlice is budgetSlice (metered-1 on [fake-a] [fake-b], each call costing exactly 1, and operation
// support.metered on it) with model cheap-1 on fake-a at 1 and 2 USD per million and operation support.other
// on it. It answers the server, fake-a, and an exempt until one hour from now, in RFC 3339.
func exemptSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor, string) {
	t.Helper()
	srv, fakeA, _ := budgetSlice(t)
	srv.MustCLI(t, "model", "add", "cheap-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "op", "add", "support.other", "--group", "support", "--model", "cheap-1", "--max-tokens", "5")
	return srv, fakeA, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
}

// promoSpec is budget promo: support.metered, limit 100, metered-1 exempt until until.
func promoSpec(until string) string {
	return `{"match":{"operation":["support.metered"]},"limit":100,"exempt":[{"models":["metered-1"],"until":"` + until + `"}]}`
}

// explainAbove waits up to 10 seconds for budget name's counter to rise above 0, as its recount counts it.
func explainAbove(t *testing.T, srv *servertest.Server, name string) core.BudgetExplain {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		e := explainOf(t, srv, name)
		if e.Counter > 0 {
			return e
		}
		if time.Now().After(deadline) {
			t.Fatalf("explain %s: counter %g after 10 seconds, want above 0", name, e.Counter)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestExemptCallAddsNoSpend: calls on an exempt model are served and priced, and add nothing to the budget.
func TestExemptCallAddsNoSpend(t *testing.T) {
	srv, _, until := exemptSlice(t)
	putBudget(t, srv, "promo", promoSpec(until))
	var resps []*http.Response
	for call := 1; call <= 2; call++ {
		resp, body := budgetCall(t, srv, "support.metered", "metered-1")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", call, resp.StatusCode, body)
		}
		resps = append(resps, resp)
	}
	srv.Settle(t)
	for i, resp := range resps {
		if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].CostUSD != 1 {
			t.Fatalf("call %d rows %+v, want one costing exactly 1", i+1, rows)
		}
	}
	explainCounted(t, srv, "promo", 0)
}

// TestExemptCallAdmittedOverLimit: a spent hard budget refuses a call on another model and admits a call on
// the model it exempts, which no hold refuses; the budget check leaves it out for that call.
func TestExemptCallAdmittedOverLimit(t *testing.T) {
	srv, fakeA, until := exemptSlice(t)
	if resp, body := budgetCall(t, srv, "support.other", "cheap-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("support.other before the budget: %d %s", resp.StatusCode, body)
	}
	srv.Settle(t)
	putBudget(t, srv, "cap", `{"match":{"group":["support"]},"limit":0.000001,"hard":true,"exempt":[{"models":["metered-1"],"until":"`+until+`"}]}`)
	explainAbove(t, srv, "cap")
	srv.WaitBudgetState(t)

	resp, body := budgetCall(t, srv, "support.other", "cheap-1")
	var out struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusTooManyRequests || out.Error.Code != "budget_exceeded" {
		t.Fatalf("support.other on the spent budget: %d %s (%v), want 429 budget_exceeded", resp.StatusCode, body, err)
	}
	sent := len(fakeA.Requests())
	resp, body = budgetCall(t, srv, "support.metered", "metered-1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || len(fakeA.Requests()) != sent+1 {
		t.Fatalf("support.metered on the exempt model: %d vendor %q, fake-a requests %d after %d: %s",
			resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeA.Requests()), sent, body)
	}
	if hdr := resp.Header.Get(core.HeaderBudget); !strings.Contains(hdr, `name="cap"`) || !strings.Contains(hdr, "action=exempt") {
		t.Errorf("budget header %q, want cap and action=exempt", hdr)
	}

	key := checkKey(t, srv, "app", core.RoleCall)
	check, _ := getCheck(t, srv, key, url.Values{"operation": {"support.metered"}})
	if !check.WouldAdmit {
		t.Errorf("budget check %+v, want would_admit true", check)
	}
	for _, row := range check.Budgets {
		if row.Budget == "cap" {
			t.Errorf("budget check lists %+v, want no cap row", row)
		}
	}
	if check, _ := getCheck(t, srv, key, url.Values{"operation": {"support.other"}}); check.WouldAdmit {
		t.Errorf("budget check of support.other %+v, want would_admit false", check)
	}
}

// TestOtherBudgetCountsExemptCall: a budget that does not exempt the model counts the call.
func TestOtherBudgetCountsExemptCall(t *testing.T) {
	srv, _, until := exemptSlice(t)
	putBudget(t, srv, "promo", promoSpec(until))
	putBudget(t, srv, "all-chat", `{"match":{"operation":["support.metered"]},"limit":100}`)
	if resp, body := budgetCall(t, srv, "support.metered", "metered-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	srv.Settle(t)
	explainCounted(t, srv, "all-chat", 1)
	explainCounted(t, srv, "promo", 0)
}

// TestExemptRowMarker: a call no budget acted on is marked exempt by the budget that exempted it; a call
// another budget rerouted keeps that budget's mark.
func TestExemptRowMarker(t *testing.T) {
	srv, _, until := exemptSlice(t)
	putBudget(t, srv, "promo", promoSpec(until))
	resp, body := budgetCall(t, srv, "support.metered", "metered-1")
	hdr := resp.Header.Get(core.HeaderBudget)
	if resp.StatusCode != http.StatusOK || !strings.Contains(hdr, `name="promo"`) || !strings.Contains(hdr, "action=exempt") {
		t.Fatalf("call 1: %d budget %q: %s", resp.StatusCode, hdr, body)
	}
	srv.Settle(t)
	if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].CostUSD != 1 || rows[0].BudgetAction != core.BudgetExempt || rows[0].BudgetName != "promo" {
		t.Fatalf("call 1 rows %+v, want one costing 1 marked exempt by promo", rows)
	}

	// fake-a-cap counts call 1 and is spent. The router reads the counted state the refresh job reads every
	// 2 seconds, so it calls until a call is rerouted, within 10 seconds; one before that runs on fake-a,
	// marked exempt by promo.
	putBudget(t, srv, "fake-a-cap", `{"match":{"vendor":["fake-a"]},"limit":0.000001}`)
	explainAbove(t, srv, "fake-a-cap")
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, body = budgetCall(t, srv, "support.metered", "metered-1")
		hdr = resp.Header.Get(core.HeaderBudget)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call after fake-a-cap: %d %s", resp.StatusCode, body)
		}
		if resp.Header.Get(core.HeaderVendor) == "fake-b" {
			break
		}
		if !strings.Contains(hdr, `name="promo"`) || !strings.Contains(hdr, "action=exempt") || time.Now().After(deadline) {
			t.Fatalf("call after fake-a-cap: vendor %q budget %q, want fake-b rerouted by fake-a-cap within 10 seconds",
				resp.Header.Get(core.HeaderVendor), hdr)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !strings.Contains(hdr, `name="fake-a-cap"`) || !strings.Contains(hdr, "action=rerouted") {
		t.Fatalf("the rerouted call's budget header %q, want fake-a-cap and action=rerouted", hdr)
	}
	if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].Vendor != "fake-b" || rows[0].BudgetAction != core.BudgetRerouted ||
		rows[0].BudgetName != "fake-a-cap" {
		t.Fatalf("the rerouted call's rows %+v, want one on fake-b marked rerouted by fake-a-cap", rows)
	}
}

// TestIngestBudgetExempt: a row with budget_action exempt, which the budgets' call path writes, is accepted
// and stored, so an exported ledger imports again.
func TestIngestBudgetExempt(t *testing.T) {
	srv := servertest.Start(t)
	body := ingestBody(t, ingestRow(map[string]any{"external_id": "ingest-exempt", "budget_action": "exempt", "budget_name": "promo"}))
	resp, got := srv.Do(t, "POST", "/v1/ledger/calls", body)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":1,"skipped":0}` {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
	if err != nil || len(rows) != 1 || rows[0].BudgetAction != core.BudgetExempt || rows[0].BudgetName != "promo" {
		t.Fatalf("stored rows: %+v, %v", rows, err)
	}
}
