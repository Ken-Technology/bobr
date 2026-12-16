// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Spend and the call list follow the project's former names: two calls on support.reply, then the operation is
// renamed support.answer. Once an operation holds support.reply again, that name means it, and its rows are its own.
func TestSpendByFormerName(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for range 2 {
		if code := spendCall(t, srv, "support.reply"); code != http.StatusOK {
			t.Fatalf("call on support.reply: status %d", code)
		}
	}
	keys := func(rows []core.SpendRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Key)
		}
		return out
	}
	calls := func(operation string) []core.CallRow {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/calls?operation="+operation, "")
		var ans struct {
			Calls []core.CallRow `json:"calls"`
		}
		if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("calls of %s: %d %s", operation, resp.StatusCode, body)
		}
		return ans.Calls
	}
	if got := keys(spendGet(t, srv, "?by=operation")); len(got) != 1 || got[0] != "support.reply" {
		t.Fatalf("spend by operation before the rename: %v", got)
	}

	fakeRename(t, srv, core.KindOperation, "support.reply", "support.answer")
	rows := spendGet(t, srv, "?by=operation")
	if len(rows) != 1 || rows[0].Key != "support.answer" || rows[0].Calls != 2 {
		t.Fatalf("spend by operation after the rename: %+v, want one support.answer row with 2 calls", rows)
	}
	if rows := spendGet(t, srv, "?by=group&operation=support.answer"); len(rows) != 1 || rows[0].Key != "support" || rows[0].Calls != 2 {
		t.Fatalf("spend filtered on the current name: %+v", rows)
	}
	// The call list's filter on the current name finds the old rows, each still showing the name it was written with.
	if got := calls("support.answer"); len(got) != 2 || got[0].Operation != "support.reply" || got[1].Operation != "support.reply" {
		t.Fatalf("calls filtered on the current name: %+v", got)
	}

	// A live operation called support.reply again: the name means it, in spend and in the call list.
	srv.MustCLI(t, "op", "add", "support.reply", "--group", "support", "--model", "small-1")
	if rows := spendGet(t, srv, "?by=operation"); len(rows) != 1 || rows[0].Key != "support.reply" || rows[0].Calls != 2 {
		t.Fatalf("spend by operation once support.reply is live again: %+v, want one support.reply row with 2 calls", rows)
	}
	if got := calls("support.answer"); len(got) != 0 {
		t.Fatalf("calls of support.answer once support.reply is live again: %+v, want none", got)
	}
}
