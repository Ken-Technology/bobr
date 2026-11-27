// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// scoreCall makes one native call on support.reply and waits for its row; it answers the call id.
func scoreCall(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	id := nativeCallOK(t, srv, nativeBody("support.reply", "", "")).CallID
	if !core.ValidID(id) {
		t.Fatalf("native call id %q", id)
	}
	srv.Settle(t)
	return id
}

// postScoresOK posts body to /v1/scores with key and answers the stored scores, or fails the test.
func postScoresOK(t *testing.T, srv *servertest.Server, key, body string) []core.Score {
	t.Helper()
	resp, got := srv.Do(t, "POST", "/v1/scores", body, "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post scores: %d %s", resp.StatusCode, got)
	}
	var out struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatalf("post scores: %v: %s", err, got)
	}
	return out.Scores
}

// callScores lists the scores on call with key, or fails the test.
func callScores(t *testing.T, srv *servertest.Server, key, call string) []core.Score {
	t.Helper()
	resp, got := srv.Do(t, "GET", "/admin/v1/calls/"+call+"/scores", "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list scores: %d %s", resp.StatusCode, got)
	}
	var out struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal(got, &out); err != nil || out.Scores == nil {
		t.Fatalf("list scores: %v: %s", err, got)
	}
	return out.Scores
}

func TestPostScores(t *testing.T) {
	srv, _ := nativeStart(t)
	keys := rolesKeys(t, srv)
	call := scoreCall(t, srv)
	got := postScoresOK(t, srv, keys[core.RoleCall],
		`{"scores":[{"call_id":"`+call+`","name":"user_rating","value":1,"comment":"Helpful"}]}`)
	if len(got) != 1 || !core.ValidID(got[0].ID) || got[0].CallID != call || got[0].Name != "user_rating" ||
		got[0].Value == nil || *got[0].Value != 1 || got[0].Source != core.ScoreSourceFeedback ||
		got[0].State != core.StateScored || got[0].Comment != "Helpful" || got[0].CreatedAt.IsZero() {
		t.Fatalf("stored: %+v", got)
	}
	list := callScores(t, srv, keys[core.RoleRead], call)
	if len(list) != 1 || list[0].ID != got[0].ID || list[0].Comment != "Helpful" {
		t.Fatalf("listed: %+v", list)
	}
	// A choice is stored as a choice, with no value.
	got = postScoresOK(t, srv, keys[core.RoleCall], `{"scores":[{"call_id":"`+call+`","name":"verdict","choice":"good"}]}`)
	if len(got) != 1 || got[0].Choice != "good" || got[0].Value != nil {
		t.Fatalf("choice stored: %+v", got)
	}
}

func TestPostScoresUpsert(t *testing.T) {
	srv, _ := nativeStart(t)
	key := rolesKeys(t, srv)[core.RoleCall]
	call := scoreCall(t, srv)
	first := postScoresOK(t, srv, key, `{"scores":[{"call_id":"`+call+`","name":"user_rating","value":1,"external_id":"fb-1"}]}`)
	second := postScoresOK(t, srv, key, `{"scores":[{"call_id":"`+call+`","name":"user_rating","value":0,"external_id":"fb-1"}]}`)
	if second[0].ID != first[0].ID {
		t.Fatalf("the second post answered id %s, want %s", second[0].ID, first[0].ID)
	}
	list := callScores(t, srv, srv.AdminKey, call)
	if len(list) != 1 || list[0].ID != first[0].ID || *list[0].Value != 0 || list[0].ExternalID != "fb-1" {
		t.Fatalf("listed: %+v", list)
	}
	// An imported score's external id is not an app's to replace: 409, and the call gets no score.
	imported := core.Score{Project: srv.Project, ResultID: core.NewID(), RunID: core.NewID(), Name: "accuracy",
		Source: core.ScoreSourceImported, State: core.StateScored, Value: new(0.8), ExternalID: "langfuse:x"}
	if err := srv.Store.PutScores(t.Context(), srv.Parts.EvalKeys, []core.Score{imported}); err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "POST", "/v1/scores", `{"scores":[{"call_id":"`+call+`","name":"user_rating","value":1,"external_id":"langfuse:x"}]}`,
		"Authorization", "Bearer "+key)
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	if list := callScores(t, srv, srv.AdminKey, call); len(list) != 1 || list[0].ID != first[0].ID {
		t.Fatalf("listed after the refused post: %+v", list)
	}
}

