// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
)

// Amazon Bedrock's ConverseStream: the answer is a run of AWS event-stream frames, written with the eventstream
// encoder. The key is checked as on the converse path (bedrockCarries).

func init() {
	addFormat("POST /model/{id}/converse-stream", format{answer: bedrockStreamAnswer, fail: bedrockFail, carries: bedrockCarries})
}

// bedrockStreamAnswer writes a ConverseStream answer: messageStart, one contentBlockDelta per piece of the text
// (StreamReply.Pieces; nil splits the reply's text, else "hello", before each space), contentBlockStop,
// messageStop and metadata with the reply's usage, else 12 and 5, as the converse path counts them. BreakAfter
// ends the body after that many pieces, with no messageStop or metadata; Raw is written as the body. A
// SigV4-signed request whose X-Amz-Content-Sha256 is not the SHA-256 of the body answers 403, as on converse.
func bedrockStreamAnswer(w http.ResponseWriter, req Request, r Reply) {
	if strings.HasPrefix(req.Header.Get("Authorization"), bedrockSigV4) {
		sum := sha256.Sum256(req.Body)
		if req.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) {
			bedrockFail(w, http.StatusUnauthorized)
			return
		}
	}
	var sr StreamReply
	if r.Stream != nil {
		sr = *r.Stream
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
	w.Header().Set("x-amzn-RequestId", fmt.Sprintf("fake-%d", bedrockSeq.Add(1)))
	w.WriteHeader(http.StatusOK)
	if sr.Raw != "" {
		_, _ = io.WriteString(w, sr.Raw)
		_ = rc.Flush()
		return
	}

	pieces := sr.Pieces
	if pieces == nil {
		text := r.Text
		if text == "" {
			text = "hello"
		}
		pieces = splitBeforeSpaces(text)
	}
	enc := eventstream.NewEncoder()
	// send writes one event frame and flushes it. false means the caller is gone.
	send := func(typ string, payload map[string]any) bool {
		var msg eventstream.Message
		msg.Headers.Set(":event-type", eventstream.StringValue(typ))
		msg.Headers.Set(":content-type", eventstream.StringValue("application/json"))
		msg.Headers.Set(":message-type", eventstream.StringValue("event"))
		msg.Payload, _ = json.Marshal(payload)
		return enc.Encode(w, msg) == nil && rc.Flush() == nil
	}

	if !send("messageStart", map[string]any{"role": "assistant"}) {
		return
	}
	for i, p := range pieces {
		if i > 0 && !wait(req.in.Context(), sr.Gap) { // a client that leaves during a gap frees its slot at once
			return
		}
		if !send("contentBlockDelta", map[string]any{"contentBlockIndex": 0, "delta": map[string]any{"text": p}}) {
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
	stop := "end_turn"
	switch r.FinishReason {
	case "length":
		stop = "max_tokens"
	case "content_filter":
		stop = "content_filtered"
	}
	in, out, cached := 12, 5, 0
	if u := r.Usage; u != nil {
		in, out, cached = u.Prompt-u.Cached, u.Completion, u.Cached
	}
	if !send("contentBlockStop", map[string]any{"contentBlockIndex": 0}) || !send("messageStop", map[string]any{"stopReason": stop}) {
		return
	}
	send("metadata", map[string]any{
		"usage": map[string]any{"inputTokens": in, "outputTokens": out, "totalTokens": in + out + cached,
			"cacheReadInputTokens": cached, "cacheWriteInputTokens": 0},
		"metrics": map[string]any{"latencyMs": 1},
	})
}
