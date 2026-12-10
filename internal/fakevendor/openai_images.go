// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
)

func init() {
	addFormat("POST /v1/images/generations", format{answer: openAIImagesAnswer, fail: openAIFail})
	addFormat("POST /v1/images/edits", format{answer: openAIImagesAnswer, fail: openAIFail}) // the same answer
}

// openAIImagePNG is a 1x1 PNG, base64: the image of every built images answer.
const openAIImagePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// openAIMaxImages is the most images a built images answer holds.
const openAIMaxImages = 10

// openAIImagesAnswer writes an OpenAI image generation answer with the request's n images (default 1, at most
// 10). Each is {"b64_json": <a 1x1 PNG>}, or {"url": "https://images.example/fake-<i>.png"} when the request's
// response_format is url. It reports no usage and no size, as dall-e-3 does, so a test's facts come from the
// request.
func openAIImagesAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		N              int    `json:"n"`
		ResponseFormat string `json:"response_format"`
	}
	_ = json.Unmarshal(req.Body, &in)
	n := min(max(in.N, 1), openAIMaxImages)
	data := make([]map[string]string, n)
	for i := range data {
		if in.ResponseFormat == "url" {
			data[i] = map[string]string{"url": fmt.Sprintf("https://images.example/fake-%d.png", i)}
		} else {
			data[i] = map[string]string{"b64_json": openAIImagePNG}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"created": 1700000000, "data": data})
}
