// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
	"slices"
)

func init() {
	addFormat("/v1/embeddings", format{answer: embedAnswer, fail: openAIFail, missing: openAIMissing, openAI: true, promptOnly: true})
	addFormat("/v1/rerank", format{answer: rerankAnswer, fail: openAIFail, promptOnly: true})
}

// embedAnswer writes an OpenAI embeddings answer: one vector per input (a string input counts as one), each
// of length dimensions (default 4), where element j of input i is (i+1)/(j+2). The vectors are listed in
// reverse index order, so a client that ignores index gets them wrong.
func embedAnswer(w http.ResponseWriter, req Request, r Reply) {
	var in struct {
		Model      string          `json:"model"`
		Input      json.RawMessage `json:"input"`
		Dimensions int             `json:"dimensions"`
	}
	_ = json.Unmarshal(req.Body, &in)
	n := 1
	var list []json.RawMessage
	if json.Unmarshal(in.Input, &list) == nil {
		n = len(list)
	}
	dims := in.Dimensions
	if dims <= 0 {
		dims = 4
	}
	data := make([]any, 0, n)
	for i := n - 1; i >= 0; i-- {
		vec := make([]float32, dims)
		for j := range vec {
			vec[j] = float32(i+1) / float32(j+2)
		}
		data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": vec})
	}
	prompt := embedPromptTokens(r)
	usage := map[string]any{"prompt_tokens": prompt, "total_tokens": prompt}
	if r.Usage != nil && r.Usage.Cost != nil {
		usage["cost"] = *r.Usage.Cost
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "model": in.Model, "usage": usage})
}

// rerankAnswer writes a rerank answer in the shape Cohere's v2, Jina's and Together's share: document k
// scores len(documents[k])/1000, highest first (ties by lower index), cut to top_n when above 0.
func rerankAnswer(w http.ResponseWriter, req Request, r Reply) {
	var in struct {
		Documents []string `json:"documents"`
		TopN      int      `json:"top_n"`
	}
	_ = json.Unmarshal(req.Body, &in)
	type result struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	}
	results := make([]result, len(in.Documents))
	for k, d := range in.Documents {
		results[k] = result{Index: k, RelevanceScore: float64(len(d)) / 1000}
	}
	slices.SortStableFunc(results, func(x, y result) int {
		switch {
		case x.RelevanceScore > y.RelevanceScore:
			return -1
		case x.RelevanceScore < y.RelevanceScore:
			return 1
		}
		return 0
	})
	if in.TopN > 0 && in.TopN < len(results) {
		results = results[:in.TopN]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"usage":   map[string]any{"total_tokens": embedPromptTokens(r)},
		"meta":    map[string]any{"billed_units": map[string]any{"search_units": 1}},
	})
}

// embedPromptTokens is the reply's prompt tokens; a nil Usage means 12.
func embedPromptTokens(r Reply) int {
	if r.Usage == nil {
		return 12
	}
	return r.Usage.Prompt
}
