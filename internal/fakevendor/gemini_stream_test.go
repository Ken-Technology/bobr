// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// gemRaw posts body to the fake's path with the given headers, name, value pairs, and returns the status, the
// Content-Type and the body as sent.
func gemRaw(t *testing.T, v *Vendor, path, body string, header ...string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+path, strings.NewReader(body))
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
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
}

// gemEvent is the part of a stream event the tests read.
type gemEvent struct {
	Candidates []struct {
		Content struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata map[string]any `json:"usageMetadata"`
	ModelVersion  string         `json:"modelVersion"`
	ResponseID    string         `json:"responseId"`
}

// gemEvents splits a stream body into its events, which must each be one data line ending with \r\n\r\n.
func gemEvents(t *testing.T, body string) []gemEvent {
	t.Helper()
	if !strings.HasSuffix(body, "\r\n\r\n") {
		t.Fatalf("the body does not end with \\r\\n\\r\\n: %q", body)
	}
	var out []gemEvent
	for _, raw := range strings.Split(strings.TrimSuffix(body, "\r\n\r\n"), "\r\n\r\n") {
		data, ok := strings.CutPrefix(raw, "data: ")
		if !ok || strings.ContainsAny(data, "\r\n") {
			t.Fatalf("event %q is not one data line", raw)
		}
		var e gemEvent
		if err := json.Unmarshal([]byte(data), &e); err != nil || len(e.Candidates) != 1 || len(e.Candidates[0].Content.Parts) != 1 {
			t.Fatalf("event %q: %v", data, err)
		}
		out = append(out, e)
	}
	return out
}

const gemStreamPath = "/v1beta/models/gemini-2.5-flash:streamGenerateContent"

func TestGeminiFakeStream(t *testing.T) {
	v := Start(t)
	v.Key = "k"
	status, ct, body := gemRaw(t, v, gemStreamPath+"?alt=sse&key=k", gemBody)
	if status != 200 || ct != "text/event-stream" {
		t.Fatalf("status %d, Content-Type %q: %s", status, ct, body)
	}
	events := gemEvents(t, body)
	if len(events) != 1 {
		t.Fatalf("%d events, want 1", len(events))
	}
	e := events[0]
	c := e.Candidates[0]
	if c.Content.Parts[0].Text != "hello" || c.Content.Role != "model" || c.FinishReason != "STOP" || !reflect.DeepEqual(e.UsageMetadata, gemDefaultUsage) {
		t.Errorf("event = %+v", e)
	}
	if e.ModelVersion != "gemini-2.5-flash" || !strings.HasPrefix(e.ResponseID, "fake-") {
		t.Errorf("modelVersion %q, responseId %q", e.ModelVersion, e.ResponseID)
	}
	if reqs := v.Requests(); reqs[0].Path != gemStreamPath || reqs[0].Query != "alt=sse&key=k" {
		t.Errorf("request %s?%s", reqs[0].Path, reqs[0].Query)
	}

	// One event per piece, one responseId for all; only the last has the finish reason and the usage.
	v.Script(Reply{Text: "one two three", FinishReason: "length", Usage: &Usage{Prompt: 30, Completion: 9, Reasoning: 4}})
	_, _, body = gemRaw(t, v, gemStreamPath+"?alt=sse", gemBody, "x-goog-api-key", "k")
	events = gemEvents(t, body)
	var texts []string
	for i, e := range events {
		texts = append(texts, e.Candidates[0].Content.Parts[0].Text)
		last := i == len(events)-1
		if e.ResponseID != events[0].ResponseID || (e.Candidates[0].FinishReason != "") == !last || (e.UsageMetadata != nil) == !last {
			t.Errorf("event %d = %+v", i, e)
		}
	}
	want := map[string]any{"promptTokenCount": 30.0, "cachedContentTokenCount": 0.0, "thoughtsTokenCount": 4.0,
		"candidatesTokenCount": 5.0, "totalTokenCount": 39.0}
	if !reflect.DeepEqual(texts, []string{"one", " two", " three"}) || events[2].Candidates[0].FinishReason != "MAX_TOKENS" ||
		!reflect.DeepEqual(events[2].UsageMetadata, want) {
		t.Errorf("texts %q, last event %+v", texts, events[2])
	}

	// BreakAfter ends the body after that many pieces, with no finish event.
	v.Script(Reply{Text: "one two", Stream: &StreamReply{BreakAfter: 1}})
	_, _, body = gemRaw(t, v, gemStreamPath+"?alt=sse&key=k", gemBody)
	events = gemEvents(t, body)
	if len(events) != 1 || events[0].Candidates[0].Content.Parts[0].Text != "one" || events[0].Candidates[0].FinishReason != "" || events[0].UsageMetadata != nil {
		t.Errorf("BreakAfter 1: %q", body)
	}

	// Pieces, then Raw as the body, then a scripted error in Google's shape.
	v.Script(Reply{Stream: &StreamReply{Pieces: []string{"a", "b"}}}, Reply{Stream: &StreamReply{Raw: "data: {}\n\n"}}, Reply{Status: 429})
	_, _, body = gemRaw(t, v, gemStreamPath+"?key=k", gemBody)
	if events = gemEvents(t, body); len(events) != 2 || events[1].Candidates[0].Content.Parts[0].Text != "b" {
		t.Errorf("Pieces: %q", body)
	}
	if status, ct, body := gemRaw(t, v, gemStreamPath+"?key=k", gemBody); status != 200 || ct != "text/event-stream" || body != "data: {}\n\n" {
		t.Errorf("Raw: %d %q %q", status, ct, body)
	}
	if status, _, body := gemRaw(t, v, gemStreamPath+"?key=k", gemBody); status != 429 || !strings.Contains(body, `"RESOURCE_EXHAUSTED"`) {
		t.Errorf("scripted 429: %d %s", status, body)
	}
	if status, _, body := gemRaw(t, v, gemStreamPath, gemBody); status != 401 || !strings.Contains(body, `"UNAUTHENTICATED"`) {
		t.Errorf("no key: %d %s", status, body)
	}
}

// Hold stops the stream after the first piece and before the finish reason, even when that piece is the whole
// reply: the finish and the usage come after the hold, in an event of their own.
func TestGeminiFakeStreamHold(t *testing.T) {
	v := Start(t)
	v.Key = "k"
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	v.Script(Reply{Stream: &StreamReply{Hold: hold}})
	req, err := http.NewRequest("POST", v.URL+gemStreamPath+"?alt=sse&key=k", strings.NewReader(gemBody))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	// event reads one event's data line and the blank line after it.
	event := func() gemEvent {
		t.Helper()
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("reading an event: %v", err)
		}
		if blank, err := br.ReadString('\n'); err != nil || blank != "\r\n" {
			t.Fatalf("after the event: %q, %v", blank, err)
		}
		var e gemEvent
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(line, "data: "), "\r\n")), &e); err != nil || len(e.Candidates) != 1 {
			t.Fatalf("event %q: %v", line, err)
		}
		return e
	}
	first := event() // read while the fake holds
	release()
	if c := first.Candidates[0]; len(c.Content.Parts) != 1 || c.Content.Parts[0].Text != "hello" || c.FinishReason != "" || first.UsageMetadata != nil {
		t.Errorf("event before the hold ends = %+v", first)
	}
	last := event()
	if c := last.Candidates[0]; len(c.Content.Parts) != 0 || c.FinishReason != "STOP" || !reflect.DeepEqual(last.UsageMetadata, gemDefaultUsage) ||
		last.ResponseID != first.ResponseID {
		t.Errorf("event after the hold = %+v", last)
	}
	if rest, _ := io.ReadAll(br); len(rest) != 0 {
		t.Errorf("after the finish event: %q", rest)
	}
}

