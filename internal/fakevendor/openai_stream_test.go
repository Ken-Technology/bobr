// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

const (
	streamBody        = `{"model":"m","stream":true,"stream_options":{"include_usage":true},"messages":[]}`
	streamBodyNoUsage = `{"model":"m","stream":true,"messages":[]}`
)

// streamEvent is one chunk the fake sends.
type streamEvent struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Role             *string `json:"role"`
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// openStream posts body to fv and returns the open response.
func openStream(t *testing.T, fv *fakevendor.Vendor, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(fv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// nextData reads one event's data, or returns "EOF" when the body ends.
func nextData(rd *bufio.Reader) string {
	var data []string
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return "EOF"
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if len(data) > 0 {
				return strings.Join(data, "\n")
			}
			continue
		}
		if v, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimPrefix(v, " "))
		}
	}
}

// allData reads every event of a stream to its end; the last entry is "EOF".
func allData(t *testing.T, resp *http.Response) []string {
	t.Helper()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	rd := bufio.NewReader(resp.Body)
	var out []string
	for {
		d := nextData(rd)
		out = append(out, d)
		if d == "EOF" {
			return out
		}
	}
}

func decodeEvent(t *testing.T, data string) streamEvent {
	t.Helper()
	var e streamEvent
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatalf("event %q: %v", data, err)
	}
	if e.ID == "" || e.Object != "chat.completion.chunk" || e.Model != "m" {
		t.Fatalf("event = %s", data)
	}
	return e
}

// shape turns events into short names: role, the piece text in quotes, reasoning:<text>, finish:<reason>,
// usage:<p>/<c>/<t>, [DONE] and EOF.
func shape(t *testing.T, events []string) []string {
	t.Helper()
	var out []string
	var id string
	for _, d := range events {
		if d == "[DONE]" || d == "EOF" {
			out = append(out, d)
			continue
		}
		e := decodeEvent(t, d)
		if id == "" {
			id = e.ID
		} else if e.ID != id {
			t.Fatalf("event id %q, first was %q", e.ID, id)
		}
		if strings.Contains(d, `"usage"`) != (e.Usage != nil) {
			t.Fatalf("event %s has a usage key with no usage", d)
		}
		switch {
		case len(e.Choices) == 0 && e.Usage != nil:
			if !strings.Contains(d, `"choices":[]`) {
				t.Fatalf("usage event %s", d)
			}
			out = append(out, "usage:"+itoa(e.Usage.PromptTokens)+"/"+itoa(e.Usage.CompletionTokens)+"/"+itoa(e.Usage.TotalTokens))
		case len(e.Choices) != 1:
			t.Fatalf("event %s", d)
		case e.Choices[0].Delta.Role != nil:
			if *e.Choices[0].Delta.Role != "assistant" || e.Choices[0].Delta.Content == nil || *e.Choices[0].Delta.Content != "" {
				t.Fatalf("role event %s", d)
			}
			out = append(out, "role")
		case e.Choices[0].FinishReason != nil:
			out = append(out, "finish:"+*e.Choices[0].FinishReason)
		case e.Choices[0].Delta.Content != nil:
			out = append(out, `"`+*e.Choices[0].Delta.Content+`"`)
		case e.Choices[0].Delta.ReasoningContent != nil:
			out = append(out, "reasoning:"+*e.Choices[0].Delta.ReasoningContent)
		default:
			t.Fatalf("event %s", d)
		}
	}
	return out
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func sameShape(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("events:\n got  %q\n want %q", got, want)
	}
}

func TestStreamDefaultShape(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "one two three"}, fakevendor.Reply{Text: "one two three"})
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBody))),
		"role", `"one"`, `" two"`, `" three"`, "finish:stop", "usage:12/5/17", "[DONE]", "EOF")
	// Without include_usage there is no usage event.
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBodyNoUsage))),
		"role", `"one"`, `" two"`, `" three"`, "finish:stop", "[DONE]", "EOF")
}

func TestStreamDefaultText(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{FinishReason: "length", Usage: &fakevendor.Usage{Prompt: 3, Completion: 4}})
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBody))),
		"role", `"Hello"`, `" from"`, `" the"`, `" fake"`, `" vendor."`, "finish:length", "usage:3/4/7", "[DONE]", "EOF")
}

