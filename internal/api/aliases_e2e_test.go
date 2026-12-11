// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// aliasChat is a chat request for model; effort "" leaves reasoning_effort out.
func aliasChat(model, effort string) string {
	body := map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "content": "Say hi"}}}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// TestModelAliases: a caller names a model by an alias, in any case, with an optional @level; bobr runs, answers
// and records the model. A pick by alias picks the model, and a stored pick by alias stores it.
func TestModelAliases(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "swift-3", "--tier", "fake-a", "--thinking-levels", "low,medium,high",
		"--alias", "lab/Swift-3", "--alias", "vendor/lab/swift-3")
	srv.MustCLI(t, "model", "add", "emb-1", "--tier", "fake-a", "--type", "embedding", "--alias", "lab/Emb-1")
	srv.MustCLI(t, "op", "add", "support.pickable", "--group", "support", "--model", "small-1", "--pick", "swift-3")

	// The request's model by alias with a level: swift-3 runs at high, and its row says swift-3.
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", aliasChat("LAB/swift-3@high", ""))
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "swift-3" {
		t.Fatalf("by alias: %d, model %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}
	if got := overrideSent(t, fakeA); got != "high" {
		t.Fatalf("by alias: vendor got reasoning_effort %v, want high", got)
	}
	if row := onlyRow(t, srv, resp); row.Model != "swift-3" || row.ThinkingCaller != core.ThinkingHigh {
		t.Fatalf("by alias: row model %q, caller's level %q", row.Model, row.ThinkingCaller)
	}

	// The request's own level wins over the suffix.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", aliasChat("vendor/lab/swift-3@high", "low"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("own level: %d %s", resp.StatusCode, body)
	}
	if got := overrideSent(t, fakeA); got != "low" {
		t.Fatalf("own level: vendor got reasoning_effort %v, want low", got)
	}

	// A call type with no thinking level takes the suffix and changes nothing.
	resp, body = srv.Do(t, "POST", "/v1/embeddings", `{"model":"LAB/emb-1@high","input":"hi"}`, core.HeaderOperation, "support.embed")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("embedding: %d %s", resp.StatusCode, body)
	}
	if row := onlyRow(t, srv, resp); row.Model != "emb-1" {
		t.Fatalf("embedding row model %q, want emb-1", row.Model)
	}

	// A suffix that is not a level is refused, and the refused row is written.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", aliasChat("swift-3@turbo", ""))
	if msg, _ := at(decode(t, body), "error", "message").(string); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(msg, `model swift-3: "turbo" after @ is not a thinking level; one of none, minimal, low, medium, high, max`) {
		t.Fatalf("bad level: %d %s", resp.StatusCode, body)
	}
	if row := onlyRow(t, srv, resp); row.Status != "refused" {
		t.Fatalf("bad level: row %+v", row)
	}

	// A name nothing holds is not registered, as before.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", aliasChat("lab/nothing@low", ""))
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "model lab/nothing is not registered") {
		t.Fatalf("unknown: %d %s", resp.StatusCode, body)
	}

	// An '@' that starts no level on a name nothing holds, such as a dated id, is part of the name: an operation that
	// sets the model ignores it as before, and with no operation it is not registered.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", aliasChat("lab-model@20240620", ""), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("dated id under an operation: %d, model %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", aliasChat("lab-model@20240620", ""))
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "model lab-model@20240620 is not registered") {
		t.Fatalf("dated id: %d %s", resp.StatusCode, body)
	}

	// X-Bobr-Pick and the native body's pick by alias pick swift-3, as does resolve's pick.
	resp = callServedBy(t, srv, "support.pickable", "t1", "swift-3", core.HeaderPick, "lab/Swift-3")
	if row := onlyRow(t, srv, resp); row.Model != "swift-3" || row.Picked != "swift-3" {
		t.Fatalf("picked by alias: row model %q picked %q", row.Model, row.Picked)
	}
	resp, body = srv.Do(t, "POST", "/v1/calls", `{"operation":"support.pickable","pick":"LAB/SWIFT-3",`+
		`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "swift-3" {
		t.Fatalf("native pick: %d, model %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}
	// The body's pick and X-Bobr-Pick naming one model, by its name and by an alias, are the same value; the same
	// model at two levels is not.
	nativePick := `{"operation":"support.pickable","pick":"lab/Swift-3",` +
		`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}}`
	resp, body = srv.Do(t, "POST", "/v1/calls", nativePick, core.HeaderPick, "swift-3")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "swift-3" {
		t.Fatalf("native pick by alias and header by name: %d, model %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}
	resp, body = srv.Do(t, "POST", "/v1/calls", strings.Replace(nativePick, `"lab/Swift-3"`, `"lab/Swift-3@high"`, 1), core.HeaderPick, "SWIFT-3@low")
	if msg, _ := at(decode(t, body), "error", "message").(string); resp.StatusCode != http.StatusBadRequest ||
		msg != "pick is set in the body and in X-Bobr-Pick with different values" {
		t.Fatalf("native pick and header at two levels: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", pickChat, core.HeaderOperation, "support.pickable", core.HeaderPick, "lab/nothing")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != core.CodePickNotAllowed {
		t.Fatalf("pick of an alias nothing holds: %d %s", resp.StatusCode, body)
	}
	wantResolve(t, srv, "operation=support.pickable&pick=vendor/lab/swift-3", "swift-3", "swift-3")
	wantResolve(t, srv, "model=lab/swift-3@low", "swift-3", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/resolve?model=swift-3@turbo", "")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `after @ is not a thinking level`) {
		t.Fatalf("resolve bad level: %d %s", resp.StatusCode, body)
	}

	// A stored pick by alias stores the model; a level there is refused.
	got := mustPutPick(t, srv, `{"operation":"support.pickable","tenant":"t2","model":"lab/Swift-3"}`)
	if m := at(got, "pick", "model"); m != "swift-3" {
		t.Fatalf("stored pick model %v, want swift-3", m)
	}
	resp, body = putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t2","model":"lab/Swift-3@high"}`)
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" ||
		!strings.Contains(string(body), "a stored pick sets no thinking level") {
		t.Fatalf("stored pick with a level: %d %s", resp.StatusCode, body)
	}

	// A write that gives a second model the alias, or an alias that is a model's name, is refused invalid.
	for alias, want := range map[string]string{
		"LAB/swift-3": "model tiny-2: alias LAB/swift-3 is already model swift-3's name or alias",
		"Small-1":     "model tiny-2: alias Small-1 is already model small-1's name or alias",
	} {
		resp, body = srv.Do(t, "PUT", "/admin/v1/objects/model/tiny-2", `{"spec":{"types":["chat"],"aliases":["`+alias+`"],`+
			`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"tiny-2"}]}]}}`, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" || !strings.Contains(string(body), want) {
			t.Fatalf("alias %s: %d %s", alias, resp.StatusCode, body)
		}
	}
}
