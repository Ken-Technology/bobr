// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// boundsRoute routes small-1 to fake-a in tier 0, with the route vendor fields entry (a JSON fragment that starts
// with a comma, or ""), and to fake-b in tier 1.
func boundsRoute(t *testing.T, srv *servertest.Server, entry string) {
	t.Helper()
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"`+entry+`}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
}

const firstTokenTimeout = "bobr: no content within the route vendor's first_token_ms"

// A tier whose stream sends no content within its first_token_ms loses the call to the next tier, and the caller
// gets the next tier's stream as if it were the first: nothing of the slow one went out. The slow attempt is an
// attempt that failed with kind timeout, whose message says first_token_ms, in the call's attempts, its trace and
// the attempt counts of GET /metrics.
func TestStreamFirstTokenMSFallsToTheNextTier(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"timeout_ms":30000,"first_token_ms":300`)
	fakeA.Script(fakevendor.Reply{Delay: 3 * time.Second})

	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if took := time.Since(start); took < 300*time.Millisecond || took > 2*time.Second {
		t.Fatalf("the answer took %v", took)
	}
	if text, finish, _ := streamText(t, events); text != "Hello from the fake vendor." || finish != "stop" || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q", events)
	}
	if resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("headers = %v", resp.Header)
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}

	rows := streamRows(t, srv, resp)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	a, b := rows[0], rows[1]
	if a.Vendor != "fake-a" || a.Tier != 0 || a.Status != "error" || a.ErrorKind != core.ErrTimeout || a.ErrorMessage != firstTokenTimeout ||
		!a.Stream || a.TTFTMS != 0 || a.LatencyMS < 300 || a.Usage.InputTokens != 0 || a.Usage.OutputTokens != 0 || a.CostUSD != 0 {
		t.Fatalf("first attempt = %+v", a)
	}
	if b.Vendor != "fake-b" || b.Tier != 1 || b.Status != "ok" || !b.FellBack || !b.Stream {
		t.Fatalf("second attempt = %+v", b)
	}
	if att := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(att) != 2 || att[0].ErrorKind != core.ErrTimeout ||
		att[0].ErrorMessage != firstTokenTimeout {
		t.Fatalf("the call's attempts = %+v", att)
	}

	r, body := srv.Do(t, "GET", "/admin/v1/traces/"+resp.Header.Get(core.HeaderTraceID), "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("GET trace: %d %s", r.StatusCode, body)
	}
	var tr struct {
		Calls []struct {
			Attempts []struct {
				Vendor    string `json:"vendor"`
				Status    string `json:"status"`
				ErrorKind string `json:"error_kind"`
			} `json:"attempts"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(body, &tr); err != nil || len(tr.Calls) != 1 || len(tr.Calls[0].Attempts) != 2 {
		t.Fatalf("trace %s", body)
	}
	if at := tr.Calls[0].Attempts[0]; at.Vendor != "fake-a" || at.Status != "error" || at.ErrorKind != "timeout" {
		t.Fatalf("trace attempt %+v", at)
	}

	r, body = srv.Do(t, "GET", "/metrics", "")
	if want := `bobr_attempts_total{project="demo",error_kind="timeout",model="small-1",status="error",vendor="fake-a"} 1` + "\n"; r.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), want) {
		t.Fatalf("GET /metrics: %d, no %q in:\n%s", r.StatusCode, want, body)
	}
}

// A tier whose first content comes within its first_token_ms keeps the call, however long the rest of the answer
// takes: the bound ends at the first content.
func TestStreamFirstTokenMSSparesAFastStart(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_token_ms":1000`)
	fakeA.Script(fakevendor.Reply{Delay: 100 * time.Millisecond, Text: "one two three",
		Stream: &fakevendor.StreamReply{Gap: 600 * time.Millisecond}})

	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, finish, _ := streamText(t, events); text != "one two three" || finish != "stop" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	if len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
	}
	if row := oneRow(t, srv, resp); row.Vendor != "fake-a" || row.Status != "ok" || row.FellBack {
		t.Fatalf("row = %+v", row)
	}
}

// With no next tier, the call fails with the first_token_ms timeout: 504 timeout, before any stream starts.
func TestStreamFirstTokenMSWithNoNextTier(t *testing.T) {
	srv, fakeA, _ := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","first_token_ms":200}]}]}`)
	fakeA.Script(fakevendor.Reply{Delay: 3 * time.Second})

	resp := streamPostWith(t, srv, streamSayHi)
	body, _ := io.ReadAll(resp.Body)
	wantOpenAIError(t, resp, body, http.StatusGatewayTimeout, "timeout", "vendor fake-a: timeout: "+firstTokenTimeout)
	if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrTimeout || row.ErrorMessage != firstTokenTimeout || !row.Stream {
		t.Fatalf("row = %+v", row)
	}
}