func TestPostScoresSensitiveDropsComment(t *testing.T) {
	srv, _ := nativeStart(t)
	comment := func(call, name string) string {
		t.Helper()
		got := postScoresOK(t, srv, srv.AdminKey, `{"scores":[{"call_id":"`+call+`","name":"`+name+`","value":1,"comment":"private words"}]}`)
		if len(got) != 1 || got[0].Value == nil {
			t.Fatalf("score on %s: %+v", call, got)
		}
		return got[0].Comment
	}
	// A zero-retention row drops the comment; a plain call keeps it.
	zdrCall, plain := core.NewID(), scoreCall(t, srv)
	resp, body := srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{
		"id": zdrCall, "call_id": zdrCall, "external_id": "zdr-row", "privacy": "zdr"})))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, body)
	}
	if got := comment(zdrCall, "user_rating"); got != "" {
		t.Fatalf("a zero-retention call kept the comment %q", got)
	}
	if got := comment(plain, "user_rating"); got != "private words" {
		t.Fatalf("a plain call's comment: %q", got)
	}
	// Once the operation is sensitive, its calls keep no comment, those made before included, and a call
	// with no rows keeps none either.
	resp, body = srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"sensitive":true}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mark sensitive: %d %s", resp.StatusCode, body)
	}
	for _, call := range []string{plain, scoreCall(t, srv), core.NewID()} {
		if got := comment(call, "sent_unedited"); got != "" {
			t.Fatalf("call %s kept the comment %q", call, got)
		}
		for _, sc := range callScores(t, srv, srv.AdminKey, call) {
			if sc.Name == "sent_unedited" && sc.Comment != "" {
				t.Fatalf("listed on %s: %+v", call, sc)
			}
		}
	}
}

func TestPostScoresChecks(t *testing.T) {
	srv, _ := nativeStart(t)
	key := rolesKeys(t, srv)[core.RoleCall]
	call := scoreCall(t, srv)
	one := func(fields string) string { return `{"call_id":"` + call + `","name":"user_rating"` + fields + `}` }
	many := make([]string, 101)
	for i := range many {
		many[i] = one(`,"value":1`)
	}
	for _, c := range []struct{ body, want string }{
		{`{"scores":[]}`, "scores is empty"},
		{`{"scores":[` + strings.Join(many, ",") + `]}`, "at most 100 scores per request"},
		{`{"scores":[` + one(`,"value":1`) + `,{"call_id":"c-1","name":"user_rating","value":1}]}`, "scores[1]: call_id must be"},
		{`{"scores":[{"call_id":"` + call + `","name":"User Rating","value":1}]}`, "scores[0]: name must be"},
		{`{"scores":[` + one(`,"value":1,"choice":"good"`) + `]}`, "scores[0]: set value or choice, not both"},
		{`{"scores":[` + one(``) + `]}`, "scores[0]: set value or choice"},
		{`{"scores":[` + one(`,"choice":"Not Good"`) + `]}`, "scores[0]: choice must be"},
		{`{"scores":[` + one(`,"value":1,"comment":"`+strings.Repeat("é", 1001)+`"`) + `]}`, "scores[0]: comment must be at most 1000 characters"},
		{`{"scores":[` + one(`,"value":1,"external_id":"`+strings.Repeat("e", 257)+`"`) + `]}`, "scores[0]: external_id must be at most 256 bytes"},
		{`{"scores":[` + one(`,"value":1,"external_id":"a\tb"`) + `]}`, "scores[0]: external_id must be"},
		{`{"scores":[` + one(`,"value":1,"rating":5`) + `]}`, "unknown field"},
	} {
		resp, body := srv.Do(t, "POST", "/v1/scores", c.body, "Authorization", "Bearer "+key)
		msg, _ := at(decode(t, body), "error", "message").(string)
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" || !strings.Contains(msg, c.want) {
			t.Errorf("want 400 %q: %d %s", c.want, resp.StatusCode, body)
		}
	}
	// A comment of exactly 1,000 characters is fine.
	postScoresOK(t, srv, key, `{"scores":[`+one(`,"value":1,"comment":"`+strings.Repeat("é", 1000)+`"`)+`]}`)
	if list := callScores(t, srv, srv.AdminKey, call); len(list) != 1 {
		t.Fatalf("after the refused posts and one good one: %d scores, want 1", len(list))
	}
}

func TestListCallScoresEmpty(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+core.NewID()+"/scores", "")
	if resp.StatusCode != http.StatusOK || string(body) != `{"scores":[]}`+"\n" && string(body) != `{"scores":[]}` {
		t.Fatalf("unknown call: %d %q", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/not-a-call/scores", "")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
		t.Fatalf("bad id: %d %s", resp.StatusCode, body)
	}
}

func TestScoresOtherProject(t *testing.T) {
	srv, _ := nativeStart(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)
	call := scoreCall(t, srv)
	postScoresOK(t, srv, otherKey, fmt.Sprintf(`{"scores":[{"call_id":%q,"name":"user_rating","value":1,"comment":"x"}]}`, call))
	if list := callScores(t, srv, srv.AdminKey, call); len(list) != 0 {
		t.Fatalf("demo sees another project's score: %+v", list)
	}
	if list := callScores(t, srv, otherKey, call); len(list) != 1 || list[0].Comment != "" {
		t.Fatalf("other's own list: %+v, want one score without a comment (no such call in other)", list)
	}
}
