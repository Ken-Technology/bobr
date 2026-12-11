// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

// openAIImagesPost posts body to the images generation path of v with Authorization: Bearer key, and returns the
// status and the read body.
func openAIImagesPost(t *testing.T, v *Vendor, key, body string) (int, []byte) {
	t.Helper()
	return openAIImagesPostTo(t, v, "/v1/images/generations", key, body)
}

// openAIImagesPostTo is openAIImagesPost to path.
func openAIImagesPostTo(t *testing.T, v *Vendor, path, key, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, b
}

// openAIImagesData decodes an images answer's top level and data.
func openAIImagesData(t *testing.T, body []byte) (map[string]json.RawMessage, []map[string]string) {
	t.Helper()
	var top map[string]json.RawMessage
	var data []map[string]string
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if err := json.Unmarshal(top["data"], &data); err != nil {
		t.Fatalf("data: %v: %s", err, body)
	}
	return top, data
}

func TestOpenAIImagesDefault(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"model":"m","prompt":"p","n":3}`, 3},
		{`{"model":"m","prompt":"p"}`, 1},
		{`{"model":"m","prompt":"p","n":50}`, 10},
	} {
		status, body := openAIImagesPost(t, v, "sk-a", c.body)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", c.body, status, body)
		}
		top, data := openAIImagesData(t, body)
		if string(top["created"]) != "1700000000" || top["usage"] != nil || top["size"] != nil {
			t.Errorf("%s: answer %s", c.body, body)
		}
		if len(data) != c.want {
			t.Fatalf("%s: %d images, want %d", c.body, len(data), c.want)
		}
		for i, d := range data {
			if len(d) != 1 || d["b64_json"] == "" {
				t.Fatalf("%s: image %d is %v, want only b64_json", c.body, i, d)
			}
			raw, err := base64.StdEncoding.DecodeString(d["b64_json"])
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width != 1 || cfg.Height != 1 {
				t.Fatalf("%s: image %d: %+v, %v; want a 1x1 PNG", c.body, i, cfg, err)
			}
		}
	}
}

func TestOpenAIImagesEdits(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	status, body := openAIImagesPostTo(t, v, "/v1/images/edits", "sk-a",
		`{"prompt":"p","images":[{"image_url":"data:image/png;base64,aGk="}],"n":2}`)
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	_, data := openAIImagesData(t, body)
	if len(data) != 2 {
		t.Fatalf("%d images: %s", len(data), body)
	}
	for i, d := range data {
		if len(d) != 1 || d["b64_json"] != openAIImagePNG {
			t.Errorf("image %d is %v, want only b64_json", i, d)
		}
	}
}

func TestOpenAIImagesURL(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	status, body := openAIImagesPost(t, v, "sk-a", `{"model":"m","prompt":"p","n":2,"response_format":"url"}`)
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	_, data := openAIImagesData(t, body)
	if len(data) != 2 {
		t.Fatalf("%d images: %s", len(data), body)
	}
	for i, d := range data {
		if want := fmt.Sprintf("https://images.example/fake-%d.png", i); len(d) != 1 || d["url"] != want {
			t.Errorf("image %d is %v, want only url %s", i, d, want)
		}
	}
}

func TestOpenAIImagesKeyAndErrors(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	wantError := func(status, want int, body []byte) {
		t.Helper()
		var e struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		if status != want || json.Unmarshal(body, &e) != nil || e.Error.Message == "" || e.Error.Type == "" {
			t.Errorf("got %d %s, want %d in the OpenAI error shape", status, body, want)
		}
	}
	status, body := openAIImagesPost(t, v, "other", `{"model":"m","prompt":"p"}`)
	wantError(status, http.StatusUnauthorized, body)

	resp, err := http.Post(v.URL+"/_fake/script", "application/json", strings.NewReader(`[{"status": 400}]`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("script: %d", resp.StatusCode)
	}
	status, body = openAIImagesPost(t, v, "sk-a", `{"model":"m","prompt":"p"}`)
	wantError(status, http.StatusBadRequest, body)

	// The scripted reply is spent: the next request gets the built answer.
	if status, body = openAIImagesPost(t, v, "sk-a", `{"model":"m","prompt":"p"}`); status != http.StatusOK {
		t.Errorf("after the script: %d %s", status, body)
	}
	if n := len(v.Requests()); n != 3 {
		t.Errorf("the fake logged %d requests, want 3", n)
	}
}

// output_format gif answers each image as a 2-frame animated GIF, on both image paths; another format still answers
// the PNG, and response_format url still answers URLs.
func TestOpenAIImagesGIF(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	for _, c := range []struct{ path, body string }{
		{"/v1/images/generations", `{"model":"m","prompt":"p","n":2,"output_format":"gif","frame_count":9}`},
		{"/v1/images/edits", `{"prompt":"p","images":[{"image_url":"data:image/png;base64,aGk="}],"n":2,"output_format":"GIF"}`},
	} {
		status, body := openAIImagesPostTo(t, v, c.path, "sk-a", c.body)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", c.path, status, body)
		}
		_, data := openAIImagesData(t, body)
		if len(data) != 2 {
			t.Fatalf("%s: %d images: %s", c.path, len(data), body)
		}
		for i, d := range data {
			raw, err := base64.StdEncoding.DecodeString(d["b64_json"])
			if len(d) != 1 || err != nil || !bytes.HasPrefix(raw, []byte("GIF89a")) {
				t.Fatalf("%s: image %d is %v, want only a GIF b64_json", c.path, i, d)
			}
			g, err := gif.DecodeAll(bytes.NewReader(raw))
			if err != nil || len(g.Image) != 2 || g.Config.Width != 2 || g.Config.Height != 2 {
				t.Fatalf("%s: image %d: %v; want 2 frames of 2x2", c.path, i, err)
			}
		}
	}

	status, body := openAIImagesPost(t, v, "sk-a", `{"model":"m","prompt":"p","output_format":"png"}`)
	if _, data := openAIImagesData(t, body); status != http.StatusOK || len(data) != 1 || data[0]["b64_json"] != openAIImagePNG {
		t.Fatalf("png: %d %s", status, body)
	}
	status, body = openAIImagesPost(t, v, "sk-a", `{"model":"m","prompt":"p","output_format":"gif","response_format":"url"}`)
	if _, data := openAIImagesData(t, body); status != http.StatusOK || len(data) != 1 || data[0]["url"] != "https://images.example/fake-0.png" {
		t.Fatalf("gif by url: %d %s", status, body)
	}
}

// An image request that asks for a gif under providerOptions.<maker>.outputFormat, as an AI-SDK gateway takes a
// maker's options, answers the GIF too; another format there still answers the PNG.
func TestOpenAIImagesProviderOptionsGIF(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	for _, body := range []string{
		`{"prompt":"p","providerOptions":{"openai":{"outputFormat":"gif"}}}`,
		`{"prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true},"maker-b":{"outputFormat":"GIF","frameCount":9}}}`,
	} {
		status, out := openAIImagesPost(t, v, "sk-a", body)
		_, data := openAIImagesData(t, out)
		if status != http.StatusOK || len(data) != 1 || data[0]["b64_json"] != openAIImageGIF {
			t.Fatalf("%s: %d %s, want the GIF", body, status, out)
		}
	}
	status, out := openAIImagesPost(t, v, "sk-a", `{"prompt":"p","providerOptions":{"openai":{"outputFormat":"png"}}}`)
	if _, data := openAIImagesData(t, out); status != http.StatusOK || len(data) != 1 || data[0]["b64_json"] != openAIImagePNG {
		t.Fatalf("png: %d %s", status, out)
	}
}
