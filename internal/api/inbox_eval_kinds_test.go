// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// inboxEvalIDs answers the ids of the open items of one kind.
func inboxEvalIDs(t *testing.T, srv *servertest.Server, kind string) []string {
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

func TestInboxJudgeLabelsKind(t *testing.T) {
	srv := servertest.Start(t)
	put := func(kind core.Kind, name, spec string) {
		t.Helper()
		if _, _, err := srv.Store.Put(context.Background(), core.PutObject{Project: srv.Project, Kind: kind, Name: name,
			Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatalf("put %s %s: %v", kind, name, err)
		}
	}
	put(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	put(core.KindModel, "large-1", `{"types":["chat"],"capabilities":{"json_schema":true},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(core.KindRubric, "tone", `{"criteria":[{"name":"tone","question":"Is the reply polite?","choices":[{"key":"yes","score":1},{"key":"no","score":0}],"weight":1}]}`)
	put(core.KindJudge, "tone-check", `{"rubric":"tone","kind":"classify","model":"large-1"}`)

	const first = "judge_labels:tone-check:1"
	if ids := inboxEvalIDs(t, srv, "judge_labels"); !slices.Equal(ids, []string{first}) {
		t.Fatalf("ids %v, want %s", ids, first)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/dismiss", `{"ids":["`+first+`"]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss: %d %s", resp.StatusCode, body)
	}
	if ids := inboxEvalIDs(t, srv, "judge_labels"); len(ids) != 0 {
		t.Fatalf("after dismiss: %v", ids)
	}

	// A new version of the judge has no calibration either: a new item.
	put(core.KindJudge, "tone-check", `{"rubric":"tone","kind":"classify","model":"large-1","max_tokens":400}`)
	srv.API.Inbox().Forget(srv.Project)
	if ids := inboxEvalIDs(t, srv, "judge_labels"); !slices.Equal(ids, []string{"judge_labels:tone-check:2"}) {
		t.Fatalf("new version: %v", ids)
	}
}
