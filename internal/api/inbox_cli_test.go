// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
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
