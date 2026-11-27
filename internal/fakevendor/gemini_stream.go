// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// The Gemini stream and embeddings verbs, on both of gemini.go's path forms and with its key check.
func init() {
	geminiVerbs["streamGenerateContent"] = geminiStream
	geminiVerbs["embedContent"] = geminiEmbedOne
	geminiVerbs["batchEmbedContents"] = geminiEmbedBatch
}

// geminiStream writes a streamGenerateContent?alt=sse answer: one event per piece of the reply's text (else
// "hello"), each one GenerateContentResponse, the last adding the finish reason and the usage of a
// generateContent answer. Events end with \r\n\r\n, as Google's do. Hold stops the stream after the first
// piece, before the finish reason: when that piece is the last, the finish and usage come after the hold, in an
// event with no text. BreakAfter ends the body after that many pieces with no finish event; Raw is written as
// the body.
func geminiStream(w http.ResponseWriter, req Request, r Reply, model string) {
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
	pieces := sr.Pieces
	if pieces == nil {
		text := r.Text
		if text == "" {
			text = "hello"
		}
		pieces = splitBeforeSpaces(text)
	}
	id := fmt.Sprintf("fake-%d", geminiSeq.Add(1))
	// event writes one event and flushes it; the last one carries the finish reason and the usage. false means
	// the caller is gone.
	event := func(parts []any, last bool) bool {
		cand := map[string]any{"content": map[string]any{"role": "model", "parts": parts}, "index": 0}
		ev := map[string]any{"candidates": []any{cand}, "modelVersion": model, "responseId": id}
		if last {
			cand["finishReason"] = geminiFinish(r.FinishReason)
			ev["usageMetadata"] = geminiUsage(r.Usage)
		}
		b, _ := json.Marshal(ev)
		if _, err := fmt.Fprintf(w, "data: %s\r\n\r\n", b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	finished := false
	for i, p := range pieces {
		if i > 0 && !wait(req.in.Context(), sr.Gap) { // a client that leaves during a gap frees its slot at once
			return
		}
		hold := i == 0 && sr.Hold != nil
		last := sr.BreakAfter <= 0 && i == len(pieces)-1 && !hold
		if !event([]any{map[string]any{"text": p}}, last) {
			return
		}
		finished = last
		if sr.BreakAfter > 0 && i+1 >= sr.BreakAfter {
			return
		}
		if hold {
			select {
			case <-sr.Hold:
			case <-req.in.Context().Done():
				return
			}
		}
	}
	if !finished && sr.BreakAfter <= 0 {
		event([]any{}, true)
	}
}

// geminiFinish is the finishReason of a reply's finish reason, as geminiGenerate sends it.
func geminiFinish(reason string) string {
	switch reason {
	case "length":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	}
	return "STOP"
}

// geminiUsage is the usageMetadata of a reply, as geminiGenerate sends it: 12 prompt, 5 candidate and 7 thought
// tokens with no reply usage; with one, Completion includes Reasoning, so the candidates are Completion less
// Reasoning.
func geminiUsage(u *Usage) map[string]any {
	if u == nil {
		return map[string]any{"promptTokenCount": 12, "candidatesTokenCount": 5, "thoughtsTokenCount": 7, "totalTokenCount": 24}
	}
	return map[string]any{"promptTokenCount": u.Prompt, "cachedContentTokenCount": u.Cached, "thoughtsTokenCount": u.Reasoning,
		"candidatesTokenCount": u.Completion - u.Reasoning, "totalTokenCount": u.Prompt + u.Completion}
}

// geminiEmbedOne writes an embedContent answer: {"embedding": {"values": [...]}}, the vector of input 0.
func geminiEmbedOne(w http.ResponseWriter, req Request, _ Reply, _ string) {
	var in struct {
		OutputDimensionality int `json:"outputDimensionality"`
	}
	_ = json.Unmarshal(req.Body, &in)
	writeJSON(w, http.StatusOK, map[string]any{"embedding": map[string]any{"values": geminiVector(0, in.OutputDimensionality)}})
}

// geminiEmbedBatch writes a batchEmbedContents answer: {"embeddings": [...]}, one vector per request, in
// request order. Gemini reports no usage for either.
func geminiEmbedBatch(w http.ResponseWriter, req Request, _ Reply, _ string) {
	var in struct {
		Requests []struct {
			OutputDimensionality int `json:"outputDimensionality"`
		} `json:"requests"`
	}
	_ = json.Unmarshal(req.Body, &in)
	list := make([]any, len(in.Requests))
	for i, q := range in.Requests {
		list[i] = map[string]any{"values": geminiVector(i, q.OutputDimensionality)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"embeddings": list})
}

// geminiVector is the vector of input i: dims values (4 when 0 or less), element j being (i+1)/(j+2), as the
// OpenAI embeddings answer's.
func geminiVector(i, dims int) []float32 {
	if dims <= 0 {
		dims = 4
	}
	v := make([]float32, dims)
	for j := range v {
		v[j] = float32(i+1) / float32(j+2)
	}
	return v
}
