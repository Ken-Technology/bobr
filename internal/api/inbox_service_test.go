// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/inbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// api.New builds the inbox on the server's own parts: an open item of the catalog review queue shows as one
// catalog_review item, and dismissing it hides it from the inbox and leaves the queue alone.
func TestInboxServiceCatalogReview(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	svc := srv.API.Inbox()
	if svc == nil {
		t.Fatal("api.New built no inbox")
	}
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	details, _ := json.Marshal(map[string]string{"vendor": "fake-a", "id": "small-1-1214", "reason": "no catalog model has this id"})
	r, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Project: srv.Project, Kind: "unmatched", Subject: "fake-a/small-1-1214",
		Details: details, OpenedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("catalog_review:%d", r.ID)
	only := inbox.ListQuery{Kinds: []string{core.InboxCatalogReview}}

	page, err := svc.List(ctx, srv.Project, only)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("list: %+v %v", page.Items, err)
	}
	it := page.Items[0]
	if it.ID != id || it.Title != "fake-a lists small-1-1214, and no catalog model matches it." || it.Group != core.InboxGroupModels ||
		it.State != core.InboxOpen || it.Subject != (core.InboxRef{Kind: "vendor", Name: "fake-a"}) ||
		!slices.Equal(it.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) || !it.CreatedAt.Equal(at) {
		t.Fatalf("item: %+v", it)
	}
	if page.Counts.ByKind[core.InboxCatalogReview] != 1 {
		t.Fatalf("counts: %+v", page.Counts)
	}

	got, err := svc.Dismiss(ctx, srv.Project, []string{id}, false, "ana@example.com")
	if err != nil || len(got) != 1 || got[0].State != core.InboxDismissed || got[0].ResolvedBy != "ana@example.com" {
		t.Fatalf("dismiss: %+v %v", got, err)
	}
	if page, _ := svc.List(ctx, srv.Project, only); len(page.Items) != 0 {
		t.Fatalf("after dismiss: %+v", page.Items)
	}
	if q, _ := srv.Store.ListReview(ctx, core.ReviewQuery{Project: srv.Project, ID: r.ID}); len(q) != 1 || q[0].Status != "open" {
		t.Fatalf("the review queue changed: %+v", q)
	}
}
