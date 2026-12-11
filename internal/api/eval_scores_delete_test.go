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
)

// TestDeleteScore: DELETE /v1/scores/{id} and DELETE /v1/scores?external_id= withdraw an app's own score with
// the role that posts it: 204, and the score leaves the call's list. A repeat, an unknown id and another
// project's key are 404; no key is 401 and a key bound to a tenant 403, and the score stays. An imported
// score is 409.
func TestDeleteScore(t *testing.T) {
	srv, _ := nativeStart(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	keys := rolesKeys(t, srv)
	call := scoreCall(t, srv)
	got := postScoresOK(t, srv, keys[core.RoleCall], `{"scores":[{"call_id":"`+call+`","name":"user_rating","value":1},`+
		`{"call_id":"`+call+`","name":"sent_unedited","value":1,"external_id":"fb-1"}]}`)
	del := func(key, path string) (*http.Response, []byte) {
		t.Helper()
		if key == "" {
			return srv.Do(t, "DELETE", path, "", "Authorization", "")
		}
		return srv.Do(t, "DELETE", path, "", "Authorization", "Bearer "+key)
	}
	byID, byExternal := "/v1/scores/"+got[0].ID, "/v1/scores?external_id=fb-1"

	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"acme-app","role":"call","tenant":"acme"}`, core.HeaderReason, "test")
	var bound struct {
		Key string `json:"key"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &bound) != nil {
		t.Fatalf("bound key: %d %s", resp.StatusCode, body)
	}
	other := otherProjectKey(t, srv)
	for _, c := range []struct {
		key, path string
		status    int
		code      string
	}{
		{"", byID, http.StatusUnauthorized, "unauthorized"}, // call is the lowest role: below it is no key
		{bound.Key, byID, http.StatusForbidden, "forbidden"},
		{bound.Key, byExternal, http.StatusForbidden, "forbidden"},
		{other, byID, http.StatusNotFound, "not_found"},
		{other, byExternal, http.StatusNotFound, "not_found"},
		{keys[core.RoleCall], "/v1/scores/" + core.NewID(), http.StatusNotFound, "not_found"},
		{keys[core.RoleCall], "/v1/scores?external_id=fb-2", http.StatusNotFound, "not_found"},
		{keys[core.RoleCall], "/v1/scores/fb-1", http.StatusBadRequest, "invalid"},
		{keys[core.RoleCall], "/v1/scores", http.StatusBadRequest, "invalid"},
	} {
		resp, body := del(c.key, c.path)
		wantError(t, resp, body, c.status, c.code, "")
	}
	if list := callScores(t, srv, keys[core.RoleRead], call); len(list) != 2 {
		t.Fatalf("listed after the refused deletes: %+v", list)
	}

	for i, path := range []string{byID, byExternal} {
		if resp, body := del(keys[core.RoleCall], path); resp.StatusCode != http.StatusNoContent || len(body) != 0 {
			t.Fatalf("delete %s: %d %s", path, resp.StatusCode, body)
		}
		if list := callScores(t, srv, keys[core.RoleRead], call); len(list) != 1-i {
			t.Fatalf("listed after deleting %s: %+v", path, list)
		}
		resp, body := del(keys[core.RoleCall], path)
		wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	}

	// An imported score is not an app's to withdraw.
	imported := core.Score{ID: core.NewID(), Project: srv.Project, ResultID: core.NewID(), RunID: core.NewID(), Name: "accuracy",
		Source: core.ScoreSourceImported, State: core.StateScored, Value: new(0.8), ExternalID: "langfuse:x"}
	if err := srv.Store.PutScores(t.Context(), srv.Parts.EvalKeys, []core.Score{imported}); err != nil {
		t.Fatal(err)
	}
	resp, body = del(keys[core.RoleCall], "/v1/scores/"+imported.ID)
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
}

// A withdrawn score leaves the stored report of an ended phase: a plain read of a stopped experiment answers its
// stored final report, which the report job never computes again, so the withdrawal computes it again and stores
// it. A withdrawal while the phase runs leaves its stored report to the job's next round.
func TestWithdrawnScoreLeavesEndedPhaseReport(t *testing.T) {
	ctx := t.Context()
	srv := reportSlice(t, noReportJob(nil))
	put(t, srv, "experiment", "draft-concise",
		`{"operation":"support.draft","primary":{"metric":"cost_per_call"},"metrics":["score:thumbs"]}`)
	keys := rolesKeys(t, srv)
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":50,"concise":50}}`); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, v)
	}
	var calls, scores []string
	for i := 1; i <= 6; i++ {
		resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.draft", core.HeaderUnit, fmt.Sprintf("u%04d", i))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", i, resp.StatusCode, body)
		}
		calls = append(calls, resp.Header.Get(core.HeaderCallID))
		scores = append(scores, fmt.Sprintf(`{"call_id":%q,"name":"thumbs","value":1,"external_id":"fb-%d"}`, calls[i-1], i))
	}
	srv.Settle(t)
	postScoresOK(t, srv, keys[core.RoleCall], `{"scores":[`+strings.Join(scores, ",")+`,`+
		`{"call_id":"`+calls[0]+`","name":"thumbs","value":1,"external_id":"fb-running"}]}`)
	withdraw := func(external string) {
		t.Helper()
		resp, body := srv.Do(t, "DELETE", "/v1/scores?external_id="+external, "", "Authorization", "Bearer "+keys[core.RoleCall])
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("withdraw %s: %d %s", external, resp.StatusCode, body)
		}
	}
	thumbs := func(r core.Report) int64 {
		t.Helper()
		for _, m := range r.Metrics {
			if m.Metric == "score:thumbs" {
				var n int64
				for _, a := range m.Arms {
					n += a.N
				}
				return n
			}
		}
		t.Fatalf("the report has no score:thumbs: %+v", r.Metrics)
		return 0
	}

	running := getReport(t, srv, "")
	withdraw("fb-running")
	if stored, err := srv.Store.LatestReport(ctx, "demo", "draft-concise", 1); err != nil || !stored.ComputedAt.Equal(running.ComputedAt) {
		t.Fatalf("after a withdrawal in the running phase: %v, stored report computed at %v; want the one of %v left",
			err, stored.ComputedAt, running.ComputedAt)
	}

	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/stop", ""); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	final := getReport(t, srv, "")
	if final.End == nil || thumbs(final) != 6 {
		t.Fatalf("the final report: end %v, score:thumbs units %d; want an end and 6", final.End, thumbs(final))
	}
	for i := 1; i <= 6; i++ {
		withdraw(fmt.Sprintf("fb-%d", i))
	}
	plain := getReport(t, srv, "")
	if n := thumbs(plain); n != 0 || plain.End == nil || !plain.ComputedAt.After(final.ComputedAt) {
		t.Fatalf("a plain read after the withdrawals: score:thumbs units %d, end %v, computed at %v; want 0 in a final "+
			"report computed after %v", n, plain.End, plain.ComputedAt, final.ComputedAt)
	}
}
