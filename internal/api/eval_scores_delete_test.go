// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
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
