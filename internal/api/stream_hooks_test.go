// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// streamPostWith is streamPost with extra request header pairs.
func streamPostWith(t *testing.T, srv *servertest.Server, body string, header ...string) *http.Response {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(core.HeaderOperation, "support.reply")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// hitCache is a response cache that answers every lookup with a hit on resp, or on a stored "cached answer"
// when resp is nil.
type hitCache struct {
	storedAt time.Time
	resp     *core.Response
}

func (c hitCache) Lookup(context.Context, core.CacheQuery) core.CacheLookup {
	resp := c.resp
	if resp == nil {
		resp = &core.Response{
			Content:      []core.ContentPart{{Type: core.PartText, Text: "cached answer"}},
			FinishReason: "stop", Usage: core.Usage{InputTokens: 3, OutputTokens: 2},
		}
	}
	return core.CacheLookup{Status: core.CacheHit, StoredAt: c.storedAt, SourceCallID: "S", Response: resp}
}

func (hitCache) Fill(core.CacheQuery, core.CacheLookup, *core.Response, core.CallRow) {}

// markAdmitter admits every attempt with a budget mark.
type markAdmitter struct{}

func (markAdmitter) Admit(context.Context, core.AdmitInput) core.Admission {
	return core.Admission{Budget: &core.BudgetMark{Action: core.BudgetOver, Budget: "b1"}}
}

// endObserver keeps every CallEnd it hears. (hooks_test.go already has a recObserver.)
type endObserver struct {
	mu   sync.Mutex
	ends []core.CallEnd
}

func (o *endObserver) CallEnded(e core.CallEnd) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ends = append(o.ends, e)
}

// of returns the CallEnd of the call that resp answered.
func (o *endObserver) of(t *testing.T, resp *http.Response) core.CallEnd {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	id := resp.Header.Get(core.HeaderCallID)
	for _, e := range o.ends {
		if e.CallID == id {
			return e
		}
	}
	t.Fatalf("no CallEnd for call %q among %d", id, len(o.ends))
	return core.CallEnd{}
}

