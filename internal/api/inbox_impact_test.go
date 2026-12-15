// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestInboxImpact(t *testing.T) {
	srv := servertest.Start(t)
	put(t, srv, "vendor", "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	put(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":2,"output":8},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
	put(t, srv, "group", "support", `{}`)
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	srv.API.Inbox().Register(core.InboxPriceDrift, func(_ context.Context, _ string, now time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: "price_drift:fake-a/small-1:1", Kind: core.InboxPriceDrift, Title: "fake-a charged 18% more.",
			Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Touches: []core.InboxRef{}, Actions: []string{core.InboxActOpen, core.InboxActDismiss},
			Vendor: "fake-a", Model: "small-1", CreatedAt: now}}, nil
	})
	srv.API.Inbox().Forget(srv.Project)

	resp, body := srv.Do(t, "GET", "/admin/v1/inbox?kind=price_drift", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var page struct {
		Items []core.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("list: %v: %s", err, body)
	}
	it := page.Items[0]
	if it.Impact == nil || it.Impact.Operations != 1 || it.Impact.Calls7d != 0 || it.Impact.CostUSD7d == nil || *it.Impact.CostUSD7d != 0 ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}}) {
		t.Fatalf("item %+v, impact %+v: %s", it, it.Impact, body)
	}
}
