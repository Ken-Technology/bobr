// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"net/http"
	"testing"
)

// Test-only formats with their own key checks, added the way a vendor format's file adds one. Their paths sit
// under /test/ so they never clash with a format a workstream adds for a real vendor's path.
func init() {
	ok := func(w http.ResponseWriter, _ Request, _ Reply) {
		writeJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	}
	addFormat("POST /test/token-auth", format{answer: ok, fail: openAIFail, carries: tokenAuth("Token")})
	addFormat("POST /test/query-key", format{answer: ok, fail: openAIFail, carries: queryKey("key")})
}

func TestKeysRouteReplacesTheSet(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	chat := func(key string) int {
		status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer "+key)
		return status
	}
	models := func(key string) int {
		status, _, _ := fakeCall(t, v, "GET", "/v1/models", "", "Authorization", "Bearer "+key)
		return status
	}
	if chat("sk-a") != 200 || chat("tk-1") != 401 {
		t.Fatal("before PUT /_fake/keys only sk-a is accepted")
	}

	if status, _, body := fakeCall(t, v, "PUT", "/_fake/keys", `["tk-1", "tk-2"]`); status != 200 || string(body) != `{"keys":2}` {
		t.Fatalf("keys: %d %s", status, body)
	}
	status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer sk-a")
	if e, _ := fakeJSON(t, body)["error"].(map[string]any); status != 401 || e["type"] != "fake_error" {
		t.Fatalf("sk-a after the PUT: %d %s", status, body)
	}
	if chat("tk-2") != 200 || chat("tk-1") != 200 || models("sk-a") != 401 || models("tk-2") != 200 {
		t.Fatal("after the PUT, tk-1 and tk-2 are accepted on chat and models, and sk-a is not")
	}

	if _, _, body := fakeCall(t, v, "PUT", "/_fake/keys", `[]`); string(body) != `{"keys":0}` {
		t.Fatalf("[]: %s", body)
	}
	if chat("anything") != 200 || models("anything") != 200 {
		t.Fatal("[] turns the check off")
	}
	if status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 {
		t.Fatalf("no key at all after []: %d", status)
	}

	fakeCall(t, v, "PUT", "/_fake/keys", `["tk-3"]`)
	fakeCall(t, v, "POST", "/_fake/reset", "")
	if chat("sk-a") != 200 || chat("tk-3") != 401 || chat("tk-1") != 401 || models("sk-a") != 200 {
		t.Fatal("reset brings back sk-a only")
	}
	// Reset cleared the log; the four since, two of them refused, are recorded.
	if n := len(v.Requests()); n != 4 {
		t.Fatalf("%d requests recorded, want 4", n)
	}
}

func TestKeysFieldAddsToKey(t *testing.T) {
	v := Start(t)
	v.Key, v.Keys = "sk-a", []string{"tk-1", "tk-2"}
	for key, want := range map[string]int{"sk-a": 200, "tk-1": 200, "tk-2": 200, "tk-9": 401} {
		if status, _, _ := fakeCall(t, v, "POST", "/v1/embeddings", `{"model":"e-1","input":"a"}`, "api-key", key); status != want {
			t.Fatalf("%s: %d, want %d", key, status, want)
		}
	}
	only := Start(t)
	only.Keys = []string{"tk-1"}
	if status, _, _ := fakeCall(t, only, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 401 {
		t.Fatalf("Keys alone, no key sent: %d", status)
	}
}

func TestKeysRouteBadBodies(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	for _, body := range []string{`"tk-1"`, `["tk-1", 2]`, `[""]`, `{"keys": []}`, ``} {
		status, _, out := fakeCall(t, v, "PUT", "/_fake/keys", body)
		if e, _ := fakeJSON(t, out)["error"].(string); status != 400 || e == "" {
			t.Fatalf("%s: %d %s", body, status, out)
		}
	}
	if status, h, _ := fakeCall(t, v, "GET", "/_fake/keys", ""); status != 405 || h.Get("Allow") != "PUT" {
		t.Fatalf("GET: %d", status)
	}
	if status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer sk-a"); status != 200 {
		t.Fatalf("a refused body changed the keys: %d", status)
	}
}

func TestKeysPerFormatCheck(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	for _, c := range []struct {
		path   string
		header []string
		want   int
	}{
		{"/test/token-auth", []string{"Authorization", "Token sk-a"}, 200},
		{"/test/token-auth", []string{"Authorization", "token sk-a"}, 200}, // an auth scheme is case-insensitive
		{"/test/token-auth", []string{"Authorization", "Bearer sk-a"}, 401},
		{"/test/token-auth", []string{"x-api-key", "sk-a"}, 401},
		{"/test/token-auth", []string{"Authorization", "Token sk-b"}, 401},
		{"/test/query-key?key=sk-a", nil, 200},
		{"/test/query-key", []string{"x-goog-api-key", "sk-a"}, 200},
		{"/test/query-key?key=sk-b", nil, 401},
		{"/test/query-key?other=sk-a", nil, 401},
		{"/test/query-key", []string{"Authorization", "Bearer sk-a"}, 401},
	} {
		if status, _, body := fakeCall(t, v, "POST", c.path, `{}`, c.header...); status != c.want {
			t.Fatalf("%s %q: %d %s, want %d", c.path, c.header, status, body, c.want)
		}
	}
	// The per-format check reads the same accepted set.
	fakeCall(t, v, "PUT", "/_fake/keys", `["tk-1"]`)
	if status, _, _ := fakeCall(t, v, "POST", "/test/token-auth", `{}`, "Authorization", "Token tk-1"); status != 200 {
		t.Fatalf("tk-1 after the PUT: %d", status)
	}
	if status, _, _ := fakeCall(t, v, "POST", "/test/query-key?key=sk-a", `{}`); status != 401 {
		t.Fatalf("sk-a after the PUT: %d", status)
	}
}