// A cache hit on a streamed call is replayed as a stream, and no vendor is called.
func TestStreamReplaysACacheHit(t *testing.T) {
	rec := &endObserver{}
	start := time.Now()
	srv, fakeA := streamOneVendor(t, func(p *api.Parts) {
		p.Cache, p.Observer = hitCache{storedAt: start.Add(-90 * time.Second)}, rec
	})
	resp := streamPost(t, srv, streamSayHiUsage)
	events := streamEvents(t, resp)
	text, finish, usage := streamText(t, events)
	if text != "cached answer" || finish != "stop" || usage != 1 || !slices.Equal(events[len(events)-2:], []string{"[DONE]", "EOF"}) {
		t.Fatalf("text %q, finish %q, %d usage chunks, events %q", text, finish, usage, events)
	}
	var u streamChunk
	if err := json.Unmarshal([]byte(events[len(events)-3]), &u); err != nil || u.Usage == nil ||
		u.Usage.PromptTokens != 3 || u.Usage.CompletionTokens != 2 {
		t.Fatalf("usage chunk %s", events[len(events)-3])
	}
	h := resp.Header
	if age := h.Get(core.HeaderCacheAge); h.Get(core.HeaderCache) != "hit" || !ageSince(age, 90, start) ||
		h.Get(core.HeaderTraceID) == "" || h.Values(core.HeaderVendor) != nil {
		t.Fatalf("headers = %v", h)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
	if row := oneRow(t, srv, resp); row.CacheStatus != core.CacheHit || !row.Stream || row.CacheHitOf != "S" || row.Status != "ok" {
		t.Fatalf("row = %+v", row)
	}
	if e := rec.of(t, resp); e.FirstChunkAt.IsZero() || e.FirstChunkAt.Before(e.StartedAt) || e.FirstChunkAt.After(e.EndedAt) {
		t.Fatalf("started %v, first chunk %v, ended %v", e.StartedAt, e.FirstChunkAt, e.EndedAt)
	}
}

// A replayed cache hit carries the stored tool calls, each whole in one delta at its index.
func TestStreamReplaysToolCalls(t *testing.T) {
	stored := &core.Response{FinishReason: "tool_calls", Usage: core.Usage{InputTokens: 3, OutputTokens: 2},
		ToolCalls: []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)}}}
	srv, fakeA := streamOneVendor(t, func(p *api.Parts) { p.Cache = hitCache{storedAt: time.Now(), resp: stored} })
	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if _, finish, _ := streamText(t, events); finish != "tool_calls" || len(events) != 4 || events[2] != "[DONE]" {
		t.Fatalf("finish %q, events %q", finish, events)
	}
	var c struct {
		Choices []struct {
			Delta struct {
				ToolCalls []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(events[0]), &c); err != nil || len(c.Choices) != 1 || len(c.Choices[0].Delta.ToolCalls) != 1 {
		t.Fatalf("tool call chunk %s", events[0])
	}
	if tc := c.Choices[0].Delta.ToolCalls[0]; tc.Index != 0 || tc.ID != "call_1" || tc.Function.Name != "lookup_order" ||
		tc.Function.Arguments != `{"order_id":"A-1"}` {
		t.Fatalf("tool call %+v", tc)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
}

// goneSink is the sink of a caller that has gone: Begin works, and every chunk fails.
type goneSink struct{}

func (goneSink) Begin(api.StreamStart) error { return nil }
func (goneSink) Chunk(*core.Chunk) error     { return errors.New("broken pipe") }

// A caller that goes away during a replayed cache hit ends the call canceled, with an error row.
func TestStreamReplayCallerGone(t *testing.T) {
	srv, _ := slice(t, func(p *api.Parts) { p.Cache = hitCache{storedAt: time.Now()} })
	res := api.New(srv.Parts).Call(context.Background(), api.CallInput{
		Principal: core.Principal{Project: "demo", Name: "admin", Kind: "key", Role: core.RoleAdmin},
		Operation: "support.reply", Sink: goneSink{}, Request: &core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}})
	var ve *core.VendorError
	if !errors.As(res.Err, &ve) || ve.Kind != core.ErrCanceled || len(res.Rows) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if r := res.Rows[0]; r.Status != "error" || r.ErrorKind != core.ErrCanceled || !r.Stream || r.CacheHitOf != "S" {
		t.Fatalf("row = %+v", r)
	}
}

// The trace, cache and budget headers go out at stream start; the overhead comes as a trailer.
func TestStreamStartHeaders(t *testing.T) {
	srv, _ := streamOneVendor(t, func(p *api.Parts) { p.Admitter = markAdmitter{} })
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderTraceParent, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h := resp.Header
	if h.Get(core.HeaderTraceID) != "4bf92f3577b34da6a3ce929d0e0e4736" || h.Get(core.HeaderCache) != "off" ||
		!strings.Contains(h.Get(core.HeaderBudget), "action=over") || h.Values(core.HeaderOverheadMS) != nil {
		t.Fatalf("headers = %v", h)
	}
	// net/http moves a declared Trailer header into resp.Trailer, with each value nil until the body ends.
	if _, ok := resp.Trailer[core.HeaderOverheadMS]; !ok || len(resp.Trailer) != 1 {
		t.Fatalf("trailers declared = %v", resp.Trailer)
	}
	streamEvents(t, resp)
	if ms, err := strconv.ParseInt(resp.Trailer.Get(core.HeaderOverheadMS), 10, 64); err != nil || ms < 0 {
		t.Fatalf("trailer %s = %q", core.HeaderOverheadMS, resp.Trailer.Get(core.HeaderOverheadMS))
	}
}

// The overhead trailer is sent after an error event too.
func TestStreamOverheadTrailerAfterAnError(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{BreakAfter: 1}})
	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if len(events) != 3 {
		t.Fatalf("events %q", events)
	}
	streamErrorEvent(t, events[1], "server_error")
	if ms, err := strconv.ParseInt(resp.Trailer.Get(core.HeaderOverheadMS), 10, 64); err != nil || ms < 0 {
		t.Fatalf("trailer %s = %q", core.HeaderOverheadMS, resp.Trailer.Get(core.HeaderOverheadMS))
	}
}

// CallEnd.FirstChunkAt is when the first content went out on a stream, and zero on a call that is not streamed.
func TestStreamObserverFirstChunk(t *testing.T) {
	rec := &endObserver{}
	srv, _ := streamOneVendor(t, func(p *api.Parts) { p.Observer = rec })
	resp := streamPost(t, srv, streamSayHi)
	streamEvents(t, resp)
	if e := rec.of(t, resp); e.FirstChunkAt.IsZero() || e.FirstChunkAt.Before(e.StartedAt) || e.FirstChunkAt.After(e.EndedAt) {
		t.Fatalf("started %v, first chunk %v, ended %v", e.StartedAt, e.FirstChunkAt, e.EndedAt)
	}

	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if e := rec.of(t, resp); !e.FirstChunkAt.IsZero() {
		t.Fatalf("first chunk %v on a call that is not streamed", e.FirstChunkAt)
	}
}

// A vendor slower than X-Bobr-First-Token-Deadline-Ms to start loses the attempt, and the next vendor answers.
func TestStreamFirstTokenDeadlineHops(t *testing.T) {
	srv, fakeA, _ := streamTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})
	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderFirstTokenDeadline, "200")
	events := streamEvents(t, resp)
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("the answer took %v", took)
	}
	if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrTimeout ||
		rows[0].ErrorMessage != "bobr: no content within X-Bobr-First-Token-Deadline-Ms" ||
		rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
		t.Fatalf("rows = %+v", rows)
	}
}

