// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/inbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The inbox commands against a real server: list as JSON and as a table, dismiss, and list the dismissed.
func TestInboxCLI(t *testing.T) {
	srv := servertest.Start(t)
	const id = "alert:slow:all:100"
	srv.API.Inbox().Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: id, Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: time.Now().Add(-time.Hour)}}, nil
	})

	var page inbox.Page
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "inbox", "list", "--json")), &page); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, it := range page.Items {
		ids = append(ids, it.ID)
	}
	if !slices.Contains(ids, id) || page.Counts.Open < 1 {
		t.Fatalf("inbox list --json: %v %+v", ids, page.Counts)
	}
	out := srv.MustCLI(t, "inbox", "list", "--kind", "alert")
	if !strings.Contains(out, "applied automatically this week\nKIND") || !strings.Contains(out, "Alert slow is firing.") || !strings.Contains(out, id) {
		t.Fatalf("inbox list printed:\n%s", out)
	}
	if out := srv.MustCLI(t, "inbox", "dismiss", "--id", id); out != "dismissed "+id+"\n" {
		t.Fatalf("inbox dismiss printed %q", out)
	}
	if out := srv.MustCLI(t, "inbox", "list", "--kind", "alert"); !strings.HasSuffix(out, "no inbox items\n") {
		t.Fatalf("after dismiss:\n%s", out)
	}
	if out := srv.MustCLI(t, "inbox", "list", "--state", "dismissed", "--kind", "alert"); !strings.Contains(out, id) {
		t.Fatalf("the dismissed list:\n%s", out)
	}
}

// The act commands against a real server: a dry run writes nothing, apply writes the price and prints its change,
// and undo reverts it. Each change row says why: the act commands are audited writes.
func TestInboxCLIAct(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	const id = "price_change:small-1:fake-a:000000000417"
	storeItem(t, srv, priceItem(id, core.Price{Input: 0.5, Output: 1.5}, core.InboxActApplyPrice, core.InboxActDismiss))
	last, err := srv.Store.LastChangeID(ctx, srv.Project)
	if err != nil {
		t.Fatal(err)
	}

	out := srv.MustCLI(t, "inbox", "apply", id, "--dry-run")
	if !strings.HasPrefix(out, "dry run: inbox item "+id+" would be applied; nothing was written\nwould write model small-1\n") {
		t.Fatalf("inbox apply --dry-run printed %q", out)
	}
	if got, _ := srv.Store.LastChangeID(ctx, srv.Project); got != last {
		t.Fatalf("the dry run wrote change %d", got)
	}
	if out := srv.MustCLI(t, "inbox", "list", "--kind", "price_change"); !strings.Contains(out, id) {
		t.Fatalf("the dry run moved the item:\n%s", out)
	}

	out = srv.MustCLI(t, "inbox", "apply", id)
	applied := mcpNewestChange(t, srv, core.KindModel, "small-1")
	if !strings.HasPrefix(out, fmt.Sprintf("inbox item %s is applied\nchange %d: model small-1\n", id, applied.ID)) || applied.Reason == "" {
		t.Fatalf("inbox apply printed %q; change %+v", out, applied)
	}
	if _, spec := modelObject(t, srv, "small-1"); entryPrice(t, spec, "fake-a") == nil || entryPrice(t, spec, "fake-a").Input != 0.5 {
		t.Fatalf("apply did not write fake-a's price: %+v", spec.Route)
	}

	out = srv.MustCLI(t, "inbox", "undo", id)
	undone := mcpNewestChange(t, srv, core.KindModel, "small-1")
	if !strings.HasPrefix(out, fmt.Sprintf("inbox item %s is undone\nchange %d: model small-1\n", id, undone.ID)) ||
		undone.RevertOf == nil || *undone.RevertOf != applied.ID {
		t.Fatalf("inbox undo printed %q; change %+v", out, undone)
	}
	if out := srv.MustCLI(t, "inbox", "list", "--state", "undone", "--kind", "price_change"); !strings.Contains(out, id) {
		t.Fatalf("the undone list:\n%s", out)
	}
	// A second undo is refused with the server's words, and a nonzero exit.
	if _, errOut, code := srv.CLI(t, "inbox", "undo", id); code == 0 || !strings.Contains(errOut, "undo takes an item that is auto_applied or applied") {
		t.Fatalf("a second undo: exit %d, stderr %q", code, errOut)
	}
}

// Dismiss and restore from the CLI and over MCP. Neither writes a change row: a dismissal changes no config.
func TestInboxCLIDismissWritesNoChange(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	const id = "alert:slow:all:417"
	srv.API.Inbox().Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: id, Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: time.Now().Add(-time.Hour)}}, nil
	})
	last, err := srv.Store.LastChangeID(ctx, srv.Project)
	if err != nil {
		t.Fatal(err)
	}

	if _, errOut, code := srv.CLI(t, "inbox", "dismiss"); code == 0 || !strings.Contains(errOut, "--id is required") {
		t.Fatalf("dismiss with no --id: exit %d, stderr %q", code, errOut)
	}
	if out := srv.MustCLI(t, "inbox", "dismiss", "--id", id); out != "dismissed "+id+"\n" {
		t.Fatalf("inbox dismiss printed %q", out)
	}
	if out := srv.MustCLI(t, "inbox", "dismiss", "--id", id, "--undo"); out != "restored "+id+"\n" {
		t.Fatalf("inbox dismiss --undo printed %q", out)
	}
	if out := srv.MustCLI(t, "inbox", "list", "--kind", "alert"); !strings.Contains(out, id) {
		t.Fatalf("the restored item does not show:\n%s", out)
	}

	res := mcpTool(t, srv, "inbox_dismiss", map[string]any{"id": []string{id}})
	if isErr, _ := res["isError"].(bool); isErr || !strings.Contains(mcpText(res), `"dismissed"`) {
		t.Fatalf("inbox_dismiss: %v", res)
	}
	res = mcpTool(t, srv, "inbox_list", map[string]any{"state": "dismissed", "kind": []string{"alert"}})
	if isErr, _ := res["isError"].(bool); isErr || !strings.Contains(mcpText(res), id) {
		t.Fatalf("inbox_list: %v", res)
	}
	res = mcpTool(t, srv, "inbox_dismiss", map[string]any{"id": []string{id}, "undo": true})
	if isErr, _ := res["isError"].(bool); isErr || !strings.Contains(mcpText(res), `"open"`) {
		t.Fatalf("inbox_dismiss undo: %v", res)
	}

	if got, _ := srv.Store.LastChangeID(ctx, srv.Project); got != last {
		changes, _ := srv.Store.ListChanges(ctx, srv.Project, "", "", 0, 10)
		t.Fatalf("a dismissal wrote change rows: %+v", changes)
	}
}
