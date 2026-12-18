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
)

// routeUpstreamStream routes small-1 to fake-a with dialect upstream stream on its entry, then to fake-b.
func routeUpstreamStream(t *testing.T) (call func() (*http.Response, []byte, []core.CallRow), fakeA, fakeB *fakevendor.Vendor) {
	t.Helper()
	srv, fakeA, fakeB := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","dialect":{"upstream":"stream"}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	return func() (*http.Response, []byte, []core.CallRow) {
		resp, body := routeChat(t, srv)
		return resp, body, routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	}, fakeA, fakeB
}

// TestUpstreamStreamAnswersWhole: a call the caller did not stream goes to fake-a as a stream, and the caller gets
// the whole answer, its usage and its price-table cost, as from a host that answers whole.
func TestUpstreamStreamAnswersWhole(t *testing.T) {
	call, fakeA, fakeB := routeUpstreamStream(t)
	resp, body, rows := call()
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	var out struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Object != "chat.completion" || len(out.Choices) != 1 || out.Choices[0].Message.Content != "Hello from the fake vendor." ||
		out.Choices[0].FinishReason != "stop" || out.Usage.PromptTokens != 12 || out.Usage.CompletionTokens != 5 {
		t.Fatalf("answer = %s", body)
	}
	if got := string(fakeA.Requests()[0].Body); !strings.Contains(got, `"stream":true`) || !strings.Contains(got, `"include_usage":true`) {
		t.Fatalf("fake-a got %s", got)
	}
	if len(fakeB.Requests()) != 0 || len(rows) != 1 || rows[0].Status != "ok" || rows[0].Stream || rows[0].CostSource != core.CostPriceTable ||
		rows[0].Usage.InputTokens != 12 || rows[0].Usage.OutputTokens != 5 {
		t.Fatalf("fake-b got %d requests; attempts = %+v", len(fakeB.Requests()), rows)
	}
}

// TestUpstreamStreamFailureBeforeOutputFallsBack: an error event before fake-a's first output fails the attempt as a
// 429 would, and the route goes on to fake-b.
func TestUpstreamStreamFailureBeforeOutputFallsBack(t *testing.T) {
	call, fakeA, fakeB := routeUpstreamStream(t)
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{
		Raw: "data: {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_exceeded\",\"message\":\"busy\"}}\n\n"}})
	resp, body, rows := call()
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 1 || len(rows) != 2 ||
		rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrRateLimit || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
		t.Fatalf("fake-a got %d requests, fake-b %d; attempts = %+v", len(fakeA.Requests()), len(fakeB.Requests()), rows)
	}
}

// TestUpstreamStreamFailureAfterOutputStops: a stream that breaks after fake-a's first text fails the call with one
// request: the vendor already made and billed that text, so the call is not sent again, and its row carries the
// usage bobr counted.
func TestUpstreamStreamFailureAfterOutputStops(t *testing.T) {
	call, fakeA, fakeB := routeUpstreamStream(t)
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{BreakAfter: 1}})
	resp, body, rows := call()
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("a broken answer was answered: %s", body)
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 0 || len(rows) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d; attempts = %+v", len(fakeA.Requests()), len(fakeB.Requests()), rows)
	}
	if r := rows[0]; r.Status != "error" || r.ErrorKind != core.ErrServer || r.CostSource != core.CostEstimate || r.CostUSD <= 0 || !r.Usage.UnitsCounted {
		t.Fatalf("attempt = %+v", r)
	}
}

// TestUpstreamStreamFailureAfterOutputOnFlexStaysOnFlex: a flex run whose stream fails after its first text with a
// rate limit event does not fall back to sync, as a busy flex run would: the vendor already made and billed that
// text.
func TestUpstreamStreamFailureAfterOutputOnFlexStaysOnFlex(t *testing.T) {
	s := newFlexSetup(t)
	s.putModel(t, "small-1", flexModelWith(`,"dialect":{"upstream":"stream"}`))
	s.a.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\"," +
		"\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello\"}}]}\n\n" +
		"data: {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_exceeded\",\"message\":\"busy\"}}\n\n"}})
	resp, out := s.call(t, "support.reply", 600000)
	if resp.StatusCode == http.StatusOK || resp.Header.Get(core.HeaderLane) != core.LaneFlex || resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("answer %d lane %q fell back %q, want a failed flex call: %+v", resp.StatusCode, resp.Header.Get(core.HeaderLane),
			resp.Header.Get(core.HeaderFellBack), out)
	}
	if n, m := len(flexChats(s.a)), len(flexChats(s.b)); n != 1 || m != 0 {
		t.Fatalf("fake-a got %d chat requests and fake-b %d, want the one flex request", n, m)
	}
	if rows := s.rows(t, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != core.ErrRateLimit {
		t.Fatalf("rows %+v, want the one rate-limited flex row", rows)
	}
}
