// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A project default model fills in only when the caller names none: a new operation runs the model the
// caller asked for, chat or embedding, and the embedding call registers its operation.
func TestNewOperationRunsCallerModel(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a")
	srv.MustCLI(t, "model", "add", "embed-1", "--tier", "fake-a", "--type", "embedding")
	put(t, srv, "settings", "project", `{"defaults":{"model":"small-1"}}`)

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-2","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "brand.two")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-2" {
		t.Fatalf("brand.two with small-2: status %d, %s %q: %s", resp.StatusCode, core.HeaderModel, resp.Header.Get(core.HeaderModel), body)
	}

	resp, body = srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":"a text"}`, core.HeaderOperation, "embed.new")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "embed-1" {
		t.Fatalf("embed.new with embed-1: status %d, %s %q: %s", resp.StatusCode, core.HeaderModel, resp.Header.Get(core.HeaderModel), body)
	}
	// The registering write runs inside the call, so the operation is there as soon as the call answers.
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/operation/embed.new", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("embed.new was not registered: %d %s", resp.StatusCode, body)
	}
	if v := decode(t, body); at(v, "spec", "group") != core.UnsortedGroup || at(v, "spec", "type") != string(core.TypeEmbedding) {
		t.Fatalf("embed.new = %s, want group %s and type %s", body, core.UnsortedGroup, core.TypeEmbedding)
	}

	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "brand.four")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("brand.four with no model: status %d, %s %q: %s", resp.StatusCode, core.HeaderModel, resp.Header.Get(core.HeaderModel), body)
	}
}
