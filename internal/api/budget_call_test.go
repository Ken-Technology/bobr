// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// budgetSlice starts a server with the slice and model metered-1 routed [fake-a] [fake-b], priced so a
// fake vendor's default answer (12 prompt and 5 completion tokens) costs exactly 1, and operation
// support.metered on it with max tokens 5.
func budgetSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	srv.MustCLI(t, "model", "add", "metered-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "50000", "--price-output", "80000")
	srv.MustCLI(t, "op", "add", "support.metered", "--group", "support", "--model", "metered-1", "--max-tokens", "5")
	return srv, fakeA, fakeB
}

func putBudget(t *testing.T, srv *servertest.Server, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/budget/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "budget test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put budget %s: %d %s", name, resp.StatusCode, body)
	}
}

// budgetCall makes one chat call of the operation.
func budgetCall(t *testing.T, srv *servertest.Server, op, model string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, op)
}

func callRows(t *testing.T, srv *servertest.Server, resp *http.Response) []core.CallRow {
	t.Helper()
	id := resp.Header.Get(core.HeaderCallID)
	r, body := srv.Do(t, "GET", "/admin/v1/calls/"+id, "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("get call %s: %d %s", id, r.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Attempts
}

// runReroute runs the reroute scenario: budget fake-a-monthly caps fake-a at 3, and four calls of
// support.metered cost 1 each.
func runReroute(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv, fakeA, _ := budgetSlice(t)
	putBudget(t, srv, "fake-a-monthly", `{"match":{"vendor":["fake-a"]},"limit":3}`)
	srv.WaitBudgetState(t)
	for call := 1; call <= 3; call++ {
		resp, body := budgetCall(t, srv, "support.metered", "metered-1")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderBudget) != "" {
			t.Fatalf("call %d: %d vendor %q budget %q: %s", call, resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderBudget), body)
		}
		if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].CostUSD != 1 {
			t.Fatalf("call %d rows %+v, want one costing exactly 1", call, rows)
		}
	}
	resp, body := budgetCall(t, srv, "support.metered", "metered-1")
	hdr := resp.Header.Get(core.HeaderBudget)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" ||
		!strings.Contains(hdr, `name="fake-a-monthly"`) || !strings.Contains(hdr, "action=rerouted") {
		t.Fatalf("call 4: %d vendor %q budget %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), hdr, body)
	}
	if n := len(fakeA.Requests()); n != 3 {
		t.Errorf("fake-a got %d requests, want 3", n)
	}
	rows := callRows(t, srv, resp)
	if len(rows) != 1 || rows[0].Vendor != "fake-b" || rows[0].BudgetAction != core.BudgetRerouted || rows[0].BudgetName != "fake-a-monthly" {
		t.Fatalf("call 4 rows %+v, want one on fake-b marked rerouted by fake-a-monthly", rows)
	}
	return srv, fakeA
}

func TestBudgetReroutes(t *testing.T) {
	runReroute(t)
}

func TestBudgetOver(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	putBudget(t, srv, "metered-op", `{"match":{"operation":["support.metered"]},"limit":2}`)
	srv.WaitBudgetState(t)
	for call := 1; call <= 2; call++ {
		resp, body := budgetCall(t, srv, "support.metered", "metered-1")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderBudget) != "" {
			t.Fatalf("call %d: %d budget %q: %s", call, resp.StatusCode, resp.Header.Get(core.HeaderBudget), body)
		}
	}
	resp, body := budgetCall(t, srv, "support.metered", "metered-1")
	hdr := resp.Header.Get(core.HeaderBudget)
	if resp.StatusCode != http.StatusOK || !strings.Contains(hdr, `name="metered-op"`) || !strings.Contains(hdr, "action=over") {
		t.Fatalf("call 3: %d budget %q: %s", resp.StatusCode, hdr, body)
	}
	if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].BudgetAction != core.BudgetOver || rows[0].BudgetName != "metered-op" {
		t.Fatalf("call 3 rows %+v, want one marked over", rows)
	}
}

func TestBudgetBlocked(t *testing.T) {
	srv, fakeA, fakeB := budgetSlice(t)
	putBudget(t, srv, "op-cap", `{"match":{"operation":["support.metered"]},"limit":2,"hard":true}`)
	srv.WaitBudgetState(t)
	for call := 1; call <= 2; call++ {
		if resp, body := budgetCall(t, srv, "support.metered", "metered-1"); resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", call, resp.StatusCode, body)
		}
	}
	resp, body := budgetCall(t, srv, "support.metered", "metered-1")
	var out struct {
		Error struct {
			Code, Type string
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusTooManyRequests ||
		out.Error.Code != "budget_exceeded" || out.Error.Type != "insufficient_quota" {
		t.Fatalf("call 3: %d %s (%v)", resp.StatusCode, body, err)
	}
	if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || ra <= 0 {
		t.Errorf("Retry-After %q, want above 0", resp.Header.Get("Retry-After"))
	}
	if a, b := len(fakeA.Requests()), len(fakeB.Requests()); a+b != 2 {
		t.Errorf("the vendors got %d and %d requests, want 2 in all: the third call was sent", a, b)
	}
	rows := callRows(t, srv, resp)
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBudget ||
		rows[0].BudgetAction != core.BudgetBlocked || rows[0].BudgetName != "op-cap" {
		t.Fatalf("call 3 rows %+v, want one error row of kind budget marked blocked by op-cap", rows)
	}
}

func TestBudgetObserve(t *testing.T) {
	srv, fakeA, _ := budgetSlice(t)
	putBudget(t, srv, "watch", `{"match":{"operation":["support.reply"]},"limit":0.00001,"mode":"observe"}`)
	for call := 1; call <= 2; call++ {
		resp, body := budgetCall(t, srv, "support.reply", "small-1")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderBudget) != "" {
			t.Fatalf("call %d: %d vendor %q budget %q: %s", call, resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderBudget), body)
		}
		if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].BudgetAction != "" {
			t.Fatalf("call %d rows %+v, want one with no budget action", call, rows)
		}
	}
	if n := len(fakeA.Requests()); n != 2 {
		t.Errorf("fake-a got %d requests, want 2", n)
	}
}

func TestCounterEqualsLedger(t *testing.T) {
	srv, _ := runReroute(t)
	srv.Settle(t)
	ctx := context.Background()
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	spec := snap.Budgets["fake-a-monthly"]
	rows, _, err := srv.Store.ListCalls(ctx, srv.Project, core.CallFilter{Vendor: "fake-a", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	ledger := 0.0
	for _, r := range rows {
		if r.Trusted {
			ledger += r.CostUSD
		}
	}
	start, _ := spec.WindowAt(rows[0].StartedAt)
	counts, _, err := srv.Store.BudgetState(ctx, srv.Project, []core.BudgetKey{{Budget: "fake-a-monthly", DefHash: spec.CountHash(), WindowStart: start}})
	if err != nil {
		t.Fatal(err)
	}
	counter := 0.0
	for _, v := range counts[0].Buckets {
		counter += v
	}
	if ledger != 3 || math.Abs(counter-ledger) > 1e-9 {
		t.Fatalf("counter %g, ledger %g; want both 3", counter, ledger)
	}
}