func TestStreamPiecesAndBreak(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(
		fakevendor.Reply{Stream: &fakevendor.StreamReply{Pieces: []string{}}},
		fakevendor.Reply{Text: "one two three", Stream: &fakevendor.StreamReply{BreakAfter: 1}},
		fakevendor.Reply{Stream: &fakevendor.StreamReply{Pieces: []string{"a", "b"}}},
	)
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBody))), "role", "finish:stop", "usage:12/5/17", "[DONE]", "EOF")
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBody))), "role", `"one"`, "EOF")
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBodyNoUsage))), "role", `"a"`, `"b"`, "finish:stop", "[DONE]", "EOF")
}

// A stream reply's reasoning goes out before its text, one reasoning_content delta per piece, with the gap before
// each piece after the first, reasoning and text alike. A client that leaves during the reasoning ends the answer.
func TestStreamReasoning(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(
		fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Reasoning: []string{"Let me", " think."}}},
		fakevendor.Reply{Text: "one", Stream: &fakevendor.StreamReply{Reasoning: []string{"a", "b"}, Gap: 100 * time.Millisecond}},
	)
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBody))),
		"role", "reasoning:Let me", "reasoning: think.", `"one"`, `" two"`, "finish:stop", "usage:12/5/17", "[DONE]", "EOF")
	start := time.Now()
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBodyNoUsage))), "role", "reasoning:a", "reasoning:b", `"one"`, "finish:stop", "[DONE]", "EOF")
	if took := time.Since(start); took < 200*time.Millisecond {
		t.Fatalf("the stream took %v, want a gap of 100ms before the second reasoning piece and before the text", took)
	}
}

func TestStreamHold(t *testing.T) {
	fv := fakevendor.Start(t)
	hold := make(chan struct{})
	closed := false
	t.Cleanup(func() {
		if !closed {
			close(hold)
		}
	})
	fv.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})
	resp := openStream(t, fv, streamBodyNoUsage)
	rd := bufio.NewReader(resp.Body)
	got := make(chan string, 8)
	go func() {
		for {
			d := nextData(rd)
			got <- d
			if d == "EOF" {
				return
			}
		}
	}()
	for _, want := range []string{"role", `"one"`} {
		select {
		case d := <-got:
			sameShape(t, shape(t, []string{d}), want)
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s event within 5 seconds", want)
		}
	}
	select {
	case d := <-got:
		t.Fatalf("got %q while the stream is held", d)
	case <-time.After(200 * time.Millisecond):
	}
	closed = true
	close(hold)
	select {
	case d := <-got:
		sameShape(t, shape(t, []string{d}), `" two"`)
	case <-time.After(5 * time.Second):
		t.Fatal("the second piece did not come after Hold was closed")
	}
}

func TestStreamGap(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "a b c", Stream: &fakevendor.StreamReply{Gap: 100 * time.Millisecond}})
	start := time.Now()
	sameShape(t, shape(t, allData(t, openStream(t, fv, streamBodyNoUsage))), "role", `"a"`, `" b"`, `" c"`, "finish:stop", "[DONE]", "EOF")
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Fatalf("three pieces with a 100ms gap took %v", d)
	}
}

func TestStreamRaw(t *testing.T) {
	fv := fakevendor.Start(t)
	raw := "data: {\"error\":{\"message\":\"overloaded\"}}\n\n: a comment\r\ndata: x\n"
	fv.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: raw}})
	resp := openStream(t, fv, streamBody)
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" || string(b) != raw {
		t.Fatalf("status %d, content type %q, body %q", resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
}

func TestStreamOnlyWhenAsked(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "one two"}, fakevendor.Reply{Status: 500})
	// Without "stream": true the answer is the JSON chat completion.
	resp, body := post(t, http.DefaultClient, fv.URL+"/v1/chat/completions", `{"model":"m","stream":false,"messages":[]}`)
	var out struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.Header.Get("Content-Type") != "application/json" ||
		out.Object != "chat.completion" || len(out.Choices) != 1 || out.Choices[0].Message.Content != "one two" {
		t.Fatalf("answer %d %s", resp.StatusCode, body)
	}
	// A failure on a stream request is the JSON error, not a stream.
	resp, body = post(t, http.DefaultClient, fv.URL+"/v1/chat/completions", streamBody)
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil || resp.StatusCode != 500 || resp.Header.Get("Content-Type") != "application/json" ||
		e.Error.Message == "" {
		t.Fatalf("answer %d %q %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
}
