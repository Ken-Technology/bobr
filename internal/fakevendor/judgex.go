// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// The judge-x format: an invented scoring vendor with a plain JSON API, served through a mapped vendor. It takes the
// default key check, so "X-Judge-Key: <key>" passes.

func init() {
	addFormat("POST /score", format{answer: judgexAnswer, fail: judgexFail})
}

// judgexAnswer scores every subject on every check at p 0.8, subjects in order and each subject's checks in order,
// and bills one credit per pair. A body that does not decode answers 400.
func judgexAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Subjects []struct {
			Ref  string `json:"ref"`
			Text string `json:"text"`
		} `json:"subjects"`
		Checks []struct {
			Name string `json:"name"`
			Ask  string `json:"ask"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(req.Body, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("the body is not a score request: %v", err)})
		return
	}
	results := make([]map[string]any, 0, len(in.Subjects)*len(in.Checks))
	for _, s := range in.Subjects {
		for _, c := range in.Checks {
			results = append(results, map[string]any{"ref": s.Ref, "name": c.Name, "p": 0.8})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"billing": map[string]any{"credits": len(in.Subjects) * len(in.Checks)},
	})
}

// judgexFail answers {"error": "fake vendor error <status>"} with status.
func judgexFail(w http.ResponseWriter, status int) {
	writeJSON(w, status, map[string]string{"error": fmt.Sprintf("fake vendor error %d", status)})
}
