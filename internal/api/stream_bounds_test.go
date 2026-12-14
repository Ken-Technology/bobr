// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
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

const firstTokenTimeout = "bobr: no output within the route vendor's first_token_ms"

// A tier whose stream sends no output within its first_token_ms loses the call to the next tier, and the caller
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

// A call that is not streamed ignores first_token_ms, first_answer_ms and idle_ms: a vendor slower than all three
// still answers.
func TestStreamBoundsIgnoredOffStream(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_token_ms":100,"first_answer_ms":150,"idle_ms":100`)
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

// reasoningVendor starts an OpenAI-format vendor, registered as vendor think in tier 0 of small-1 with the route
// vendor fields entry and fake-a in tier 1. Each request gets a role chunk, then n reasoning deltas gap apart, then
// the text "Hi" and its usage. With hang "reasoning" nothing comes after the reasoning, and with hang "text" nothing
// after the text, until bobr ends the request. It counts the requests that started and those that ended.
func reasoningVendor(t *testing.T, entry string, n int, gap time.Duration, hang string) (srv *servertest.Server, fakeA *fakevendor.Vendor, started, ended *atomic.Int32) {
	t.Helper()
	started, ended = &atomic.Int32{}, &atomic.Int32{}
	chunk := func(delta, finish, usage string) string {
		return `{"id":"s1","object":"chat.completion.chunk","model":"small-1","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + finish + `}]` + usage + `}`
	}
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		defer ended.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(data string) {
			_, _ = io.WriteString(w, "data: "+data+"\n\n")
			w.(http.Flusher).Flush()
		}
		wait := func(d time.Duration) bool {
			select {
			case <-r.Context().Done():
				return false
			case <-time.After(d):
				return true
			}
		}
		send(chunk(`{"role":"assistant","content":""}`, "null", ""))
		for range n {
			if !wait(gap) {
				return
			}
			send(chunk(`{"reasoning_content":"Thinking it over. "}`, "null", ""))
		}
		if hang == "reasoning" {
			wait(10 * time.Second)
			return
		}
		send(chunk(`{"content":"Hi"}`, "null", ""))
		if hang == "text" {
			wait(10 * time.Second)
			return
		}
		send(chunk(`{}`, `"stop"`, `,"usage":{"prompt_tokens":12,"completion_tokens":30,"total_tokens":42,"completion_tokens_details":{"reasoning_tokens":28}}`))
		send("[DONE]")
	}))
	t.Cleanup(vendor.Close)

	srv = servertest.Start(t)
	fakeA = fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	routePut(t, srv, "vendor", "think", `{"adapter":"openai","base_url":"`+vendor.URL+`/v1","key_ref":"think"}`)
	srv.MustCLI(t, "vendor", "key", "set", "think", "--value", "sk-think")
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"think","vendor_model":"small-1"`+entry+`}]},`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
	return srv, fakeA, started, ended
}

// waitEnded waits up to 2 s for n of a vendor's requests to end.
func waitEnded(ended *atomic.Int32, n int32) {
	deadline := time.Now().Add(2 * time.Second)
	for ended.Load() < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

// A vendor that streams its reasoning is working: reasoning past first_token_ms, with gaps under idle_ms, keeps the
// tier. The caller's stream still starts at the first text, as on a route with no bounds of its own: the headers
// come with it, and the caller gets a well-formed stream with no trace of the reasoning, which the OpenAI format
// drops: no event before the first text, which carries the role, and no empty chunk.
func TestStreamReasoningKeepsTheTier(t *testing.T) {
	srv, fakeA, _, _ := reasoningVendor(t, `,"first_token_ms":200,"idle_ms":150`, 10, 50*time.Millisecond, "")

	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi)
	if took := time.Since(start); took < 500*time.Millisecond {
		t.Fatalf("the stream began after %v, want at the text after 10 reasoning deltas 50 ms apart", took)
	}
	events := streamEvents(t, resp)
	if text, finish, _ := streamText(t, events); text != "Hi" || finish != "stop" || resp.Header.Get(core.HeaderVendor) != "think" ||
		resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("vendor %q, fell back %q, events %q", resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), events)
	}
	if len(events) != 4 || events[2] != "[DONE]" || events[3] != "EOF" {
		t.Fatalf("events %q, want the text, the finish, [DONE]", events)
	}
	var first, last streamChunk
	if err := json.Unmarshal([]byte(events[0]), &first); err != nil || len(first.Choices) != 1 || first.Choices[0].Delta.Role != "assistant" ||
		first.Choices[0].Delta.Content != "Hi" {
		t.Fatalf("first event %s, want the role and the text", events[0])
	}
	if err := json.Unmarshal([]byte(events[1]), &last); err != nil || len(last.Choices) != 1 || last.Choices[0].FinishReason == nil {
		t.Fatalf("second event %s, want the finish", events[1])
	}
	for _, e := range events {
		if strings.Contains(e, "reasoning") || strings.Contains(e, "Thinking") {
			t.Fatalf("event %s carries the reasoning", e)
		}
	}
	if len(fakeA.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests", len(fakeA.Requests()))
	}
	if row := oneRow(t, srv, resp); row.Vendor != "think" || row.Status != "ok" || row.FellBack || row.TTFTMS < 500 ||
		row.Usage.OutputTokens+row.Usage.ReasoningTokens != 30 {
		t.Fatalf("row = %+v", row)
	}
}

