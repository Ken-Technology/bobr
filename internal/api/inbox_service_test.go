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
// catalog_review item (here an unmatched id a route sends), and dismissing it hides it from the inbox and leaves the
// queue alone.
func TestInboxServiceCatalogReview(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	routeTo(t, srv, "fake-a", "small-1-1214")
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

// The server's review items show in every project's inbox; a dismissal hides one in its own project only, in the
// service and in what GET /admin/v1/inbox answers.
func TestInboxServiceServerReviewItems(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	svc := srv.API.Inbox()
	details, _ := json.Marshal(map[string]any{"run_id": 7, "source": "fake-src", "guard": "churn",
		"text": "the run would create 90 models, more than 50 in one run of a public source"})
	r, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: "fake-src:churn", Details: details,
		OpenedAt: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("catalog_review:%d", r.ID)
	only := inbox.ListQuery{Kinds: []string{core.InboxCatalogReview}}
	for _, p := range []string{srv.Project, "other"} {
		page, err := svc.List(ctx, p, only)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != id ||
			page.Items[0].Title != "The catalog source fake-src needs a check: the run would create 90 models, more than 50 in one run of a public source." {
			t.Fatalf("%s: %+v %v", p, page.Items, err)
		}
	}
	if _, err := svc.Dismiss(ctx, srv.Project, []string{id}, false, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if page, _ := svc.List(ctx, srv.Project, only); len(page.Items) != 0 {
		t.Fatalf("own project: %+v", page.Items)
	}
	if page, _ := svc.List(ctx, "other", only); len(page.Items) != 1 {
		t.Fatalf("other project: %+v", page.Items)
	}
	if p := inboxList(t, srv, "?kind=catalog_review"); len(p.Items) != 0 || p.Counts.Dismissed != 1 {
		t.Fatalf("GET /admin/v1/inbox: %v %+v", inboxIDs(p.Items), p.Counts)
	}
	if p := inboxList(t, srv, "?state=dismissed&kind=catalog_review"); !slices.Equal(inboxIDs(p.Items), []string{id}) {
		t.Fatalf("GET /admin/v1/inbox?state=dismissed: %v", inboxIDs(p.Items))
	}
}
