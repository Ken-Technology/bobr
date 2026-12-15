// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// newCallKey creates a key of role call named name and returns it.
func newCallKey(t *testing.T, srv *servertest.Server, name string) string {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+name+`","role":"call"}`, core.HeaderReason, "caller test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key %s: %d %s", name, resp.StatusCode, body)
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Key == "" {
		t.Fatalf("create key %s: %s (%v)", name, body, err)
	}
	return out.Key
}

// callAs makes one chat call of support.metered with key.
func callAs(t *testing.T, srv *servertest.Server, key string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"metered-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.metered", "Authorization", "Bearer "+key)
}

// TestBudgetMatchesCaller: a hard budget on one caller blocks that caller's third call of cost 1 and no one else's,
// and the budget check answers for the key that asks.
func TestBudgetMatchesCaller(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot, job := newCallKey(t, srv, "ci-bot"), newCallKey(t, srv, "nightly-job")
	putBudget(t, srv, "ci-bot-cap", `{"match":{"caller":["ci-bot"]},"limit":2,"hard":true}`)
	srv.WaitBudgetState(t)
	for call := 1; call <= 2; call++ {
		if resp, body := callAs(t, srv, bot); resp.StatusCode != http.StatusOK {
			t.Fatalf("ci-bot call %d: %d %s", call, resp.StatusCode, body)
		}
	}
	resp, body := callAs(t, srv, bot)
	var out struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusTooManyRequests || out.Error.Code != "budget_exceeded" {
		t.Fatalf("ci-bot call 3: %d %s (%v)", resp.StatusCode, body, err)
	}
	if rows := callRows(t, srv, resp); len(rows) != 1 || rows[0].Caller != "ci-bot" || rows[0].BudgetName != "ci-bot-cap" {
		t.Fatalf("ci-bot call 3 rows %+v", rows)
	}
	if resp, body := callAs(t, srv, job); resp.StatusCode != http.StatusOK {
		t.Fatalf("nightly-job: %d %s", resp.StatusCode, body)
	}

	// The budget check reads the caller from the key that asks: ci-bot's next call would be refused, and
	// nightly-job's would not add to ci-bot's budget at all.
	q := checkQuery("support.metered", "")
	if c, _ := getCheck(t, srv, bot, q); c.WouldAdmit || len(c.Budgets) != 1 || c.Budgets[0].Budget != "ci-bot-cap" {
		t.Errorf("check as ci-bot: %+v, want refused by ci-bot-cap", c)
	}
	if c, _ := getCheck(t, srv, job, q); !c.WouldAdmit || len(c.Budgets) != 0 {
		t.Errorf("check as nightly-job: %+v, want admitted with no budget", c)
	}
}

// TestSpendByCallerRoute: spend splits by caller and keeps one caller's calls.
func TestSpendByCallerRoute(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	bot, job := newCallKey(t, srv, "ci-bot"), newCallKey(t, srv, "nightly-job")
	for _, key := range []string{bot, bot, job} {
		if resp, body := callAs(t, srv, key); resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	rows := spendGet(t, srv, "?by=caller")
	if keys := payerKeys(rows); !slices.Equal(keys, []string{"ci-bot", "nightly-job"}) || rows[0].Calls != 2 || rows[1].Calls != 1 {
		t.Fatalf("by=caller: %+v", rows)
	}
	one := spendGet(t, srv, "?by=operation&caller=nightly-job")
	if len(one) != 1 || one[0].Key != "support.metered" || one[0].Calls != 1 {
		t.Fatalf("caller=nightly-job: %+v", one)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/spend?by=callers", ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("by=callers: %d, want 400", resp.StatusCode)
	}
}

// TestBudgetCallerSwitch: a hard budget on one caller with switch_to moves that caller's third call to the
// cheaper model and leaves another caller's call on its own model, and GET /admin/v1/resolve, asked with each
// key, answers the model that key's call runs on.
func TestBudgetCallerSwitch(t *testing.T) {
	srv := switchSlice(t)
	bot, job := newCallKey(t, srv, "ci-bot"), newCallKey(t, srv, "nightly-job")
	putBudget(t, srv, "chat-credits", `{"match":{"caller":["ci-bot"]},"limit":2,"hard":true,"switch_to":"small-1"}`)
	srv.WaitBudgetState(t)
	chat := func(key string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"metered-1","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.chat", "Authorization", "Bearer "+key)
	}
	for call := 1; call <= 2; call++ {
		resp, body := chat(bot)
		wantModel(t, fmt.Sprintf("ci-bot call %d", call), resp, body, "metered-1")
	}
	resp, body := chat(bot)
	wantSwitched(t, srv, "ci-bot call 3", resp, body)
	resp, body = chat(job)
	wantModel(t, "nightly-job", resp, body, "metered-1")

	if m := resolveJSON(t, srv, bot, "support.chat")["model_name"]; m != "small-1" {
		t.Errorf("resolve as ci-bot: model %v, want small-1, the model its call runs on", m)
	}
	if m := resolveJSON(t, srv, job, "support.chat")["model_name"]; m != "metered-1" {
		t.Errorf("resolve as nightly-job: model %v, want metered-1", m)
	}
}

// TestSpendCallerChecks: rows with no caller sum under an empty key, a caller filter keeps no row of another
// caller, and a bad caller filter is 400 invalid naming it.
func TestSpendCallerChecks(t *testing.T) {
	srv := payerServer(t) // five rows written with no caller
	if rows := spendGet(t, srv, "?by=caller"); len(rows) != 1 || rows[0].Key != "" || rows[0].Calls != 5 {
		t.Fatalf("by=caller over rows with no caller: %+v, want one row with an empty key and 5 calls", rows)
	}
	if rows := spendGet(t, srv, "?caller=ci-bot"); len(rows) != 0 {
		t.Fatalf("caller=ci-bot over rows with no caller: %+v, want none", rows)
	}
	for _, q := range []string{"?caller=" + strings.Repeat("x", 257), "?caller=a%0Ab"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/spend"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "caller must be at most 256 bytes of plain text")
	}
}
