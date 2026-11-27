// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// guardSlice is the slice of acceptance step 2 with prompt support/a v1 and v2 (text prompts), labels
// {"production":1}, and support.reply bound to support/a@production, all written with the admin key.
func guardSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for _, w := range []struct{ method, path, body string }{
		{"PUT", "/admin/v1/objects/prompt/support%2Fa", `{"spec":{"type":"text","text":"Answer {{question}} kindly."}}`},
		{"PUT", "/admin/v1/objects/prompt/support%2Fa", `{"spec":{"type":"text","text":"Answer {{question}} briefly."}}`},
		{"PUT", "/admin/v1/objects/prompt_labels/support%2Fa", `{"spec":{"labels":{"production":1}}}`},
		{"PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"prompt":{"name":"support/a","label":"production"}}}}`},
	} {
		if resp, body := srv.Do(t, w.method, w.path, w.body, core.HeaderReason, "guard test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %s", w.method, w.path, resp.StatusCode, body)
		}
	}
	return srv
}

// guardChanges is project demo's change rows, newest first.
func guardChanges(t *testing.T, srv *servertest.Server) []core.Change {
	t.Helper()
	list, err := srv.Store.ListChanges(context.Background(), "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// TestExportApplyRoundTrip is acceptance step 22 without the copy: an exported registry applies as no change, and
// an edited prompt as exactly one.
func TestExportApplyRoundTrip(t *testing.T) {
	ctx := context.Background()
	srv := guardSlice(t)

	exported := srv.MustCLI(t, "export")
	if !strings.Contains(exported, "kind: prompt\nname: support/a\n") || !strings.Contains(exported, "kind: prompt_labels\nname: support/a\n") {
		t.Fatalf("export has no prompt and prompt_labels documents:\n%s", exported)
	}
	path := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(path, []byte(exported), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(guardChanges(t, srv))
	if dry := srv.MustCLI(t, "apply", path, "--dry-run", "--reason", "x"); strings.TrimSpace(dry) != "no changes" {
		t.Fatalf("apply --dry-run of the export printed:\n%s", dry)
	}

	if strings.Count(exported, "briefly") != 1 {
		t.Fatalf("export holds the text of v2 %d times:\n%s", strings.Count(exported, "briefly"), exported)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(exported, "briefly", "in two lines", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "apply", path, "--reason", "x")
	changes := guardChanges(t, srv)
	if len(changes) != before+1 {
		t.Fatalf("the apply wrote %d change rows, want 1", len(changes)-before)
	}
	if c := changes[0]; c.Kind != core.KindPrompt || c.Name != "support/a" || c.Version != 3 || !strings.Contains(string(c.After), "in two lines") {
		t.Fatalf("the change = %+v", c)
	}
	labels, err := srv.Store.GetObject(ctx, "demo", core.KindPromptLabels, "support/a")
	if err != nil || labels.Version != 1 || !guardJSONEqual(labels.Spec, `{"labels":{"production":1}}`) {
		t.Fatalf("labels after the apply: %+v %v", labels, err)
	}
	op, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.OperationSpec
	if err := json.Unmarshal(op.Spec, &spec); err != nil || spec.Settings.Prompt == nil ||
		*spec.Settings.Prompt != (core.PromptRef{Name: "support/a", Label: "production"}) {
		t.Fatalf("support.reply after the apply: %s %v", op.Spec, err)
	}
}

// TestGuardOnObjectRoutes: the object routes and the generic delete command write through the guard.
func TestGuardOnObjectRoutes(t *testing.T) {
	srv := guardSlice(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"change"}`, core.HeaderReason, "a change key")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key: %d %s", resp.StatusCode, body)
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &key); err != nil {
		t.Fatal(err)
	}
	asChange := rolesAs(key.Key, core.HeaderReason, "guard test")
	errorOf := func(body []byte) (code, message string) {
		t.Helper()
		var out struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("error body %s: %v", body, err)
		}
		return out.Error.Code, out.Error.Message
	}
	// support/b is labeled and bound by nothing, so its delete reaches the guard's own rule.
	for _, w := range []struct{ path, body string }{
		{"/admin/v1/objects/prompt/support%2Fb", `{"spec":{"type":"text","text":"Say hello."}}`},
		{"/admin/v1/objects/prompt_labels/support%2Fb", `{"spec":{"labels":{"production":1}}}`},
	} {
		if resp, body := srv.Do(t, "PUT", w.path, w.body, core.HeaderReason, "guard test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", w.path, resp.StatusCode, body)
		}
	}
	before := len(guardChanges(t, srv))

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/prompt_labels/support%2Fa", `{"spec":{"labels":{"production":9}}}`, asChange...)
	if code, msg := errorOf(body); resp.StatusCode != http.StatusBadRequest || code != "invalid" ||
		!strings.Contains(msg, "prompt support/a has no version 9, so label production cannot name it") {
		t.Fatalf("label on version 9: %d %s", resp.StatusCode, body)
	}
	// support.reply binds support/a, so the store's reference rule answers its delete first.
	resp, body = srv.Do(t, "DELETE", "/admin/v1/objects/prompt/support%2Fa", "", asChange...)
	if code, _ := errorOf(body); resp.StatusCode != http.StatusConflict || code != "conflict" {
		t.Fatalf("delete a labeled, bound prompt: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/objects/prompt/support%2Fb", "", asChange...)
	if code, msg := errorOf(body); resp.StatusCode != http.StatusConflict || code != "conflict" ||
		msg != "prompt support/b still has labels production; remove them first" {
		t.Fatalf("delete a labeled prompt: %d %s", resp.StatusCode, body)
	}

	srv.Env["BOBR_KEY"] = key.Key
	if _, errOut, code := srv.CLI(t, "delete", "prompt", "support/a", "--reason", "x", "--on-behalf-of", "OPS-1"); code != 5 {
		t.Fatalf("bobr delete prompt support/a: exit %d, stderr %q", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "delete", "prompt", "support/b", "--reason", "x", "--on-behalf-of", "OPS-1"); code != 5 || !strings.Contains(errOut, "remove them first") {
		t.Fatalf("bobr delete prompt support/b: exit %d, stderr %q", code, errOut)
	}
	if got := len(guardChanges(t, srv)); got != before {
		t.Fatalf("the refused writes wrote %d change rows", got-before)
	}
}

func guardJSONEqual(got json.RawMessage, want string) bool {
	var a, b any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		return false
	}
	ga, _ := json.Marshal(a)
	gb, _ := json.Marshal(b)
	return string(ga) == string(gb)
}
