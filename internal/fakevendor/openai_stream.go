// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// StreamReply shapes a streamed answer. The zero value streams the reply's text one word at a time, at once.
type StreamReply struct {
	Pieces     []string        // the text, one piece per chunk; nil splits Text (or the default text) before each space; an empty non-nil slice sends no text
	Reasoning  []string        // reasoning sent before the text, one piece per chunk as the delta's reasoning_content; OpenAI chat streams only
	Gap        time.Duration   // the pause before each piece after the first, reasoning and text alike
	Hold       <-chan struct{} // when set, the stream stops after the first piece until Hold is closed; a test that sets it must close it
	BreakAfter int             // above 0: the answer ends after that many pieces, with no finish chunk, no usage and no [DONE]
	Raw        string          // when set, written as is as the event-stream body instead of the built stream
}

// wantsStream reports whether body is a JSON object whose "stream" is true.
func wantsStream(body []byte) bool {
	var in struct {
		Stream bool `json:"stream"`
	}
	return json.Unmarshal(body, &in) == nil && in.Stream
}

// streamChunk is one chat.completion.chunk, with its keys in the order OpenAI sends them.
type streamChunk struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []streamChoice `json:"choices"`
	Usage   any            `json:"usage,omitempty"`
}

type streamChoice struct {
	Index        int         `json:"index"`
	Delta        streamDelta `json:"delta"`
	Logprobs     any         `json:"logprobs"`
	FinishReason *string     `json:"finish_reason"`
}

type streamDelta struct {
	Role             string  `json:"role,omitempty"`
	Content          *string `json:"content,omitempty"`
	ReasoningContent *string `json:"reasoning_content,omitempty"`
	// ProviderMetadata is in the delta of the last chunk of a call an AI-SDK gateway served fast (gatewayMetadata).
	ProviderMetadata any `json:"provider_metadata,omitempty"`
}

// answerOpenAIStream writes a streamed chat completion in OpenAI's format.
func answerOpenAIStream(w http.ResponseWriter, req Request, r Reply) {
	var sr StreamReply
	if r.Stream != nil {
		sr = *r.Stream
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if sr.Raw != "" {
		_, _ = io.WriteString(w, sr.Raw)
		_ = rc.Flush()
		return
	}

	var in struct {
		Model         string `json:"model"`
		StreamOptions struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	_ = json.Unmarshal(req.Body, &in)
	pieces := sr.Pieces
	if pieces == nil {
		text := r.Text
		if text == "" {
			text = "Hello from the fake vendor."
		}
		pieces = splitBeforeSpaces(text)
	}
	finish := r.FinishReason
	if finish == "" {
		finish = "stop"
	}
	head := streamChunk{ID: fmt.Sprintf("chatcmpl-fake-%d", openAISeq.Add(1)), Object: "chat.completion.chunk",
		Created: time.Now().Unix(), Model: in.Model}
	// send writes one event and flushes it. false means the caller is gone.
	send := func(data []byte) bool {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	delta := func(d streamDelta, finish *string) bool {
		c := head
		c.Choices = []streamChoice{{Delta: d, FinishReason: finish}}
		b, _ := json.Marshal(c)
		return send(b)
	}

	empty := ""
	if !delta(streamDelta{Role: "assistant", Content: &empty}, nil) {
		return
	}
	for i, p := range sr.Reasoning {
		if i > 0 && !wait(req.in.Context(), sr.Gap) {
			return
		}
		if !delta(streamDelta{ReasoningContent: &p}, nil) {
			return
		}
	}
	for i, p := range pieces {
		if (i > 0 || len(sr.Reasoning) > 0) && !wait(req.in.Context(), sr.Gap) { // a client that leaves during a gap frees its slot at once
			return
		}
		if !delta(streamDelta{Content: &p}, nil) {
			return
		}
		if sr.BreakAfter > 0 && i+1 >= sr.BreakAfter {
			return
		}
		if i == 0 && sr.Hold != nil {
			<-sr.Hold
		}
	}
	if sr.BreakAfter > 0 {
		return
	}
	if metadata := gatewayMetadata(servedSpeed(req.Body, r)); metadata != nil {
		// An AI-SDK gateway ends in one chunk: the finish reason, the provider_metadata in its delta, and the usage
		// when asked for.
		c := head
		c.Choices = []streamChoice{{Delta: streamDelta{ProviderMetadata: metadata}, FinishReason: &finish}}
		if in.StreamOptions.IncludeUsage {
			c.Usage = openAIUsage(r.Usage)
		}
		if b, _ := json.Marshal(c); !send(b) {
			return
		}
		send([]byte("[DONE]"))
		return
	}
	if !delta(streamDelta{}, &finish) {
		return
	}
	if in.StreamOptions.IncludeUsage {
		c := head
		c.Choices = []streamChoice{}
		c.Usage = openAIUsage(r.Usage)
		b, _ := json.Marshal(c)
		if !send(b) {
			return
		}
	}
	send([]byte("[DONE]"))
}

// splitBeforeSpaces cuts s before each space: "one two" is "one", " two".
func splitBeforeSpaces(s string) []string {
	var out []string
	start := 0
	for i := 1; i < len(s); i++ {
		if s[i] == ' ' {
			out = append(out, s[start:i])
			start = i
		}
	}
	return append(out, s[start:])
}
