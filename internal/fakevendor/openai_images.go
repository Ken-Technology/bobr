// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"net/http"
	"strings"
)

func init() {
	addFormat("POST /v1/images/generations", format{answer: openAIImagesAnswer, fail: openAIFail})
	addFormat("POST /v1/images/edits", format{answer: openAIImagesAnswer, fail: openAIFail}) // the same answer
}

// openAIImagePNG is a 1x1 PNG, base64: the image of every built images answer.
const openAIImagePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// openAIImageGIF is a 2x2 animated GIF of 2 frames, base64: the image of a built images answer that asks for
// output_format gif.
var openAIImageGIF = func() string {
	palette := color.Palette{color.Black, color.White}
	anim := &gif.GIF{Delay: []int{20, 20}}
	for i := range 2 {
		frame := image.NewPaletted(image.Rect(0, 0, 2, 2), palette)
		frame.SetColorIndex(i, i, 1)
		anim.Image = append(anim.Image, frame)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, anim); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}()

// openAIMaxImages is the most images a built images answer holds.
const openAIMaxImages = 10

// openAIImagesAnswer writes an OpenAI image generation answer with the request's n images (default 1, at most
// 10). Each is {"b64_json": <a 1x1 PNG>}, or <a 2-frame 2x2 GIF> when the request's output_format, or any
// providerOptions.<name>.outputFormat (an AI-SDK gateway's form), is gif (in any case), or
// {"url": "https://images.example/fake-<i>.png"} when its response_format is url. It reports no usage and no size,
// as dall-e-3 does, so a test's facts come from the request.
func openAIImagesAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		N               int    `json:"n"`
		ResponseFormat  string `json:"response_format"`
		OutputFormat    string `json:"output_format"`
		ProviderOptions map[string]struct {
			OutputFormat string `json:"outputFormat"`
		} `json:"providerOptions"`
	}
	_ = json.Unmarshal(req.Body, &in)
	n := min(max(in.N, 1), openAIMaxImages)
	gifAsked := strings.EqualFold(in.OutputFormat, "gif")
	for _, o := range in.ProviderOptions {
		gifAsked = gifAsked || strings.EqualFold(o.OutputFormat, "gif")
	}
	b64 := openAIImagePNG
	if gifAsked {
		b64 = openAIImageGIF
	}
	data := make([]map[string]string, n)
	for i := range data {
		if in.ResponseFormat == "url" {
			data[i] = map[string]string{"url": fmt.Sprintf("https://images.example/fake-%d.png", i)}
		} else {
			data[i] = map[string]string{"b64_json": b64}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"created": 1700000000, "data": data})
}
