// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func anthPut(t *testing.T, srv *servertest.Server, kind, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "anthropic adapter test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
}

func anthAttempts(t *testing.T, srv *servertest.Server, callID string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call %s: %d %s", callID, resp.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Attempts
}

// TestAnthropicVendorEndToEnd: a call that comes in through the OpenAI route is served by fake-b,
// an Anthropic-format vendor, and answered in OpenAI's format.
func TestAnthropicVendorEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b" // fake-b now answers 401 to a request without the key, as Anthropic does
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)

	resp, body := srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) != 1 ||
		out.Choices[0].Message.Content != "Hello from the fake vendor." || out.Choices[0].FinishReason != "stop" {
		t.Fatalf("answer %s (%v)", body, err)
	}

	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	got := fakeB.Requests()[0]
	if got.Path != "/v1/messages" || got.Header.Get("x-api-key") != "sk-fake-b" {
		t.Fatalf("fake-b got %s with key %q", got.Path, got.Header.Get("x-api-key"))
	}
	var sent map[string]any
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	thinking, _ := sent["thinking"].(map[string]any)
	effort, _ := sent["output_config"].(map[string]any)
	if sent["max_tokens"] != float64(512) || sent["model"] != "small-1" || thinking["type"] != "adaptive" || effort["effort"] != "low" {
		t.Fatalf("fake-b body %s", got.Body)
	}

	rows := anthAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 {
		t.Fatalf("attempts = %+v", rows)
	}
	if r := rows[0]; r.Vendor != "fake-b" || r.Status != "ok" || r.FinishReason != "stop" || r.Tier != 0 ||
		r.Usage.InputTokens != 12 || r.Usage.OutputTokens != 5 || r.CostSource != core.CostPriceTable || r.CostUSD <= 0 {
		t.Fatalf("row = %+v", r)
	}
}

// TestFallBackToAnthropicEndToEnd: fake-a (OpenAI format) answers 429, and the call falls back to
// fake-b, an Anthropic-format vendor.
func TestFallBackToAnthropicEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	fakeA.Script(fakevendor.Reply{Status: 429})

	resp, body := srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("status %d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	rows := anthAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrRateLimit ||
		rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || rows[1].Tier != 1 || !rows[1].FellBack {
		t.Fatalf("attempts = %+v", rows)
	}
}
