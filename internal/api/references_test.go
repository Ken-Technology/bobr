// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestObjectReferences(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "budget", "team-cap", `{"match":{"model":["small-1"]},"limit":10}`)

	references := func(path string) []string {
		t.Helper()
		resp, body := srv.Do(t, "GET", path, "")
		var got struct {
			References []core.Reference `json:"references"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
		}
		var ids []string
		for _, r := range got.References {
			ids = append(ids, r.ID+" "+r.Role+" "+r.Field)
		}
		return ids
	}
	if got, want := references("/admin/v1/objects/model/small-1/references"), []string{
		"budget/team-cap#/match/model/0 budget_match match models",
		"operation/support.reply#/settings/model model model",
	}; !slices.Equal(got, want) {
		t.Fatalf("references of model small-1 %q, want %q", got, want)
	}
	if got, want := references("/admin/v1/objects/vendor/fake-b/references"), []string{
		"model/small-1#/route/1/vendors/0/vendor route route tier 2",
	}; !slices.Equal(got, want) {
		t.Fatalf("references of vendor fake-b %q, want %q", got, want)
	}

	// Nothing names the budget: the list is empty, never null.
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/budget/team-cap/references", "")
	if resp.StatusCode != http.StatusOK || string(body) != "{\"references\":[]}\n" {
		t.Fatalf("no references: %d %s", resp.StatusCode, body)
	}
	// The settings object always exists, written or not.
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/settings/project/references", "")
	if resp.StatusCode != http.StatusOK || string(body) != "{\"references\":[]}\n" {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}

	// The CLI prints the same, through the catalog command refs.
	if out, want := srv.MustCLI(t, "refs", "model", "small-1"), "OBJECT                   FIELD         ID\n"+
		"budget team-cap          match models  budget/team-cap#/match/model/0\n"+
		"operation support.reply  model         operation/support.reply#/settings/model\n"; out != want {
		t.Fatalf("bobr refs model small-1:\n%s\nwant:\n%s", out, want)
	}
	if out := srv.MustCLI(t, "refs", "budget", "team-cap"); out != "nothing names budget team-cap\n" {
		t.Fatalf("bobr refs budget team-cap: %q", out)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/nope-9/references", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "model nope-9 does not exist")
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/widget/x/references", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
}
