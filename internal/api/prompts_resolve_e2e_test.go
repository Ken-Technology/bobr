// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const replySystemV1 = "You answer for {{product}}. The customer is {{customer_name}}.\n"

// promptsSlice is the slice of acceptance step 2 on a fresh server.
func promptsSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv
}

// cliResolve is `bobr resolve --op support.reply --json`, decoded.
func cliResolve(t *testing.T, srv *servertest.Server) core.Resolved {
	t.Helper()
	out := srv.MustCLI(t, "resolve", "--op", "support.reply", "--json")
	var res core.Resolved
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("bobr resolve --json: %v: %s", err, out)
	}
	return res
}

// promptWrite sends one object write with a reason and wants 200.
func promptWrite(t *testing.T, srv *servertest.Server, method, path, body string) {
	t.Helper()
	if resp, got := srv.Do(t, method, path, body, core.HeaderReason, "prompts resolve test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, got)
	}
}

// bindReplySystem writes prompt support/reply-system v1, labels it production, and binds support.reply to it.
func bindReplySystem(t *testing.T, srv *servertest.Server) {
	t.Helper()
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", `{"spec":{"type":"text","text":`+jsonText(replySystemV1)+`}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":1}}}`)
	promptWrite(t, srv, "PATCH", "/admin/v1/objects/operation/support.reply",
		`{"patch":{"settings":{"prompt":{"name":"support/reply-system","label":"production"}}}}`)
}

func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestResolveShowsBoundPrompt: once support.reply binds a prompt, resolve shows the exact version and the config
// hash changes.
func TestResolveShowsBoundPrompt(t *testing.T) {
	srv := promptsSlice(t)
	before := cliResolve(t, srv)
	if before.Prompt != nil || len(before.ConfigHash) != 16 {
		t.Fatalf("before the binding: %+v", before)
	}
	bindReplySystem(t, srv)

	res := cliResolve(t, srv)
	p := res.Prompt
	if p == nil || p.Name != "support/reply-system" || p.Version != 1 || p.Label != "production" || p.Type != "text" || p.Text != replySystemV1 {
		t.Fatalf("resolve after the binding: prompt %+v", p)
	}
	if len(p.Variables) != 2 || p.Variables[0].Name != "product" || p.Variables[1].Name != "customer_name" || len(p.Hash) != 16 {
		t.Fatalf("prompt variables %+v, hash %q", p.Variables, p.Hash)
	}
	if res.ConfigHash == before.ConfigHash || len(res.ConfigHash) != 16 {
		t.Fatalf("config hash %q, before the binding %q", res.ConfigHash, before.ConfigHash)
	}
	// GET /admin/v1/resolve answers the same config.
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply", "")
	if got := resolveConfig(t, resp, body); got.ConfigHash != res.ConfigHash || got.Prompt == nil || got.Prompt.Version != 1 {
		t.Fatalf("GET /admin/v1/resolve: %s", body)
	}
}

// TestResolveFollowsLabel: moving the label with an object write changes the resolved prompt and the hash within
// seconds.
func TestResolveFollowsLabel(t *testing.T) {
	srv := promptsSlice(t)
	bindReplySystem(t, srv)
	first := cliResolve(t, srv)
	if first.Prompt == nil || first.Prompt.Version != 1 {
		t.Fatalf("resolve after the binding: %+v", first.Prompt)
	}

	const v2 = "You answer for {{product}}, briefly. The customer is {{customer_name}}.\n"
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", `{"spec":{"type":"text","text":`+jsonText(v2)+`}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":2}}}`)

	var res core.Resolved
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if res = cliResolve(t, srv); res.Prompt != nil && res.Prompt.Version == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resolve 10 seconds after the move: prompt %+v", res.Prompt)
		}
	}
	if res.Prompt.Text != v2 || res.Prompt.Label != "production" || res.ConfigHash == first.ConfigHash {
		t.Fatalf("resolve after the move: prompt %+v, hash %q, before %q", res.Prompt, res.ConfigHash, first.ConfigHash)
	}
}

// TestBindingNeedsPrompt: a binding names a prompt that exists, and a bound prompt cannot be deleted.
func TestBindingNeedsPrompt(t *testing.T) {
	srv := promptsSlice(t)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply",
		`{"patch":{"settings":{"prompt":{"name":"support/missing"}}}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "binds prompt support/missing, which does not exist") {
		t.Fatalf("binding a missing prompt: %s", body)
	}

	bindReplySystem(t, srv)
	resp, body = srv.Do(t, "DELETE", "/admin/v1/objects/prompt/support%2Freply-system", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "prompt support/reply-system is still used by operation support.reply") {
		t.Fatalf("deleting a bound prompt: %s", body)
	}
	if p := cliResolve(t, srv).Prompt; p == nil || p.Version != 1 {
		t.Fatalf("resolve after the refused delete: %+v", p)
	}
}
