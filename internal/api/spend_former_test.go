// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Spend and the call list follow the project's former names: two calls on support.reply, then the operation is
// known as support.answer.
func TestSpendByFormerName(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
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
	if got := keys(spendGet(t, srv, "?by=operation")); len(got) != 1 || got[0] != "support.reply" {
		t.Fatalf("spend by operation before the rename: %v", got)
	}

	if err := srv.Store.RecordRename(ctx, "demo", core.KindOperation, "support.reply", "support.answer"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	rows := spendGet(t, srv, "?by=operation")
	if len(rows) != 1 || rows[0].Key != "support.answer" || rows[0].Calls != 2 {
		t.Fatalf("spend by operation after the rename: %+v, want one support.answer row with 2 calls", rows)
	}
	if rows := spendGet(t, srv, "?by=group&operation=support.answer"); len(rows) != 1 || rows[0].Key != "support" || rows[0].Calls != 2 {
		t.Fatalf("spend filtered on the current name: %+v", rows)
	}

	// The call list's filter on the current name finds the old rows, each still showing the name it was written with.
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?operation=support.answer", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("calls: %d %s", resp.StatusCode, body)
	}
	var ans struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	if len(ans.Calls) != 2 || ans.Calls[0].Operation != "support.reply" || ans.Calls[1].Operation != "support.reply" {
		t.Fatalf("calls filtered on the current name: %s", body)
	}
}