// gemVectors decodes an embedContent answer (one) or a batchEmbedContents answer.
func gemVectors(t *testing.T, body string, one bool) [][]float32 {
	t.Helper()
	var a struct {
		Embedding struct {
			Values []float32 `json:"values"`
		} `json:"embedding"`
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if one {
		return [][]float32{a.Embedding.Values}
	}
	var out [][]float32
	for _, e := range a.Embeddings {
		out = append(out, e.Values)
	}
	return out
}

func TestGeminiFakeEmbed(t *testing.T) {
	v := Start(t)
	v.Key = "k"
	status, _, body := gemRaw(t, v, "/v1beta/models/gemini-embedding-001:embedContent?key=k", `{"content":{"parts":[{"text":"a"}]}}`)
	// Element j of input i is (i+1)/(j+2).
	vec := func(i, dims int) []float32 {
		v := make([]float32, dims)
		for j := range v {
			v[j] = float32(i+1) / float32(j+2)
		}
		return v
	}
	if got := gemVectors(t, body, true); status != 200 || !reflect.DeepEqual(got, [][]float32{vec(0, 4)}) {
		t.Errorf("embedContent: %d %v", status, got)
	}
	if strings.Contains(body, "usageMetadata") {
		t.Errorf("embedContent reports usage: %s", body)
	}

	batch := `{"requests":[` +
		`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"a"}]},"outputDimensionality":2},` +
		`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"b"}]},"outputDimensionality":2},` +
		`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"c"}]},"outputDimensionality":2}]}`
	status, _, body = gemRaw(t, v, "/v1beta/models/gemini-embedding-001:batchEmbedContents", batch, "x-goog-api-key", "k")
	want := [][]float32{vec(0, 2), vec(1, 2), vec(2, 2)}
	if got := gemVectors(t, body, false); status != 200 || !reflect.DeepEqual(got, want) {
		t.Errorf("batchEmbedContents: %d %v, want %v", status, got, want)
	}

	if status, _, body := gemRaw(t, v, "/v1beta/models/gemini-embedding-001:batchEmbedContents?key=other", batch); status != 401 || !strings.Contains(body, `"UNAUTHENTICATED"`) {
		t.Errorf("a wrong key: %d %s", status, body)
	}
}

func TestGeminiFakeVertexForms(t *testing.T) {
	v := Start(t)
	v.Key = "k-g"
	const prefix = "/v1/projects/demo-proj/locations/us-central1/publishers/google/models/"
	status, ct, body := gemRaw(t, v, prefix+"gemini-2.5-flash:streamGenerateContent?alt=sse", gemBody, "Authorization", "Bearer k-g")
	if events := gemEvents(t, body); status != 200 || ct != "text/event-stream" || len(events) != 1 || events[0].Candidates[0].FinishReason != "STOP" {
		t.Errorf("stream: %d %q %q", status, ct, body)
	}
	status, _, body = gemRaw(t, v, prefix+"gemini-embedding-001:embedContent", `{"content":{"parts":[{"text":"a"}]}}`, "Authorization", "Bearer k-g")
	if got := gemVectors(t, body, true); status != 200 || len(got[0]) != 4 {
		t.Errorf("embedContent: %d %s", status, body)
	}
	status, _, body = gemRaw(t, v, prefix+"gemini-embedding-001:batchEmbedContents",
		`{"requests":[{"content":{"parts":[{"text":"a"}]}},{"content":{"parts":[{"text":"b"}]}}]}`, "Authorization", "Bearer k-g")
	if got := gemVectors(t, body, false); status != 200 || len(got) != 2 || len(got[1]) != 4 {
		t.Errorf("batchEmbedContents: %d %s", status, body)
	}
	// The Vertex form takes the key in a header only.
	if status, _, _ := gemRaw(t, v, prefix+"gemini-embedding-001:embedContent?key=k-g", `{}`); status != 401 {
		t.Errorf("a key in the query on the vertex form: %d", status)
	}
}
