// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// inboxThinkingIDs answers the ids of the open thinking_level items.
func inboxThinkingIDs(t *testing.T, srv *servertest.Server) []string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox?kind=thinking_level", "")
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

func TestInboxThinkingLevelKind(t *testing.T) {
	srv := servertest.Start(t)
	model := func(vendorModel, levels string) string {
		return `{"types":["chat"],"capabilities":{"thinking_levels":` + levels + `},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"` + vendorModel + `"}]}]}`
	}
	put(t, srv, "vendor", "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	put(t, srv, "model", "small-1", model("small-1", `["low","high"]`))
	put(t, srv, "model", "large-1", model("large-1", `["low","high"]`))
	put(t, srv, "group", "support", `{}`)
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"high"}}`)
	put(t, srv, "model", "small-1", model("small-1", `["low","medium"]`))

	const first = "thinking_level:support.reply:small-1:high"
	if ids := inboxThinkingIDs(t, srv); !slices.Equal(ids, []string{first}) {
		t.Fatalf("ids %v, want %s", ids, first)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+first+`"]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	if ids := inboxThinkingIDs(t, srv); len(ids) != 0 {
		t.Fatalf("after dismiss: %v", ids)
	}
	// Dismissing hides the item and changes no setting: the mismatch route still lists it.
	resp, body = srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "")
	var mm struct {
		Mismatches []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
			Level string `json:"level"`
		} `json:"mismatches"`
	}
	if err := json.Unmarshal(body, &mm); err != nil || resp.StatusCode != http.StatusOK || len(mm.Mismatches) != 1 ||
		mm.Mismatches[0].Name != "support.reply" || mm.Mismatches[0].Model != "small-1" || mm.Mismatches[0].Level != "high" {
		t.Fatalf("mismatches after dismiss: %d %s", resp.StatusCode, body)
	}

	// The operation moves to large-1, which takes high; then large-1 loses high: a new mismatch, a new key.
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"large-1","thinking":"high"}}`)
	put(t, srv, "model", "large-1", model("large-1", `["low"]`))
	srv.API.Inbox().Forget(srv.Project)
	if ids := inboxThinkingIDs(t, srv); !slices.Equal(ids, []string{"thinking_level:support.reply:large-1:high"}) {
		t.Fatalf("new episode: %v", ids)
	}
}
