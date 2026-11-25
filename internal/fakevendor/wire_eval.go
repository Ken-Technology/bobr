// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
)

// The wire format: bobr's own protocol, at {base_url}/{type}. A vendor added with --base-url <URL>/wire is
// answered here.

func init() {
	addFormat("POST /wire/evaluate", format{answer: wireEvalAnswer, fail: wireFail})
}

// wireEvalAnswer answers an evaluation: one verdict per item in request order, one answer per question. A
// boolean is true at 0.9. A choice is the first option at 0.7, the rest sharing 0.3 evenly, with confidence
// 0.7. A score is the middle level (the lower middle when the count is even) at 0.6, the rest sharing 0.4
// evenly. Usage is 100 units per pair, of kind vendor_unit.
func wireEvalAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Questions []struct {
			ID      string   `json:"id"`
			Kind    string   `json:"kind"`
			Options []string `json:"options"`
			Levels  []string `json:"levels"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(req.Body, &in)
	verdicts := make([]any, 0, len(in.Items))
	for _, it := range in.Items {
		answers := make([]map[string]any, 0, len(in.Questions))
		for _, q := range in.Questions {
			a := map[string]any{"question": q.ID, "kind": q.Kind}
			switch q.Kind {
			case "boolean":
				a["boolean"], a["probability"] = true, 0.9
			case "choice":
				if len(q.Options) > 0 {
					a["choice"], a["confidence"] = q.Options[0], 0.7
					a["probabilities"] = wireSpread(q.Options, 0, 0.7)
				}
			case "score":
				if len(q.Levels) > 0 {
					m := (len(q.Levels) - 1) / 2
					a["score"], a["level"] = m, q.Levels[m]
					a["probabilities"] = wireSpread(q.Levels, m, 0.6)
				}
			}
			answers = append(answers, a)
		}
		verdicts = append(verdicts, map[string]any{"item": it.ID, "answers": answers})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"verdicts": verdicts,
		"usage":    map[string]any{"units": 100 * len(in.Items) * len(in.Questions), "unit_kind": "vendor_unit"},
	})
}

// spread is a distribution over labels: labels[top] at p, the others sharing 1 - p evenly.
func wireSpread(labels []string, top int, p float64) map[string]float64 {
	out := make(map[string]float64, len(labels))
	for i, l := range labels {
		out[l] = (1 - p) / float64(len(labels)-1)
		if i == top {
			out[l] = p
		}
	}
	return out
}

// wireFail answers the wire error envelope with status, its kind by the standard table.
func wireFail(w http.ResponseWriter, status int) {
	kind := "bad_request"
	switch {
	case status == http.StatusTooManyRequests:
		kind = "rate_limit"
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		kind = "auth"
	case status == http.StatusNotFound:
		kind = "unavailable"
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		kind = "timeout"
	case status >= 500:
		kind = "server_error"
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"kind": kind, "message": "fake vendor error"}})
}
