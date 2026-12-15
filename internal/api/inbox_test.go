// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/inbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// inboxList reads GET /admin/v1/inbox<query> and decodes the page.
func inboxList(t *testing.T, srv *servertest.Server, query string) inbox.Page {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/inbox%s: %d %s", query, resp.StatusCode, body)
	}
	var p inbox.Page
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func inboxIDs(items []core.InboxItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func TestInboxListAndDismiss(t *testing.T) {
	srv := servertest.Start(t)
	var mu sync.Mutex
	episode := "alert:slow:all:100"
	srv.API.Inbox().Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		mu.Lock()
		defer mu.Unlock()
		return []core.InboxItem{{ID: episode, Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: time.Now().Add(-time.Hour)}}, nil
	})
	srv.API.Inbox().Register(core.InboxEvalGate, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		var out []core.InboxItem
		for i := 1; i <= 3; i++ {
			out = append(out, core.InboxItem{ID: fmt.Sprintf("eval_gate:run-%d:large-1", i), Title: "The gate of an eval run could not decide.",
				Subject: core.InboxRef{Kind: "eval_run", Name: fmt.Sprintf("run-%d", i)}, Actions: []string{core.InboxActOpen, core.InboxActDismiss},
				CreatedAt: time.Now().Add(-time.Duration(10-i) * time.Hour)})
		}
		return out, nil
	})
	srv.API.Inbox().Register(core.InboxBudget, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		return nil, errors.New("the ledger is away")
	})

	// The default state is open; a planted item shows with its group; a failing kind is listed as unavailable.
	p := inboxList(t, srv, "")
	if !slices.Contains(inboxIDs(p.Items), episode) || p.Counts.ByKind[core.InboxAlert] != 1 || p.Counts.ByKind[core.InboxEvalGate] != 3 {
		t.Fatalf("list: %v %+v", inboxIDs(p.Items), p.Counts)
	}
	if !slices.Contains(p.Unavailable, core.InboxBudget) {
		t.Fatalf("unavailable: %v", p.Unavailable)
	}
	open := p.Counts.Open

	// kind filters; limit and cursor page.
	if p := inboxList(t, srv, "?kind=alert"); !slices.Equal(inboxIDs(p.Items), []string{episode}) {
		t.Fatalf("kind=alert: %v", inboxIDs(p.Items))
	}
	p1 := inboxList(t, srv, "?kind=eval_gate&limit=2")
	if !slices.Equal(inboxIDs(p1.Items), []string{"eval_gate:run-3:large-1", "eval_gate:run-2:large-1"}) || p1.NextCursor == "" {
		t.Fatalf("page 1: %v %q", inboxIDs(p1.Items), p1.NextCursor)
	}
	p2 := inboxList(t, srv, "?kind=eval_gate&limit=2&cursor="+p1.NextCursor)
	if !slices.Equal(inboxIDs(p2.Items), []string{"eval_gate:run-1:large-1"}) || p2.NextCursor != "" {
		t.Fatalf("page 2: %v %q", inboxIDs(p2.Items), p2.NextCursor)
	}

	// Bad queries are 400 invalid with plain messages.
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox?state=gone", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "state must be open, auto_applied, applied, dismissed or undone")
	resp, body = srv.Do(t, "GET", "/admin/v1/inbox?kind=nope", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/inbox?limit=0", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "limit must be a number from 1 to 500")
	resp, body = srv.Do(t, "GET", "/admin/v1/inbox?cursor=%25%25", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "cursor is not valid")
	resp, body = srv.Do(t, "GET", "/admin/v1/inbox?since=yesterday", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z")

	// An unknown id is 404 and dismisses nothing.
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+episode+`","eval_gate:nope"]}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", `no inbox item "eval_gate:nope"`)
	if p := inboxList(t, srv, "?kind=alert"); len(p.Items) != 1 {
		t.Fatalf("all or none: %v", inboxIDs(p.Items))
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":[]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "ids must list 1 to 200 item ids")

	// A read key cannot dismiss.
	reader, _ := rolesNewKey(t, srv, "inbox-reader", core.RoleRead)
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+episode+`"]}`, "Authorization", "Bearer "+reader)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Dismiss hides it and the counts follow; dismissing it again is a conflict.
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+episode+`"]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	var res struct {
		Items []core.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(body, &res); err != nil || len(res.Items) != 1 || res.Items[0].State != core.InboxDismissed {
		t.Fatalf("dismiss answer: %s %v", body, err)
	}
	p = inboxList(t, srv, "")
	if slices.Contains(inboxIDs(p.Items), episode) || p.Counts.Open != open-1 || p.Counts.Dismissed != 1 {
		t.Fatalf("after dismiss: %v %+v", inboxIDs(p.Items), p.Counts)
	}
	if p := inboxList(t, srv, "?state=dismissed"); !slices.Equal(inboxIDs(p.Items), []string{episode}) {
		t.Fatalf("dismissed list: %v", inboxIDs(p.Items))
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+episode+`"]}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "`+episode+`" is dismissed, not open`)

	// The same episode stays hidden; a new episode has a new key and shows.
	srv.API.Inbox().Forget(srv.Project)
	if p := inboxList(t, srv, "?kind=alert"); len(p.Items) != 0 {
		t.Fatalf("same episode: %v", inboxIDs(p.Items))
	}
	mu.Lock()
	episode = "alert:slow:all:200"
	mu.Unlock()
	srv.API.Inbox().Forget(srv.Project)
	if p := inboxList(t, srv, "?kind=alert"); !slices.Equal(inboxIDs(p.Items), []string{"alert:slow:all:200"}) {
		t.Fatalf("new episode: %v", inboxIDs(p.Items))
	}

	// Undo brings the old episode's dismissal back to open (its row is deleted).
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["alert:slow:all:100"],"undo":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("undo: %d %s", resp.StatusCode, body)
	}
	if p := inboxList(t, srv, "?state=dismissed"); len(p.Items) != 0 || p.Counts.Dismissed != 0 {
		t.Fatalf("after undo: %v %+v", inboxIDs(p.Items), p.Counts)
	}
}

// An open item of the catalog review queue shows as one catalog_review item; dismissing it leaves the queue alone.
func TestInboxCatalogReview(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	details, _ := json.Marshal(map[string]string{"vendor": "fake-a", "id": "small-1-1214", "reason": "no catalog model has this id"})
	r, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Project: srv.Project, Kind: "unmatched", Subject: "fake-a/small-1-1214",
		Details: details, OpenedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("catalog_review:%d", r.ID)
	p := inboxList(t, srv, "?kind=catalog_review")
	if len(p.Items) != 1 {
		t.Fatalf("items: %+v", p.Items)
	}
	it := p.Items[0]
	if it.ID != id || it.Title != "fake-a lists small-1-1214, and no catalog model matches it." || it.Group != core.InboxGroupModels ||
		it.Subject != (core.InboxRef{Kind: "vendor", Name: "fake-a"}) || !slices.Equal(it.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) ||
		!it.CreatedAt.Equal(at) {
		t.Fatalf("item: %+v", it)
	}
	if resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+id+`"]}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	if p := inboxList(t, srv, "?kind=catalog_review"); len(p.Items) != 0 {
		t.Fatalf("after dismiss: %+v", p.Items)
	}
	if q, _ := srv.Store.ListReview(ctx, core.ReviewQuery{Project: srv.Project, ID: r.ID}); len(q) != 1 || q[0].Status != "open" {
		t.Fatalf("the review queue changed: %+v", q)
	}
}
