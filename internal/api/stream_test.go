// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

const (
	streamSayHi      = `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`
	streamSayHiUsage = `{"model":"small-1","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"Say hi"}]}`
)

// streamOneVendor starts bobr with simple.Router, which never falls back, and registers acceptance step 2.
// A failure before content is then the call's answer, whether or not the route engine is merged.
func streamOneVendor(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, append(tweaks, func(p *api.Parts) { p.Router = simple.Router{Gate: p.Gate} })...)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	return srv, fakeA
}

// streamTwoTiers is a test router: it tries the first vendor of each tier in order and stops after a success
// or a committed attempt, as the route engine does.
type streamTwoTiers struct{}

func (streamTwoTiers) Do(ctx context.Context, snap *core.Snapshot, r *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	var last error = core.Errorf(core.ErrInvalid, "model %s has no route", r.ModelName)
	for i, tier := range r.Model.Route {
		t, err := simple.TargetFor(snap, r.ModelName, i, tier.Vendors[0])
		if err != nil {
			return err
		}
		att := send(ctx, t)
		onAttempt(att)
		if att.Err == nil {
			return nil
		}
		last = att.Err
		if att.Committed {
			break
		}
	}
	return last
}

// streamTwoVendors starts bobr with streamTwoTiers and registers acceptance step 2, with fake-b an
// OpenAI-format vendor on a second fake, so a fallback can be tested.
func streamTwoVendors(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, append(tweaks, func(p *api.Parts) { p.Router = streamTwoTiers{} })...)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-b",
		`{"spec":{"adapter":"openai","base_url":"`+fakeB.URL+`/v1","key_ref":"fake-b"}}`, core.HeaderReason, "stream test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put fake-b: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	return srv, fakeA, fakeB
}

// streamEvents reads a stream's events to its end: each event's data, then "EOF".
func streamEvents(t *testing.T, resp *http.Response) []string {
	t.Helper()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d, content type %q: %s", resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
	rd := bufio.NewReader(resp.Body)
	var out []string
	for {
		d := streamNext(t, rd)
		out = append(out, d)
		if d == "EOF" {
			return out
		}
	}
}

// streamText joins the content of the chunks among events, and returns the finish reason and the number of
// usage chunks. It fails the test on an event that is not a chunk.
func streamText(t *testing.T, events []string) (text, finish string, usageChunks int) {
	t.Helper()
	for _, d := range events {
		if d == "[DONE]" || d == "EOF" {
			continue
		}
		var c streamChunk
		if err := json.Unmarshal([]byte(d), &c); err != nil || c.Object != "chat.completion.chunk" || c.Error != nil {
			t.Fatalf("event %s", d)
		}
		if len(c.Choices) == 0 {
			usageChunks++
			continue
		}
		text += c.Choices[0].Delta.Content
		if fr := c.Choices[0].FinishReason; fr != nil {
			finish = *fr
		}
	}
	return text, finish, usageChunks
}

// streamRows returns the rows of the call that resp answered, by attempt.
func streamRows(t *testing.T, srv *servertest.Server, resp *http.Response) []core.CallRow {
	t.Helper()
	rows := rowsOf(t, srv, resp)
	slices.SortFunc(rows, func(a, b core.CallRow) int { return a.Attempt - b.Attempt })
	return rows
}

// streamHold returns a channel to set as StreamReply.Hold and a function that closes it once; the test's
// cleanup closes it too.
func streamHold(t *testing.T) (<-chan struct{}, func()) {
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	t.Cleanup(release)
	return hold, release
}