// After reasoning and before any text, a stall longer than idle_ms ends the attempt uncommitted: nothing went to the
// caller, so the entry's on rule for timeout runs as for a timeout_ms cut. By default the next tier answers, and
// the caller gets its stream as if it were the first; with a retry rule the entry is retried first. bobr ends each of
// its requests to the stalled vendor.
func TestStreamReasoningThenStallFallsBack(t *testing.T) {
	for name, c := range map[string]struct {
		on    string
		tries int32
	}{
		"the next tier":  {"", 1},
		"retry, then on": {`,"on":{"timeout":"retry"}`, 3},
	} {
		t.Run(name, func(t *testing.T) {
			srv, fakeA, started, ended := reasoningVendor(t, `,"first_token_ms":1000,"idle_ms":150`+c.on, 3, 50*time.Millisecond, "reasoning")

			resp := streamPostWith(t, srv, streamSayHi)
			events := streamEvents(t, resp)
			if text, finish, _ := streamText(t, events); text != "Hello from the fake vendor." || finish != "stop" ||
				resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) != "true" {
				t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
			}
			for _, e := range events {
				if strings.Contains(e, `"s1"`) {
					t.Fatalf("event %s is the stalled vendor's", e)
				}
			}
			waitEnded(ended, c.tries)
			if started.Load() != c.tries || ended.Load() != c.tries || len(fakeA.Requests()) != 1 {
				t.Fatalf("think got %d requests, of which %d ended, fake-a %d; want %d, all ended, and 1", started.Load(), ended.Load(),
					len(fakeA.Requests()), c.tries)
			}
			rows := streamRows(t, srv, resp)
			if len(rows) != int(c.tries)+1 {
				t.Fatalf("rows = %+v", rows)
			}
			for i, r := range rows[:c.tries] {
				if r.Vendor != "think" || r.Status != "error" || r.ErrorKind != core.ErrTimeout || r.TTFTMS != 0 ||
					r.ErrorMessage != "bobr: the stream sent nothing for 150ms (the route vendor's idle_ms)" {
					t.Fatalf("attempt %d = %+v", i+1, r)
				}
			}
			if last := rows[c.tries]; last.Vendor != "fake-a" || last.Status != "ok" || !last.FellBack {
				t.Fatalf("last attempt = %+v", last)
			}
		})
	}
}