// A gap longer than X-Bobr-Idle-Deadline-Ms after commit ends the call with a timeout in the stream.
func TestStreamIdleDeadlineAfterCommit(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	hold, _ := streamHold(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})
	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderIdleDeadline, "200")
	events := streamEvents(t, resp)
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("the stream took %v", took)
	}
	if len(events) != 3 || !strings.Contains(events[0], `"content":"one"`) || events[2] != "EOF" {
		t.Fatalf("events %q", events)
	}
	streamErrorEvent(t, events[1], "timeout")
	if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrTimeout || !row.Stream ||
		row.ErrorMessage != "bobr: the stream sent nothing for 200ms (X-Bobr-Idle-Deadline-Ms)" {
		t.Fatalf("row = %+v", row)
	}
}

// X-Bobr-Idle-Deadline-Ms counts from the vendor's first chunk: a vendor slower than it to start, but within
// X-Bobr-First-Token-Deadline-Ms, still answers.
func TestStreamIdleDeadlineSparesTheStart(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	fakeA.Script(fakevendor.Reply{Delay: 500 * time.Millisecond, Text: "one two", Stream: &fakevendor.StreamReply{}})
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderFirstTokenDeadline, "2000", core.HeaderIdleDeadline, "200")
	events := streamEvents(t, resp)
	if text, finish, _ := streamText(t, events); text != "one two" || finish != "stop" || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q", events)
	}
}

// X-Bobr-Deadline-Ms passing after commit ends the stream with a timeout error event; the trailer follows.
func TestStreamDeadlineAfterCommit(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	hold, _ := streamHold(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})
	start := time.Now()
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderDeadline, "500")
	events := streamEvents(t, resp)
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("the stream took %v", took)
	}
	if len(events) != 3 || !strings.Contains(events[0], `"content":"one"`) || events[2] != "EOF" {
		t.Fatalf("events %q", events)
	}
	streamErrorEvent(t, events[1], "timeout")
	if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrTimeout || row.ErrorMessage != "bobr: the call's deadline passed" {
		t.Fatalf("row = %+v", row)
	}
	if ms, err := strconv.ParseInt(resp.Trailer.Get(core.HeaderOverheadMS), 10, 64); err != nil || ms < 0 {
		t.Fatalf("trailer %s = %q", core.HeaderOverheadMS, resp.Trailer.Get(core.HeaderOverheadMS))
	}
}

// X-Bobr-Deadline-Ms bounds the whole call; a bad value of any of the three deadline headers is refused.
func TestDeadlineHeader(t *testing.T) {
	srv, fv := slice(t)
	fv.Script(fakevendor.Reply{Delay: 2 * time.Second})
	start := time.Now()
	resp, body := chat(t, srv, sayHi, core.HeaderDeadline, "200")
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("the answer took %v", took)
	}
	wantOpenAIError(t, resp, body, http.StatusGatewayTimeout, "timeout", "")

	for _, h := range []string{core.HeaderDeadline, core.HeaderFirstTokenDeadline, core.HeaderIdleDeadline} {
		for _, v := range []string{"0", "600001", "abc", "1.5"} {
			msg := h + " must be a whole number from 1 to 600000"
			resp, body := chat(t, srv, sayHi, h, v)
			wantOpenAIError(t, resp, body, http.StatusBadRequest, "invalid", msg)
			if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrBadRequest || row.ErrorMessage != msg {
				t.Fatalf("%s: %s: row = %+v", h, v, row)
			}
		}
	}
}

// On /v1/calls the body's deadline_ms wins over X-Bobr-Deadline-Ms.
func TestNativeBodyDeadlineWins(t *testing.T) {
	srv, fakeA := nativeStart(t)
	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})
	start := time.Now()
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", `,"deadline_ms":200`, ""), core.HeaderDeadline, "600000")
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("the call took %v", took)
	}
	nativeFailed(t, resp, body, http.StatusGatewayTimeout, "vendor_error", core.ErrTimeout)
}

// A bad X-Bobr-Deadline-Ms is refused on /v1/calls even when the body's deadline_ms is set.
func TestNativeBadDeadlineHeaderWithBody(t *testing.T) {
	srv, fakeA := nativeStart(t)
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", `,"deadline_ms":200`, ""), core.HeaderDeadline, "abc")
	e, id := nativeFailed(t, resp, body, http.StatusBadRequest, "invalid", "")
	const msg = "X-Bobr-Deadline-Ms must be a whole number from 1 to 600000"
	if e.Error.Message != msg {
		t.Fatalf("message %q, want %q", e.Error.Message, msg)
	}
	if row := nativeOneRow(t, srv, id, "refused"); row.ErrorKind != core.ErrBadRequest || row.ErrorMessage != msg {
		t.Fatalf("row = %+v", row)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
}

// X-Bobr-Deadline-Ms works on the native route on its own.
func TestNativeDeadlineHeader(t *testing.T) {
	srv, fakeA := nativeStart(t)
	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})
	start := time.Now()
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""), core.HeaderDeadline, "200")
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("the call took %v", took)
	}
	nativeFailed(t, resp, body, http.StatusGatewayTimeout, "vendor_error", core.ErrTimeout)
}