// streamErrorEvent checks that data is an error event in OpenAI's shape with the code.
func streamErrorEvent(t *testing.T, data, code string) {
	t.Helper()
	var e struct {
		Error *struct {
			Message string  `json:"message"`
			Type    string  `json:"type"`
			Param   *string `json:"param"`
			Code    string  `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &e); err != nil || e.Error == nil || e.Error.Code != code ||
		e.Error.Type != "server_error" || e.Error.Message == "" || !strings.Contains(data, `"param":null`) {
		t.Fatalf("error event %s, want code %s", data, code)
	}
}

func TestStreamNoUsageAsked(t *testing.T) {
	srv, _ := streamOneVendor(t)
	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	text, finish, usage := streamText(t, events)
	if text != "Hello from the fake vendor." || finish != "stop" || usage != 0 || !slices.Equal(events[len(events)-2:], []string{"[DONE]", "EOF"}) {
		t.Fatalf("text %q, finish %q, %d usage chunks, events %q", text, finish, usage, events)
	}
	// The vendor was asked for usage all the same, and the row has it.
	row := oneRow(t, srv, resp)
	if !row.Stream || row.Status != "ok" || row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 ||
		row.CostSource != core.CostPriceTable || row.TTFTMS < 0 || row.TTFTMS > row.LatencyMS || row.HTTPStatus != 200 {
		t.Fatalf("row = %+v", row)
	}
}

func TestStreamFailsBeforeContent(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	fakeA.Script(fakevendor.Reply{Status: 500})
	resp := streamPost(t, srv, streamSayHi)
	body, _ := io.ReadAll(resp.Body)
	if resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
		resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderCost) == "" {
		t.Fatalf("headers = %v", resp.Header)
	}
	wantOpenAIError(t, resp, body, http.StatusBadGateway, "server_error", "")
	row := oneRow(t, srv, resp)
	if !row.Stream || row.Status != "error" || row.ErrorKind != core.ErrServer || row.HTTPStatus != 500 || row.TTFTMS != 0 {
		t.Fatalf("row = %+v", row)
	}
}

func TestStreamFallsBackBeforeContent(t *testing.T) {
	const (
		role    = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n"
		empty   = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"\"},\"finish_reason\":null}]}\n\n"
		failure = "data: {\"error\":{\"message\":\"overloaded\",\"type\":\"server_error\",\"code\":null}}\n\n"
	)
	for name, raw := range map[string]string{
		"after a role chunk only":              role + failure,
		"an error as first event":              failure,
		"ended before any content":             role,
		"after a reasoning delta with no text": role + empty + failure,
	} {
		t.Run(name, func(t *testing.T) {
			srv, fakeA, fakeB := streamTwoVendors(t)
			fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: raw}})
			resp := streamPost(t, srv, streamSayHi)
			if resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
				t.Fatalf("headers = %v", resp.Header)
			}
			events := streamEvents(t, resp)
			text, finish, _ := streamText(t, events)
			if text != "Hello from the fake vendor." || finish != "stop" || events[len(events)-2] != "[DONE]" {
				t.Fatalf("events %q", events)
			}
			// The caller sees fake-b's response id only: nothing of fake-a went out.
			var first streamChunk
			_ = json.Unmarshal([]byte(events[0]), &first)
			if first.ID == "a1" || first.Choices[0].Delta.Role != "assistant" {
				t.Fatalf("first chunk %s", events[0])
			}
			rows := streamRows(t, srv, resp)
			if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrServer || !rows[0].Stream ||
				rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || !rows[1].Stream || !rows[1].FellBack {
				t.Fatalf("rows = %+v", rows)
			}
			if len(fakeB.Requests()) != 1 {
				t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
			}
		})
	}
}

// Reasoning text is content: it commits the attempt, so a vendor that fails, or ends, after streaming its reasoning
// and before any text ends the caller's stream with an error event, as after text, and no other vendor runs. The
// caller got the headers and nothing of the reasoning; the row counts the reasoning, which the vendor billed.
func TestStreamFailsAfterReasoning(t *testing.T) {
	const (
		role      = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n"
		reasoning = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"Let me think it through first.\"},\"finish_reason\":null}]}\n\n"
		failure   = "data: {\"error\":{\"message\":\"overloaded\",\"type\":\"server_error\",\"code\":null}}\n\n"
		done      = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	)
	for name, c := range map[string]struct {
		raw  string
		kind core.ErrorKind
	}{
		"an error after reasoning":    {role + reasoning + failure, core.ErrServer},
		"ended after reasoning alone": {role + reasoning + done, core.ErrEmptyOutput},
	} {
		t.Run(name, func(t *testing.T) {
			srv, fakeA, fakeB := streamTwoVendors(t)
			fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: c.raw}})
			resp := streamPost(t, srv, streamSayHi)
			if resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) != "" {
				t.Fatalf("headers = %v", resp.Header)
			}
			events := streamEvents(t, resp)
			if len(events) != 2 || events[1] != "EOF" {
				t.Fatalf("events %q, want one error event", events)
			}
			streamErrorEvent(t, events[0], string(c.kind))
			rows := streamRows(t, srv, resp)
			if len(rows) != 1 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != c.kind || !rows[0].Stream ||
				rows[0].Usage.OutputTokens == 0 || rows[0].CostSource != core.CostEstimate {
				t.Fatalf("rows = %+v", rows)
			}
			if len(fakeB.Requests()) != 0 {
				t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
			}
		})
	}
}

func TestStreamBreaksAfterContent(t *testing.T) {
	const raw = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n" +
		"data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"},\"finish_reason\":null}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":1,\"total_tokens\":13}}\n\n"
	srv, fakeA, fakeB := streamTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: raw}}, fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{BreakAfter: 1}})

	// The second stream sends no usage: bobr counts what it streamed, so its cost is an estimate.
	for i, wantCost := range []core.CostSource{core.CostPriceTable, core.CostEstimate} {
		resp := streamPost(t, srv, streamSayHiUsage)
		if resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) != "" || resp.Header.Get(core.HeaderCost) != "" {
			t.Fatalf("headers = %v", resp.Header)
		}
		events := streamEvents(t, resp)
		if len(events) != 3 || events[2] != "EOF" {
			t.Fatalf("events %q", events)
		}
		var first streamChunk
		if err := json.Unmarshal([]byte(events[0]), &first); err != nil || len(first.Choices) != 1 ||
			first.Choices[0].Delta.Content != "one" || first.Choices[0].Delta.Role != "assistant" || first.Usage != nil {
			t.Fatalf("first event %s", events[0])
		}
		if i == 0 && first.ID != "a1" {
			t.Fatalf("response id %q, want the vendor's", first.ID)
		}
		streamErrorEvent(t, events[1], "server_error")
		rows := streamRows(t, srv, resp)
		if len(rows) != 1 {
			t.Fatalf("rows = %+v", rows)
		}
		row := rows[0]
		if row.Status != "error" || row.ErrorKind != core.ErrServer || !row.Stream || row.CostSource != wantCost || row.TTFTMS < 0 {
			t.Fatalf("row = %+v", row)
		}
		if i == 0 && (row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 1 || row.CostUSD <= 0) {
			t.Fatalf("row usage = %+v, cost %v", row.Usage, row.CostUSD)
		}
	}
	if n := len(fakeB.Requests()); n != 0 {
		t.Fatalf("fake-b got %d requests", n)
	}
}

func TestStreamTimeoutBoundsFirstContentOnly(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	put(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","timeout_ms":200}]}]}`)

	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})
	start := time.Now()
	resp := streamPost(t, srv, streamSayHi)
	body, _ := io.ReadAll(resp.Body)
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("the answer took %v", took)
	}
	wantOpenAIError(t, resp, body, http.StatusGatewayTimeout, "timeout", "")
	if row := oneRow(t, srv, resp); row.ErrorKind != core.ErrTimeout || !row.Stream {
		t.Fatalf("row = %+v", row)
	}

	// Three pieces 150 ms apart: 300 ms after the first content, past timeout_ms, and the stream completes.
	fakeA.Script(fakevendor.Reply{Text: "one two three", Stream: &fakevendor.StreamReply{Gap: 150 * time.Millisecond}})
	resp = streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "one two three" || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q", events)
	}
	if row := oneRow(t, srv, resp); row.Status != "ok" || row.LatencyMS < 300 {
		t.Fatalf("row = %+v", row)
	}
}