// After reasoning and then text, a stall longer than idle_ms ends the caller's stream with the timeout error event:
// the caller has part of the answer, so no other tier runs. bobr ends its request to the vendor, and the row counts
// what the vendor streamed, reasoning included, estimated, since the vendor billed it.
func TestStreamReasoningTextThenStallEndsAtIdleMS(t *testing.T) {
	srv, fakeA, started, ended := reasoningVendor(t, `,"first_token_ms":1000,"idle_ms":150`, 3, 50*time.Millisecond, "text")

	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if len(events) != 3 || !strings.Contains(events[0], `"content":"Hi"`) || events[2] != "EOF" {
		t.Fatalf("events %q, want the text, then one error event", events)
	}
	streamErrorEvent(t, events[1], "timeout")
	if len(fakeA.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests", len(fakeA.Requests()))
	}
	waitEnded(ended, 1)
	if started.Load() != 1 || ended.Load() != 1 {
		t.Fatalf("the vendor got %d requests, of which %d ended", started.Load(), ended.Load())
	}
	if row := oneRow(t, srv, resp); row.Vendor != "think" || row.Status != "error" || row.ErrorKind != core.ErrTimeout ||
		row.ErrorMessage != "bobr: the stream sent nothing for 150ms (the route vendor's idle_ms)" ||
		row.Usage.OutputTokens+row.Usage.ReasoningTokens == 0 || row.CostSource != core.CostEstimate {
		t.Fatalf("row = %+v", row)
	}
}

// The commit point is the first text or tool call on every route: a vendor that fails after streaming its
// reasoning, or ends with reasoning alone, before any text, falls back to the next tier, on a route with no bounds
// of its own exactly as on one with first_token_ms and idle_ms.
func TestStreamFailsAfterReasoningFallsBack(t *testing.T) {
	const (
		role      = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n"
		reasoning = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"Let me think it through first.\"},\"finish_reason\":null}]}\n\n"
		failure   = "data: {\"error\":{\"message\":\"overloaded\",\"type\":\"server_error\",\"code\":null}}\n\n"
		done      = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	)
	for _, entry := range []string{"", `,"first_token_ms":1000,"idle_ms":1000`} {
		for name, c := range map[string]struct {
			raw  string
			kind core.ErrorKind
		}{
			"an error after reasoning":    {role + reasoning + reasoning + failure, core.ErrServer},
			"ended after reasoning alone": {role + reasoning + done, core.ErrEmptyOutput},
		} {
			t.Run(name+" with entry "+entry, func(t *testing.T) {
				srv, fakeA, fakeB := routeTwoVendors(t)
				boundsRoute(t, srv, entry)
				fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: c.raw}})
				resp := streamPostWith(t, srv, streamSayHi)
				if resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
					t.Fatalf("headers = %v", resp.Header)
				}
				events := streamEvents(t, resp)
				if text, finish, _ := streamText(t, events); text != "Hello from the fake vendor." || finish != "stop" || events[len(events)-2] != "[DONE]" {
					t.Fatalf("events %q", events)
				}
				var first streamChunk
				if err := json.Unmarshal([]byte(events[0]), &first); err != nil || first.ID == "a1" {
					t.Fatalf("first event %s, want fake-b's", events[0])
				}
				rows := streamRows(t, srv, resp)
				if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != c.kind || rows[0].TTFTMS != 0 ||
					rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || !rows[1].FellBack {
					t.Fatalf("rows = %+v", rows)
				}
				if len(fakeB.Requests()) != 1 {
					t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
				}
			})
		}
	}
}