// A first_token_ms timeout is a timeout, so a rule that retries timeouts retries the same tier, two more times with
// no retry_ms, before the call moves on to the next tier.
func TestStreamFirstTokenMSRetriesATimeout(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_token_ms":200,"on":{"timeout":"retry"}`)
	slow := fakevendor.Reply{Delay: 3 * time.Second}
	fakeA.Script(slow, slow, slow)

	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	if len(fakeA.Requests()) != 3 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 4 {
		t.Fatalf("rows = %+v", rows)
	}
	for i, r := range rows[:3] {
		if r.Vendor != "fake-a" || r.Status != "error" || r.ErrorKind != core.ErrTimeout || r.ErrorMessage != firstTokenTimeout {
			t.Fatalf("attempt %d = %+v", i+1, r)
		}
	}
	if last := rows[3]; last.Vendor != "fake-b" || last.Status != "ok" {
		t.Fatalf("last attempt = %+v", last)
	}
}

// The time a first_token_ms timeout takes counts toward the entry's retry_ms, as any try's time does. With
// first_token_ms 600 and retry_ms 6500, the first try leaves 5.9 s, so one retry starts after a wait of at most
// 0.9 s; it leaves at most 4.5 s, under the 5 s a retry needs, so the call moves on to the next tier after two tries.
// A budget that did not count the tries would have left room for a third.
func TestStreamFirstTokenMSCountsTowardRetryMS(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_token_ms":600,"on":{"timeout":"retry"},"retry_ms":6500`)
	slow := fakevendor.Reply{Delay: 5 * time.Second}
	fakeA.Script(slow, slow, slow, slow)

	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	if took := time.Since(start); took < 2*time.Second || took > 4*time.Second {
		t.Fatalf("the answer took %v, want two tries of 0.6 s and a wait of 0.8 to 0.9 s", took)
	}
	if len(fakeA.Requests()) != 2 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	if rows := streamRows(t, srv, resp); len(rows) != 3 || rows[1].ErrorMessage != firstTokenTimeout || rows[2].Vendor != "fake-b" {
		t.Fatalf("rows = %+v", rows)
	}
}

// After the first content, a gap longer than the tier's idle_ms ends the stream with a timeout error event. The
// caller already has part of the answer, so no other tier runs.
func TestStreamIdleMSEndsTheStream(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"idle_ms":200`)
	hold, _ := streamHold(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})

	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the stream took %v", took)
	}
	if len(events) != 3 || !strings.Contains(events[0], `"content":"one"`) || events[2] != "EOF" {
		t.Fatalf("events %q", events)
	}
	streamErrorEvent(t, events[1], "timeout")
	if len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
	}
	if row := oneRow(t, srv, resp); row.Vendor != "fake-a" || row.Status != "error" || row.ErrorKind != core.ErrTimeout || !row.Stream ||
		row.ErrorMessage != "bobr: the stream sent nothing for 200ms (the route vendor's idle_ms)" {
		t.Fatalf("row = %+v", row)
	}
}

// A call that is not streamed ignores first_token_ms and idle_ms: a vendor slower than both still answers.
func TestStreamBoundsIgnoredOffStream(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_token_ms":100,"idle_ms":100`)
	fakeA.Script(fakevendor.Reply{Delay: 500 * time.Millisecond})

	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
	}
	if row := oneRow(t, srv, resp); row.Status != "ok" || row.Stream {
		t.Fatalf("row = %+v", row)
	}
}

// When first_token_ms passes, bobr closes its request to the vendor: the vendor sees its request end, so no
// connection is left open, and the attempt's usage is what the vendor reported, with nothing estimated.
func TestStreamFirstTokenMSClosesTheVendorRequest(t *testing.T) {
	var started, ended atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		defer ended.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		// A role chunk with the prompt's usage, and then nothing: no content.
		_, _ = io.WriteString(w, `data: {"id":"s1","object":"chat.completion.chunk","model":"small-1","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}],"usage":{"prompt_tokens":12,"completion_tokens":0,"total_tokens":12}}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(slow.Close)

	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	routePut(t, srv, "vendor", "slow", `{"adapter":"openai","base_url":"`+slow.URL+`/v1","key_ref":"slow"}`)
	srv.MustCLI(t, "vendor", "key", "set", "slow", "--value", "sk-slow")
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"slow","vendor_model":"small-1","first_token_ms":300}]},`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)

	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	deadline := time.Now().Add(2 * time.Second)
	for ended.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if started.Load() != 1 || ended.Load() != 1 {
		t.Fatalf("the slow vendor got %d requests, of which %d ended; want its one request ended by bobr", started.Load(), ended.Load())
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	if a := rows[0]; a.Vendor != "slow" || a.ErrorKind != core.ErrTimeout || a.ErrorMessage != firstTokenTimeout ||
		a.Usage.InputTokens != 12 || a.Usage.OutputTokens != 0 || a.CostSource == core.CostEstimate {
		t.Fatalf("slow attempt = %+v", a)
	}
}