// On the default wiring the route engine puts timeout_ms on the attempt's context. A stream drops that deadline
// once it commits, so a long answer is never cut at timeout_ms, and timeout_ms still bounds the first content.
func TestStreamOutlivesTheRouterTimeout(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	put(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","timeout_ms":200}]}]}`)

	// Four pieces 150 ms apart: 450 ms after the first content, well past timeout_ms.
	fakeA.Script(fakevendor.Reply{Text: "one two three four", Stream: &fakevendor.StreamReply{Gap: 150 * time.Millisecond}})
	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "one two three four" || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q", events)
	}
	if row := oneRow(t, srv, resp); row.Status != "ok" || !row.Stream || row.LatencyMS < 400 {
		t.Fatalf("row = %+v", row)
	}

	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})
	start := time.Now()
	resp = streamPost(t, srv, streamSayHi)
	body, _ := io.ReadAll(resp.Body)
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("the answer took %v", took)
	}
	wantOpenAIError(t, resp, body, http.StatusGatewayTimeout, "timeout", "")
	if row := oneRow(t, srv, resp); row.ErrorKind != core.ErrTimeout || !row.Stream {
		t.Fatalf("row = %+v", row)
	}
}

// A streamed call refused before any attempt is still recorded as streamed.
func TestStreamRefusedBeforeAnAttempt(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	resp, body := chat(t, srv, `{"model":"small-9","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.nope")
	wantOpenAIError(t, resp, body, http.StatusNotFound, "not_found", "model small-9 is not registered")
	if row := oneRow(t, srv, resp); row.Status != "refused" || !row.Stream || row.Vendor != "" {
		t.Fatalf("row = %+v", row)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
}

func TestStreamIdleTimeout(t *testing.T) {
	srv, fakeA := streamOneVendor(t, func(p *api.Parts) { p.StreamIdleTimeout = 200 * time.Millisecond })
	hold, _ := streamHold(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})
	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if len(events) != 3 || !strings.Contains(events[0], `"content":"one"`) {
		t.Fatalf("events %q", events)
	}
	streamErrorEvent(t, events[1], "timeout")
	if !strings.Contains(events[1], "200ms") {
		t.Fatalf("error event %s does not name the idle timeout", events[1])
	}
	if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrTimeout || !row.Stream {
		t.Fatalf("row = %+v", row)
	}
}

func TestStreamNoContent(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Pieces: []string{}}},
		fakevendor.Reply{FinishReason: "content_filter", Stream: &fakevendor.StreamReply{Pieces: []string{}}})
	resp := streamPost(t, srv, streamSayHi)
	body, _ := io.ReadAll(resp.Body)
	wantOpenAIError(t, resp, body, http.StatusBadGateway, "empty_output", "")
	row := oneRow(t, srv, resp)
	if row.ErrorKind != core.ErrEmptyOutput || !row.Stream || row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 ||
		row.CostUSD <= 0 || row.CostSource != core.CostPriceTable {
		t.Fatalf("row = %+v", row)
	}
	// A stream the vendor ended with content_filter before any content is refused.
	resp = streamPost(t, srv, streamSayHi)
	body, _ = io.ReadAll(resp.Body)
	wantOpenAIError(t, resp, body, http.StatusBadRequest, "refused", "")
	if row := oneRow(t, srv, resp); row.ErrorKind != core.ErrRefused || row.CostUSD <= 0 {
		t.Fatalf("row = %+v", row)
	}
}

func TestStreamCallerGoesAway(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	hold, release := streamHold(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})
	resp := streamPost(t, srv, streamSayHi)
	if d := streamNext(t, bufio.NewReader(resp.Body)); !strings.Contains(d, `"content":"one"`) {
		t.Fatalf("first event %s", d)
	}
	// fake-a still holds the stream, so only the caller going away can end the attempt: the row is polled
	// before Hold is closed. Closing it first would race the server noticing the closed connection against
	// the end of the stream.
	resp.Body.Close()
	defer release()

	deadline := time.Now().Add(5 * time.Second)
	for {
		var list struct {
			Calls []core.CallRow `json:"calls"`
		}
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", "support.reply", "--json")), &list); err != nil {
			t.Fatal(err)
		}
		if len(list.Calls) == 1 {
			row := list.Calls[0]
			if row.Status != "error" || row.ErrorKind != core.ErrCanceled || !row.Stream {
				t.Fatalf("row = %+v", row)
			}
			return
		}
		if len(list.Calls) > 1 || time.Now().After(deadline) {
			t.Fatalf("calls = %+v", list.Calls)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// streamCapturer keeps the last captured answer, and stores each capture in st.
type streamCapturer struct {
	mu       sync.Mutex
	response []byte
	st       core.Store
}

func (c *streamCapturer) Capture(ctx context.Context, row core.CallRow, request, response []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.response = response
	return storeCapture(ctx, c.st, row, request, response)
}

func TestStreamCapturesTheAssembledAnswer(t *testing.T) {
	capt := &streamCapturer{}
	srv, fakeA := streamOneVendor(t, func(p *api.Parts) { capt.st, p.Capturer = p.Store, capt })
	fakeA.Script(fakevendor.Reply{Text: "one two three"})
	resp := streamPost(t, srv, streamSayHi)
	streamEvents(t, resp)
	if row := oneRow(t, srv, resp); !row.HasCapture || row.FinishReason != "stop" {
		t.Fatalf("row = %+v", row)
	}
	capt.mu.Lock()
	defer capt.mu.Unlock()
	var got core.Response
	if err := json.Unmarshal(capt.response, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 1 || got.Content[0].Text != "one two three" || got.FinishReason != "stop" ||
		got.Usage.InputTokens != 12 || got.Usage.OutputTokens != 5 || !strings.HasPrefix(got.ID, "chatcmpl-fake-") {
		t.Fatalf("captured %s", capt.response)
	}
}

// A call that is not streamed keeps stream false and no time to first chunk on its row.
func TestStreamRowOfACallNotStreamed(t *testing.T) {
	srv, _ := streamOneVendor(t)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Stream || row.TTFTMS != 0 {
		t.Fatalf("row = %+v", row)
	}
}