// A vendor that takes requests and never streams opens its circuit, as one that never answers does: a first_token_ms
// cut counts once the try ran for first_token_ms, so after five, later calls skip the vendor and go straight to the
// next tier.
func TestStreamFirstTokenMSOpensTheCircuit(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_token_ms":200`)
	fakeA.SetDefault(fakevendor.Reply{Delay: 3 * time.Second})

	for i := range 8 {
		resp := streamPostWith(t, srv, streamSayHi)
		events := streamEvents(t, resp)
		if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-b" {
			t.Fatalf("call %d: vendor %q, events %q", i+1, resp.Header.Get(core.HeaderVendor), events)
		}
		rows := streamRows(t, srv, resp)
		want := core.ErrTimeout
		if i >= 5 {
			want = core.ErrCircuitOpen
		}
		if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != want || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
			t.Fatalf("call %d: rows = %+v, want fake-a's %s then fake-b", i+1, rows, want)
		}
	}
	if len(fakeA.Requests()) != 5 || len(fakeB.Requests()) != 8 {
		t.Fatalf("fake-a got %d requests, fake-b %d; want 5 and 8", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// A model whose stored timeout_ms was lowered under its first_token_ms, past the write check, still loads and serves:
// the shorter timeout_ms bounds the wait for the first content.
func TestStreamStoredFirstTokenMSAtTimeoutStillServes(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"timeout_ms":30000,"first_token_ms":3000`)
	if _, err := srv.Store.Pool().Exec(context.Background(), `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,timeout_ms}', '300')
		WHERE project = 'demo' AND kind = 'model' AND name = 'small-1'`); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}

	resp := streamPostWith(t, srv, streamSayHi)
	if text, _, _ := streamText(t, streamEvents(t, resp)); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("vendor %q, text %q", resp.Header.Get(core.HeaderVendor), text)
	}

	fakeA.Script(fakevendor.Reply{Delay: 3 * time.Second})
	start := time.Now()
	resp = streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if took := time.Since(start); took > 2*time.Second || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("took %v, vendor %q, events %q", took, resp.Header.Get(core.HeaderVendor), events)
	}
	if rows := streamRows(t, srv, resp); len(rows) != 2 || rows[0].ErrorMessage != "bobr: no content within the route vendor's timeout_ms" ||
		len(fakeB.Requests()) != 1 {
		t.Fatalf("rows = %+v, fake-b got %d requests", rows, len(fakeB.Requests()))
	}
}

const firstAnswerTimeout = "bobr: no answer within the route vendor's first_answer_ms"

// thinking is fake-a's answer as a reasoning model streams it: 100 reasoning deltas 20 ms apart, about 2 s of reasoning
// before its text, far past every first_answer_ms below, so only first_answer_ms ends the attempt in time.
func thinking() fakevendor.Reply {
	return fakevendor.Reply{Text: "The slow answer.",
		Stream: &fakevendor.StreamReply{Reasoning: slices.Repeat([]string{"Thinking it over. "}, 100), Gap: 20 * time.Millisecond}}
}

// A tier that streams reasoning past its first_answer_ms without starting its answer loses the call to the next tier,
// though its reasoning keeps it within idle_ms: the caller gets the next tier's stream as if it were the first. The cut
// attempt is a row with kind timeout whose message says first_answer_ms, in the ledger and the call's attempts. The
// vendor billed the reasoning it streamed, which the fake vendor, as an OpenAI-format one, reports no usage for before
// its last chunk: the row counts the request and the streamed reasoning, and its cost is an estimate.
func TestStreamFirstAnswerMSCutsReasoningToTheNextTier(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"timeout_ms":30000,"first_answer_ms":1000,"idle_ms":1000`)
	fakeA.Script(thinking())

	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if took := time.Since(start); took < time.Second {
		t.Fatalf("the answer took %v, under first_answer_ms", took)
	}
	if text, finish, _ := streamText(t, events); text != "Hello from the fake vendor." || finish != "stop" || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q, want fake-b's answer", events)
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
	if a := rows[0]; a.Vendor != "fake-a" || a.Tier != 0 || a.Status != "error" || a.ErrorKind != core.ErrTimeout || a.ErrorMessage != firstAnswerTimeout ||
		!a.Stream || a.TTFTMS != 0 || a.LatencyMS < 1000 {
		t.Fatalf("first attempt = %+v", a)
	}
	// "Say hi" is 6 bytes: 1 token. Each reasoning delta is 18 bytes, and the first comes a second before the cut.
	if a := rows[0]; a.Usage.InputTokens != 1 || a.Usage.OutputTokens < 5 || !a.Usage.UnitsCounted || a.CostUSD <= 0 ||
		a.CostSource != core.CostEstimate {
		t.Fatalf("first attempt's usage %+v, cost %v from %q; want the reasoning estimated", a.Usage, a.CostUSD, a.CostSource)
	}
	if b := rows[1]; b.Vendor != "fake-b" || b.Tier != 1 || b.Status != "ok" || !b.FellBack || !b.Stream {
		t.Fatalf("second attempt = %+v", b)
	}
	if att := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(att) != 2 || att[0].ErrorKind != core.ErrTimeout ||
		att[0].ErrorMessage != firstAnswerTimeout {
		t.Fatalf("the call's attempts = %+v", att)
	}
}

