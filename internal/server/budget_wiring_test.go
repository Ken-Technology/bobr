// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestBudgetWiring checks the budgets contract through a whole server: the pass-through parts change no call,
// a budget is an object the registry checks and only an admin writes, and the budget routes answer not built.
func TestBudgetWiring(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderBudget) != "" {
		t.Fatalf("a call with no budgets: %d, %s %q: %s", resp.StatusCode, core.HeaderBudget, resp.Header.Get(core.HeaderBudget), body)
	}

	_, stderr, code := srv.CLI(t, "set", "budget", "nope", "--spec", `{"match":{"vendor":["no-such-vendor"]},"limit":1}`, "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "no-such-vendor") {
		t.Fatalf("a budget on a missing vendor: exit %d, %q", code, stderr)
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"change"}`, core.HeaderReason, "a change key")
	var created struct {
		Key string `json:"key"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &created) != nil || created.Key == "" {
		t.Fatalf("create a change key: %d %s", resp.StatusCode, body)
	}
	const spec = `{"spec":{"match":{"group":["support"]},"limit":100}}`
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/budget/x", spec, "Authorization", "Bearer "+created.Key, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
	wantAdminError(t, resp, body, http.StatusForbidden, "forbidden", "")

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/budget/x", spec, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin puts budget x: %d %s", resp.StatusCode, body)
	}
	changes, err := srv.Store.ListChanges(context.Background(), "demo", core.KindBudget, "", 0, 10)
	if err != nil || len(changes) != 1 || changes[0].Kind != core.KindBudget || changes[0].Name != "x" {
		t.Fatalf("budget change rows: %+v %v, want one for budget x", changes, err)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/budgets", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"x"`) {
		t.Fatalf("GET /admin/v1/budgets: %d %s, want 200 listing budget x", resp.StatusCode, body)
	}
}

// wantAdminError checks a status and an admin-format error code, and the message when message is not "".
func wantAdminError(t *testing.T, resp *http.Response, body []byte, status int, code, message string) {
	t.Helper()
	var v struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if resp.StatusCode != status || json.Unmarshal(body, &v) != nil || v.Error.Code != code {
		t.Fatalf("status %d, want %d with code %s: %s", resp.StatusCode, status, code, body)
	}
	if message != "" && v.Error.Message != message {
		t.Fatalf("error message %q, want %q", v.Error.Message, message)
	}
}
