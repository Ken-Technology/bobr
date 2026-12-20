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
		"model/small-1#/route/1/vendors/0/vendor route route tier 1",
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

// TestObjectReferencesIsARead checks that listing where an object is used writes nothing, and that the route sits
// beside the object's own: GET of the object answers as before, for a prompt whose name holds a "/" too.
func TestObjectReferencesIsARead(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/prompt/support%2Freply", `{"spec":{"type":"text","text":"Hi {{name}}"}}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put prompt: %d %s", resp.StatusCode, body)
	}
	put(t, srv, "group", "support", `{"settings":{"prompt":{"name":"support/reply","label":"latest"}}}`)

	before := changesLast(t, srv)
	_, model := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	_, prompt := srv.Do(t, "GET", "/admin/v1/objects/prompt/support%2Freply", "")
	for _, path := range []string{"/admin/v1/objects/model/small-1/references", "/admin/v1/objects/prompt/support%2Freply/references"} {
		if resp, body := srv.Do(t, "GET", path, ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
		}
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/prompt/support%2Freply/references", "")
	var got struct {
		References []core.Reference `json:"references"`
	}
	if err := json.Unmarshal(body, &got); err != nil || len(got.References) != 1 ||
		got.References[0].ID != "group/support#/settings/prompt/name" || got.References[0].Role != "prompt_binding" {
		t.Fatalf("references of prompt support/reply: %d %s", resp.StatusCode, body)
	}
	if after := changesLast(t, srv); after != before {
		t.Fatalf("listing references wrote changes %d to %d", before, after)
	}
	for path, want := range map[string][]byte{"/admin/v1/objects/model/small-1": model, "/admin/v1/objects/prompt/support%2Freply": prompt} {
		if resp, body := srv.Do(t, "GET", path, ""); resp.StatusCode != http.StatusOK || string(body) != string(want) {
			t.Errorf("GET %s after references: %d %s, want %s", path, resp.StatusCode, body, want)
		}
	}
}