// A tier whose answer starts within its first_answer_ms keeps the call, after reasoning, however long the rest of the
// answer takes: the bound ends at the first text. Here the text starts at 600 ms and ends after 1200 ms.
func TestStreamFirstAnswerMSKeepsAnAnswerThatStarts(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_answer_ms":1000`)
	fakeA.Script(fakevendor.Reply{Text: "one two three", Stream: &fakevendor.StreamReply{Reasoning: []string{"Let me", " think."}, Gap: 300 * time.Millisecond}})

	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, finish, _ := streamText(t, events); text != "one two three" || finish != "stop" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	if len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
	}
	if row := oneRow(t, srv, resp); row.Vendor != "fake-a" || row.Status != "ok" || row.FellBack || row.TTFTMS < 600 || row.LatencyMS < 1200 {
		t.Fatalf("row = %+v", row)
	}
}

// A tool call is the start of an answer as text is: after reasoning, it commits the attempt within first_answer_ms,
// and the caller gets the tool call.
func TestStreamFirstAnswerMSKeepsAToolCall(t *testing.T) {
	const (
		head      = `data: {"id":"t1","object":"chat.completion.chunk","model":"small-1","choices":[{"index":0,"delta":`
		tail      = `,"finish_reason":null}]}` + "\n\n"
		role      = head + `{"role":"assistant","content":""}` + tail
		reasoning = head + `{"reasoning_content":"I should look it up."}` + tail
		call      = head + `{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"hi\"}"}}]}` + tail
		done      = `data: {"id":"t1","object":"chat.completion.chunk","model":"small-1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` +
			"\n\ndata: [DONE]\n\n"
	)
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_answer_ms":300`)
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: role + reasoning + call + done}})

	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if resp.Header.Get(core.HeaderVendor) != "fake-a" || len(events) < 2 || !strings.Contains(events[0], `"lookup"`) ||
		!strings.Contains(strings.Join(events, "\n"), `"finish_reason":"tool_calls"`) {
		t.Fatalf("vendor %q, events %q, want fake-a's tool call", resp.Header.Get(core.HeaderVendor), events)
	}
	if len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
	}
	if row := oneRow(t, srv, resp); row.Vendor != "fake-a" || row.Status != "ok" || row.FellBack {
		t.Fatalf("row = %+v", row)
	}
}

// A first_answer_ms cut is a timeout, so a rule that retries timeouts retries the same tier, two more times with no
// retry_ms, before the call moves on to the next tier.
func TestStreamFirstAnswerMSRetriesATimeout(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_answer_ms":200,"on":{"timeout":"retry"}`)
	fakeA.Script(thinking(), thinking(), thinking())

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
		if r.Vendor != "fake-a" || r.Status != "error" || r.ErrorKind != core.ErrTimeout || r.ErrorMessage != firstAnswerTimeout {
			t.Fatalf("attempt %d = %+v", i+1, r)
		}
	}
	if last := rows[3]; last.Vendor != "fake-b" || last.Status != "ok" {
		t.Fatalf("last attempt = %+v", last)
	}
}

