// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// inboxOpsIDs answers the ids of the open items of one kind.
func inboxOpsIDs(t *testing.T, srv *servertest.Server, kind string) []string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox?kind="+kind, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var page struct {
		Items       []core.InboxItem `json:"items"`
		Unavailable []string         `json:"unavailable"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Unavailable) > 0 {
		t.Fatalf("list: %v, unavailable %v: %s", err, page.Unavailable, body)
	}
	ids := []string{}
	for _, it := range page.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func TestInboxVendorKeyKind(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	if _, _, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindVendor, Name: "fake-a",
		Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	call := func(ago time.Duration, status string, kind core.ErrorKind, code int) core.CallRow {
		id := core.NewID()
		return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: srv.Project, StartedAt: now.Add(-ago), Operation: "support.reply",
			Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
			Status: status, ErrorKind: kind, HTTPStatus: code, CostSource: core.CostNone, Trusted: true, Source: core.SourceGateway,
			Payer: core.PayerOperator}
	}
	if _, err := srv.Store.InsertCalls(ctx, []core.CallRow{call(5*time.Hour, "error", core.ErrAuth, 401), call(4*time.Hour, "error", core.ErrAuth, 401)}); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("vendor_key:fake-a:%d", now.Add(-5*time.Hour).Truncate(time.Hour).Unix())
	if ids := inboxOpsIDs(t, srv, "vendor_key"); !slices.Equal(ids, []string{id}) {
		t.Fatalf("ids %v, want %s", ids, id)
	}

	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+id+`"]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	if ids := inboxOpsIDs(t, srv, "vendor_key"); len(ids) != 0 {
		t.Fatalf("after dismiss: %v", ids)
	}

	// The key worked again, then was refused again: a new episode, a new key, shown again.
	if _, err := srv.Store.InsertCalls(ctx, []core.CallRow{call(3*time.Hour, "ok", "", 200), call(time.Hour, "error", core.ErrAuth, 401)}); err != nil {
		t.Fatal(err)
	}
	srv.API.Inbox().Forget(srv.Project)
	next := fmt.Sprintf("vendor_key:fake-a:%d", now.Add(-time.Hour).Truncate(time.Hour).Unix())
	if ids := inboxOpsIDs(t, srv, "vendor_key"); !slices.Equal(ids, []string{next}) {
		t.Fatalf("new episode: %v, want %s", ids, next)
	}
}
