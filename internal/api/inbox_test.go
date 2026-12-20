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

	"github.com/Ken-Technology/bobr/internal/api"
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

// The list answer always says whether its stored read was cut.
func TestInboxListTruncatedField(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox", "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "truncated") != false {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
}

// An open item of the catalog review queue shows as one catalog_review item (here an unmatched id a route sends);
// dismissing it leaves the queue alone.
func TestInboxCatalogReview(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	routeTo(t, srv, "fake-a", "small-1-1214")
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

// An unmatched id no route of the project sends stays out of the inbox, and review_unrouted counts it whatever the
// query; a route to one of them lists it at the next read. The review queue keeps every one open. Another project's
// key sees its own count.
func TestInboxReviewUnrouted(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	ctx := context.Background()
	other := otherProjectKey(t, srv)
	put(t, srv, "vendor", "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	opened := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	review := map[string]int64{}
	for _, it := range []struct{ project, id string }{{srv.Project, "gw-1"}, {srv.Project, "gw-2"}, {srv.Project, "gw-3"}, {"other", "gw-9"}} {
		details, _ := json.Marshal(map[string]string{"vendor": "fake-a", "id": it.id, "reason": "no catalog model has this id"})
		r, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Project: it.project, Kind: "unmatched", Subject: "fake-a/" + it.id,
			Details: details, OpenedAt: opened})
		if err != nil {
			t.Fatal(err)
		}
		review[it.id] = r.ID
	}
	for _, q := range []string{"", "?kind=catalog_review", "?state=dismissed", "?limit=1"} {
		if p := inboxList(t, srv, q); p.ReviewUnrouted != 3 || p.Counts.ByKind[core.InboxCatalogReview] != 0 {
			t.Fatalf("%q: review_unrouted %d, %+v; want 3 and no catalog_review item", q, p.ReviewUnrouted, p.Counts)
		}
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox", "", "Authorization", "Bearer "+other)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "review_unrouted") != float64(1) {
		t.Fatalf("other project: %d %s", resp.StatusCode, body)
	}

	put(t, srv, "model", "gw-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"gw-1"}]}]}`)
	srv.API.Inbox().Forget(srv.Project)
	p := inboxList(t, srv, "?kind=catalog_review")
	if !slices.Equal(inboxIDs(p.Items), []string{fmt.Sprintf("catalog_review:%d", review["gw-1"])}) || p.ReviewUnrouted != 2 {
		t.Fatalf("after a route to gw-1: %v, review_unrouted %d; want gw-1's item and 2", inboxIDs(p.Items), p.ReviewUnrouted)
	}
	if q, err := srv.Store.ListReview(ctx, core.ReviewQuery{Project: srv.Project, Status: "open"}); err != nil || len(q) != 3 {
		t.Fatalf("the review queue: %d open %v, want 3", len(q), err)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/inbox", "", "Authorization", "Bearer "+other)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "review_unrouted") != float64(1) {
		t.Fatalf("other project after demo's route: %d %s", resp.StatusCode, body)
	}
}

// routeTo writes vendor (an OpenAI-format vendor nobody calls) and a model named id whose route sends id there.
func routeTo(t *testing.T, srv *servertest.Server, vendor, id string) {
	t.Helper()
	put(t, srv, "vendor", vendor, `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	put(t, srv, "model", id, `{"types":["chat"],"route":[{"vendors":[{"vendor":"`+vendor+`","vendor_model":"`+id+`"}]}]}`)
}

// kind repeats, since keeps the items updated at or after it, the counts ignore every filter, and a dismissal
// answers the items in the order of ids.
func TestInboxFiltersAndOrder(t *testing.T) {
	srv := servertest.Start(t)
	now := time.Now()
	srv.API.Inbox().Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: "alert:slow:all:1", Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: now.Add(-time.Hour)}}, nil
	})
	srv.API.Inbox().Register(core.InboxEvalGate, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		var out []core.InboxItem
		for i := 1; i <= 2; i++ {
			out = append(out, core.InboxItem{ID: fmt.Sprintf("eval_gate:run-%d:large-1", i), Title: "The gate of an eval run could not decide.",
				Subject: core.InboxRef{Kind: "eval_run", Name: fmt.Sprintf("run-%d", i)}, Actions: []string{core.InboxActOpen, core.InboxActDismiss},
				CreatedAt: now.Add(-time.Duration(10-i) * time.Hour)})
		}
		return out, nil
	})

	all := inboxList(t, srv, "")
	both := inboxList(t, srv, "?kind=alert&kind=eval_gate")
	if want := []string{"alert:slow:all:1", "eval_gate:run-2:large-1", "eval_gate:run-1:large-1"}; !slices.Equal(inboxIDs(both.Items), want) {
		t.Fatalf("kind twice: %v, want %v", inboxIDs(both.Items), want)
	}
	since := now.Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	recent := inboxList(t, srv, "?kind=alert&kind=eval_gate&since="+since)
	if !slices.Equal(inboxIDs(recent.Items), []string{"alert:slow:all:1"}) {
		t.Fatalf("since %s: %v", since, inboxIDs(recent.Items))
	}
	for _, p := range []inbox.Page{both, recent, inboxList(t, srv, "?state=dismissed&kind=budget")} {
		if p.Counts.Open != all.Counts.Open || p.Counts.ByKind[core.InboxEvalGate] != 2 || p.Counts.ByGroup[core.InboxGroupQuality] < 3 {
			t.Fatalf("counts follow the filters: %+v, want %+v", p.Counts, all.Counts)
		}
	}

	for _, q := range []string{"?limit=501", "?limit=ten", "?since=2026-01-02"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/inbox"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}

	ids := []string{"eval_gate:run-1:large-1", "alert:slow:all:1", "eval_gate:run-2:large-1"}
	idsJSON, _ := json.Marshal(ids)
	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":`+string(idsJSON)+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	var res struct {
		Items []core.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(body, &res); err != nil || !slices.Equal(inboxIDs(res.Items), ids) {
		t.Fatalf("dismiss answer order: %s %v", body, err)
	}
	for _, it := range res.Items {
		if it.State != core.InboxDismissed || it.ResolvedBy == "" || len(it.Actions) != 0 {
			t.Fatalf("dismissed item: %+v", it)
		}
	}
	if p := inboxList(t, srv, "?kind=alert&kind=eval_gate"); len(p.Items) != 0 || p.Counts.Dismissed != 3 {
		t.Fatalf("after dismiss: %v %+v", inboxIDs(p.Items), p.Counts)
	}
	// Restoring an item that is open is a conflict, and nothing moves.
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["alert:slow:all:1","eval_gate:run-1:large-1"],"undo":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("undo: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["eval_gate:run-2:large-1","alert:slow:all:1"],"undo":true}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "alert:slow:all:1" is open, not dismissed`)
	if p := inboxList(t, srv, "?state=dismissed"); !slices.Equal(inboxIDs(p.Items), []string{"eval_gate:run-2:large-1"}) {
		t.Fatalf("all or none on undo: %v", inboxIDs(p.Items))
	}
}

// The dismiss body is checked before the service: unknown fields, a reason or a dry run in the body, and more than
// 200 ids are refused. A dismissal changes no config: it writes no change row, with or without X-Bobr-Reason.
func TestInboxDismissBodyAndNoChange(t *testing.T) {
	srv := servertest.Start(t)
	srv.API.Inbox().Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: "alert:slow:all:1", Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: time.Now().Add(-time.Hour)}}, nil
	})
	for _, body := range []string{`{"ids":["alert:slow:all:1"],"reason":"noise"}`, `{"ids":["alert:slow:all:1"],"dry_run":true}`, `[]`, ``} {
		resp, got := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", body)
		wantError(t, resp, got, http.StatusBadRequest, "invalid", "")
	}
	many := make([]string, 201)
	for i := range many {
		many[i] = fmt.Sprintf("alert:slow:all:%d", i)
	}
	manyJSON, _ := json.Marshal(many)
	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":`+string(manyJSON)+`}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "ids must list 1 to 200 item ids")
	// The contract's ids are unique and not empty (uniqueItems, minLength): the route refuses either.
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["alert:slow:all:1","alert:slow:all:1"]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", `ids lists "alert:slow:all:1" twice`)
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["alert:slow:all:1",""]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "ids must not hold an empty id")
	if p := inboxList(t, srv, "?kind=alert"); len(p.Items) != 1 {
		t.Fatalf("a refused body dismissed: %v", inboxIDs(p.Items))
	}

	before, err := srv.Store.ListChanges(context.Background(), srv.Project, "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["alert:slow:all:1"]}`, "X-Bobr-Reason", "noise")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["alert:slow:all:1"],"undo":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("undo: %d %s", resp.StatusCode, body)
	}
	after, err := srv.Store.ListChanges(context.Background(), srv.Project, "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("a dismissal wrote %d change rows", len(after)-len(before))
	}
}