// The time a first_answer_ms cut takes counts toward the entry's retry_ms, as any try's time does. With
// first_answer_ms 600 and retry_ms 5500, the first try leaves at most 4.9 s, under the 5 s a retry needs, so the call
// moves on to the next tier after one try; were the cut's time left out, 5.5 s would be left and the tier would retry.
// A slower machine only leaves less, so the outcome does not hang on time.
func TestStreamFirstAnswerMSCountsTowardRetryMS(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_answer_ms":600,"on":{"timeout":"retry"},"retry_ms":5500`)
	fakeA.Script(thinking(), thinking(), thinking())

	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	if took := time.Since(start); took < 600*time.Millisecond {
		t.Fatalf("the answer took %v, under first_answer_ms", took)
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	if rows := streamRows(t, srv, resp); len(rows) != 2 || rows[0].ErrorMessage != firstAnswerTimeout || rows[1].Vendor != "fake-b" {
		t.Fatalf("rows = %+v", rows)
	}
}

// A first_answer_ms cut never counts toward the vendor's circuit at its own bound, silent or thinking: a model that
// reasons without streaming it sends nothing until its answer, so the vendor may be up. Under 5 s it never counts,
// so after eight cuts every streamed call still tries tier 0, and a call that is not streamed, which first_answer_ms
// leaves alone, still gets its answer there. That a cut after reasoning never counts even past 5 s, and that a silent
// one does from there, is the gate's own rule (gate's TestFirstAnswerTimeoutRule): a cut that long would make this
// test take minutes.
func TestStreamFirstAnswerMSLeavesTheCircuitClosed(t *testing.T) {
	for name, reply := range map[string]fakevendor.Reply{
		"no output": {Delay: 3 * time.Second},
		"reasoning": thinking(),
	} {
		t.Run(name, func(t *testing.T) {
			srv, fakeA, fakeB := routeTwoVendors(t)
			boundsRoute(t, srv, `,"first_answer_ms":200`)
			fakeA.SetDefault(reply)

			for i := range 8 {
				resp := streamPostWith(t, srv, streamSayHi)
				events := streamEvents(t, resp)
				if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-b" {
					t.Fatalf("call %d: vendor %q, events %q", i+1, resp.Header.Get(core.HeaderVendor), events)
				}
				if rows := streamRows(t, srv, resp); len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrTimeout ||
					rows[0].ErrorMessage != firstAnswerTimeout || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
					t.Fatalf("call %d: rows = %+v, want fake-a's first_answer_ms timeout then fake-b", i+1, rows)
				}
			}
			if len(fakeA.Requests()) != 8 || len(fakeB.Requests()) != 8 {
				t.Fatalf("fake-a got %d requests, fake-b %d; want 8 each", len(fakeA.Requests()), len(fakeB.Requests()))
			}

			fakeA.SetDefault(fakevendor.Reply{})
			resp, body := routeChat(t, srv)
			if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) == "true" {
				t.Fatalf("the call that is not streamed: %d, vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
			}
		})
	}
}

// A sensitive operation's rows keep no error message, but a first_answer_ms cut keeps bobr's fixed text, as a
// reserve_ms cut does: it holds nothing of the call, and without it the cut reads as the vendor's own timeout.
func TestStreamFirstAnswerMSMessageOnASensitiveRow(t *testing.T) {
	srv, fakeA, _ := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_answer_ms":200`)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	for name, reply := range map[string]fakevendor.Reply{"no output": {Delay: 3 * time.Second}, "reasoning": thinking()} {
		fakeA.Script(reply)
		resp := streamPostWith(t, srv, streamSayHi, core.HeaderOperation, "support.secret")
		streamEvents(t, resp)
		if rows := streamRows(t, srv, resp); len(rows) != 2 || !rows[0].Sensitive || rows[0].Vendor != "fake-a" ||
			rows[0].ErrorKind != core.ErrTimeout || rows[0].ErrorMessage != firstAnswerTimeout {
			t.Fatalf("%s: rows = %+v", name, rows)
		}
	}
}

// A cut after reasoning charges the call's budgets with the estimated cost its row records: budget settle and the
// ledger see one cost.
func TestStreamFirstAnswerMSCutChargesTheBudget(t *testing.T) {
	srv, fakeA, _ := routeTwoVendors(t)
	boundsRoute(t, srv, `,"first_answer_ms":1000`)
	putBudget(t, srv, "fake-a-monthly", `{"match":{"vendor":["fake-a"]},"limit":1000}`)
	srv.WaitBudgetState(t)
	fakeA.Script(thinking())

	resp := streamPostWith(t, srv, streamSayHi)
	streamEvents(t, resp)
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorMessage != firstAnswerTimeout || rows[0].CostUSD <= 0 ||
		rows[0].CostSource != core.CostEstimate {
		t.Fatalf("rows = %+v, want fake-a's cut with an estimated cost", rows)
	}
	srv.Settle(t)
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	spec := snap.Budgets["fake-a-monthly"]
	start, _ := spec.WindowAt(rows[0].StartedAt)
	counts, _, err := srv.Store.BudgetState(context.Background(), srv.Project,
		[]core.BudgetKey{{Budget: "fake-a-monthly", DefHash: spec.CountHash(), WindowStart: start}})
	if err != nil {
		t.Fatal(err)
	}
	counter := 0.0
	for _, v := range counts[0].Buckets {
		counter += v
	}
	if math.Abs(counter-rows[0].CostUSD) > 1e-12 {
		t.Fatalf("the budget counted %g, the cut row cost %g", counter, rows[0].CostUSD)
	}
}
