// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	gemAIStudio = "/v1beta/models/gemini-2.5-flash:generateContent"
	gemVertex   = "/v1/projects/demo-proj/locations/us-central1/publishers/google/models/gemini-2.5-flash:generateContent"
	gemBody     = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
)

// gemPost posts gemBody to the fake's path with the given headers, name, value pairs, and decodes the answer.
func gemPost(t *testing.T, v *Vendor, path string, header ...string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+path, strings.NewReader(gemBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%d %v: %s", resp.StatusCode, err, b)
	}
	return resp.StatusCode, out
}

// gemText is the text of the first candidate's first part, its finish reason and the usage.
func gemText(t *testing.T, out map[string]any) (text, finish string, usage map[string]any) {
	t.Helper()
	var a struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata map[string]any `json:"usageMetadata"`
	}
	b, _ := json.Marshal(out)
	if err := json.Unmarshal(b, &a); err != nil || len(a.Candidates) != 1 || len(a.Candidates[0].Content.Parts) != 1 {
		t.Fatalf("not one candidate with one part: %s", b)
	}
	return a.Candidates[0].Content.Parts[0].Text, a.Candidates[0].FinishReason, a.UsageMetadata
}

// gemStatus is the error status of an error answer.
func gemStatus(out map[string]any) any {
	e, _ := out["error"].(map[string]any)
	return e["status"]
}

var gemDefaultUsage = map[string]any{"promptTokenCount": 12.0, "candidatesTokenCount": 5.0, "thoughtsTokenCount": 7.0, "totalTokenCount": 24.0}

func TestGeminiFakeAIStudio(t *testing.T) {
	v := Start(t)
	v.Key = "k-g"
	status, out := gemPost(t, v, gemAIStudio, "x-goog-api-key", "k-g")
	if status != 200 {
		t.Fatalf("status %d: %v", status, out)
	}
	text, finish, usage := gemText(t, out)
	if text != "hello" || finish != "STOP" || !reflect.DeepEqual(usage, gemDefaultUsage) {
		t.Errorf("answer %q %q %v", text, finish, usage)
	}
	if out["modelVersion"] != "gemini-2.5-flash" || !strings.HasPrefix(out["responseId"].(string), "fake-") {
		t.Errorf("modelVersion %v, responseId %v", out["modelVersion"], out["responseId"])
	}

	if status, out := gemPost(t, v, gemAIStudio+"?key=k-g"); status != 200 {
		t.Errorf("?key=k-g: %d %v", status, out)
	}
	status, out = gemPost(t, v, gemAIStudio)
	if status != 401 || gemStatus(out) != "UNAUTHENTICATED" {
		t.Errorf("no key: %d %v", status, out)
	}
	if status, out := gemPost(t, v, gemAIStudio, "x-goog-api-key", "k-other"); status != 401 {
		t.Errorf("a wrong key: %d %v", status, out)
	}
	reqs := v.Requests()
	if len(reqs) != 4 || reqs[0].Path != gemAIStudio || reqs[0].Pattern != "POST /v1beta/models/{call}" || reqs[1].Query != "key=k-g" {
		t.Errorf("requests: %+v", reqs)
	}
}

func TestGeminiFakeVertex(t *testing.T) {
	v := Start(t)
	v.Key = "k-g"
	status, out := gemPost(t, v, gemVertex, "Authorization", "Bearer k-g")
	if status != 200 {
		t.Fatalf("status %d: %v", status, out)
	}
	if text, finish, usage := gemText(t, out); text != "hello" || finish != "STOP" || !reflect.DeepEqual(usage, gemDefaultUsage) {
		t.Errorf("answer %q %q %v", text, finish, usage)
	}
	if out["modelVersion"] != "gemini-2.5-flash" {
		t.Errorf("modelVersion %v", out["modelVersion"])
	}
	// The default key check takes the bare key in any header.
	if status, out := gemPost(t, v, gemVertex, "x-goog-api-key", "k-g"); status != 200 {
		t.Errorf("x-goog-api-key on the vertex path: %d %v", status, out)
	}
	if status, out := gemPost(t, v, gemVertex); status != 401 || gemStatus(out) != "UNAUTHENTICATED" {
		t.Errorf("no key: %d %v", status, out)
	}
}

func TestGeminiFakeVerbs(t *testing.T) {
	v := Start(t)
	for _, path := range []string{
		"/v1beta/models/gemini-2.5-flash:countTokens",
		"/v1beta/models/gemini-2.5-flash",
		"/v1/projects/p/locations/r/publishers/google/models/gemini-2.5-flash:predict",
	} {
		if status, out := gemPost(t, v, path); status != 404 || gemStatus(out) != "NOT_FOUND" {
			t.Errorf("%s: %d %v", path, status, out)
		}
	}

	v.Script(Reply{Status: 429}, Reply{Status: 503})
	if status, out := gemPost(t, v, gemAIStudio); status != 429 || gemStatus(out) != "RESOURCE_EXHAUSTED" {
		t.Errorf("scripted 429: %d %v", status, out)
	}
	status, out := gemPost(t, v, gemAIStudio)
	if e, _ := out["error"].(map[string]any); status != 503 || e["status"] != "UNAVAILABLE" || e["code"] != 503.0 || e["message"] != "Service Unavailable" {
		t.Errorf("scripted 503: %d %v", status, out)
	}

	v.Script(Reply{Text: "x", FinishReason: "length", Usage: &Usage{Prompt: 30, Completion: 9, Reasoning: 4, Cached: 10}})
	status, out = gemPost(t, v, gemAIStudio)
	text, finish, usage := gemText(t, out)
	want := map[string]any{"promptTokenCount": 30.0, "cachedContentTokenCount": 10.0, "thoughtsTokenCount": 4.0,
		"candidatesTokenCount": 5.0, "totalTokenCount": 39.0}
	if status != 200 || text != "x" || finish != "MAX_TOKENS" || !reflect.DeepEqual(usage, want) {
		t.Errorf("scripted reply: %d %q %q %v", status, text, finish, usage)
	}

	v.Script(Reply{FinishReason: "content_filter"})
	_, out = gemPost(t, v, gemVertex)
	if _, finish, _ := gemText(t, out); finish != "SAFETY" {
		t.Errorf("content_filter: finish %q", finish)
	}
}
