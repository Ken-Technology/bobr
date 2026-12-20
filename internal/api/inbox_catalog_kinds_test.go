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

// inboxCatIDs answers the ids of the open items of one kind.
func inboxCatIDs(t *testing.T, srv *servertest.Server, kind string) []string {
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

func TestInboxSourceFailingKind(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	fail := func(lastOK time.Time) {
		t.Helper()
		if err := srv.Store.PutSourceState(ctx, core.SourceState{Name: "vendors:" + srv.Project, LastOKAt: lastOK, Failures: 3,
			LastError: "fake-a: connection refused"}); err != nil {
			t.Fatal(err)
		}
	}
	first := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	fail(first)
	id := fmt.Sprintf("source_failing:vendors:%d", first.Unix())
	if ids := inboxCatIDs(t, srv, "source_failing"); !slices.Equal(ids, []string{id}) {
		t.Fatalf("ids %v, want %s", ids, id)
	}

	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+id+`"]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	if ids := inboxCatIDs(t, srv, "source_failing"); len(ids) != 0 {
		t.Fatalf("after dismiss: %v", ids)
	}

	// A good run, then three failures again: a new episode, a new key, shown again.
	later := first.Add(time.Hour)
	fail(later)
	srv.API.Inbox().Forget(srv.Project)
	next := fmt.Sprintf("source_failing:vendors:%d", later.Unix())
	if ids := inboxCatIDs(t, srv, "source_failing"); !slices.Equal(ids, []string{next}) {
		t.Fatalf("new episode: %v, want %s", ids, next)
	}
}
