// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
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
