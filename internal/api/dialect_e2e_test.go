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

// dialectVendor starts a fake vendor that demands key and registers it as an openai vendor with the given dialect.
func dialectVendor(t *testing.T, srv *servertest.Server, name, key, dialect string) *fakevendor.Vendor {
	t.Helper()
	fv := fakevendor.Start(t)
	fv.Key = key
	srv.MustCLI(t, "vendor", "add", name, "--adapter", "openai", "--base-url", fv.URL+"/v1", "--dialect", dialect)
	srv.MustCLI(t, "vendor", "key", "set", name, "--value", key)
	return fv
}

// dialectRow is the newest row of op.
func dialectRow(t *testing.T, srv *servertest.Server, op string) core.CallRow {
	t.Helper()
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", op, "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Calls) == 0 {
		t.Fatalf("%s: no row", op)
	}
	return list.Calls[0]
}

// dialectStreamCall makes one streamed chat call to op and returns the event stream the caller got and the body
// the vendor got.
func dialectStreamCall(t *testing.T, srv *servertest.Server, fv *fakevendor.Vendor, op, text string) (string, map[string]any) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","stream":true,"messages":[{"role":"user","content":"`+text+`"}]}`, core.HeaderOperation, op)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", op, resp.StatusCode, body)
	}
	reqs := fv.Requests()
	var sent map[string]any
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	return string(body), sent
}

// TestDialectEnableThinkingEndToEnd is acceptance step 26 without its last command: a vendor whose dialect sends the
// level as enable_thinking gets false for none and true for low, and never reasoning_effort.
func TestDialectEnableThinkingEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeQ := dialectVendor(t, srv, "fake-q", "k-q", "thinking=enable_thinking")
	srv.MustCLI(t, "model", "add", "qwen-x", "--tier", "fake-q=qwen3-32b", "--price-input", "0.1", "--price-output", "0.3",
		"--thinking-levels", "none,low")
	srv.MustCLI(t, "op", "add", "support.qwen", "--group", "support", "--model", "qwen-x", "--thinking", "none")

	sent, row := thinkingCall(t, srv, fakeQ, "support.qwen")
	if _, has := sent["reasoning_effort"]; has || sent["enable_thinking"] != false || sent["model"] != "qwen3-32b" {
		t.Fatalf("thinking none: vendor got %v", sent)
	}
	if row.ThinkingSent != core.ThinkingNone {
		t.Fatalf("thinking none: row sent %q", row.ThinkingSent)
	}

	srv.MustCLI(t, "op", "set", "support.qwen", "--thinking", "low", "--reason", "t")
	sent, row = thinkingCall(t, srv, fakeQ, "support.qwen")
	if _, has := sent["reasoning_effort"]; has || sent["enable_thinking"] != true {
		t.Fatalf("thinking low: vendor got %v", sent)
	}
	if row.ThinkingSent != core.ThinkingLow {
		t.Fatalf("thinking low: row sent %q", row.ThinkingSent)
	}
}

// TestDialectStreamUsageNoneEndToEnd: a host that refuses stream_options gets none, and the row holds the usage
// bobr counted, marked as counted.
func TestDialectStreamUsageNoneEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeN := dialectVendor(t, srv, "fake-n", "k-n", "stream_usage=none")
	srv.MustCLI(t, "model", "add", "plain-n", "--tier", "fake-n", "--price-input", "0.1", "--price-output", "0.3")
	srv.MustCLI(t, "op", "add", "support.count", "--group", "support", "--model", "plain-n")

	// 29 bytes in (8 tokens), and the fake's 27 bytes out (7 tokens): "Hello from the fake vendor."
	events, sent := dialectStreamCall(t, srv, fakeN, "support.count", "Count the words in this line.")
	if _, has := sent["stream_options"]; has || sent["stream"] != true {
		t.Fatalf("vendor got %v", sent)
	}
	if !strings.HasSuffix(events, "data: [DONE]\n\n") || !strings.Contains(events, "Hello") {
		t.Fatalf("the caller got %q", events)
	}
	row := dialectRow(t, srv, "support.count")
	if u := row.Usage; !u.UnitsCounted || u.InputTokens != 8 || u.OutputTokens != 7 {
		t.Fatalf("row usage %+v", u)
	}
	// The pricer (adapters task 15) bills a usage bobr counted as an estimate.
	if row.CostUSD <= 0 || row.CostSource != core.CostEstimate {
		t.Fatalf("row cost %v (%s)", row.CostUSD, row.CostSource)
	}
}

// TestDialectOpenRouterCostEndToEnd: a host whose dialect reports a cost is asked for it, and the row bills what it
// reported, for a call and for a stream.
func TestDialectOpenRouterCostEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeR := dialectVendor(t, srv, "fake-r", "k-r", "cost_field=openrouter")
	cost := 0.25
	fakeR.SetDefault(fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 12, Completion: 5, Cost: &cost}})
	srv.MustCLI(t, "model", "add", "routed-x", "--tier", "fake-r", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "op", "add", "support.routed", "--group", "support", "--model", "routed-x")

	sent, row := thinkingCall(t, srv, fakeR, "support.routed")
	if u, _ := sent["usage"].(map[string]any); u["include"] != true {
		t.Fatalf("vendor got %v", sent)
	}
	if row.CostUSD != 0.25 || row.CostSource != core.CostVendorReported {
		t.Fatalf("call: row cost %v %s", row.CostUSD, row.CostSource)
	}

	_, sent = dialectStreamCall(t, srv, fakeR, "support.routed", "hi")
	if u, _ := sent["usage"].(map[string]any); u["include"] != true || sent["stream_options"] == nil {
		t.Fatalf("stream: vendor got %v", sent)
	}
	if row = dialectRow(t, srv, "support.routed"); row.CostUSD != 0.25 || row.CostSource != core.CostVendorReported || !row.Stream {
		t.Fatalf("stream: row cost %v %s, stream %v", row.CostUSD, row.CostSource, row.Stream)
	}
}
