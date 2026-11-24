// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

type streamChunk struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

// streamPost sends a streamed chat request for support.reply and returns the open response.
func streamPost(t *testing.T, srv *servertest.Server, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(core.HeaderOperation, "support.reply")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// streamNext reads one server-sent event and returns its data, or "EOF" when the body ends.
// It fails the test when no event comes within 5 seconds.
func streamNext(t *testing.T, rd *bufio.Reader) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		var data []string
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				got <- "EOF"
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if len(data) > 0 {
					got <- strings.Join(data, "\n")
					return
				}
				continue
			}
			if v, ok := strings.CutPrefix(line, "data:"); ok {
				data = append(data, strings.TrimPrefix(v, " "))
			}
		}
	}()
	select {
	case s := <-got:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no event within 5 seconds")
		return ""
	}
}

// TestStreamEndToEnd is acceptance step 8: chunks arrive as they are sent, and the row has the full usage.
func TestStreamEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	hold := make(chan struct{})
	released := false
	release := func() {
		if !released {
			released = true
			close(hold)
		}
	}
	t.Cleanup(release)
	fakeA.Script(fakevendor.Reply{Text: "one two three", Stream: &fakevendor.StreamReply{Hold: hold}})

	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"Say hi"}]}`)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if callID == "" || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderModel) != "small-1" ||
		resp.Header.Get(core.HeaderVariant) != "default" || resp.Header.Get(core.HeaderCost) != "" {
		t.Fatalf("headers = %v", resp.Header)
	}
	rd := bufio.NewReader(resp.Body)

	// The first piece arrives while fake-a still holds the rest: bobr passes each chunk on as it comes.
	var first streamChunk
	if err := json.Unmarshal([]byte(streamNext(t, rd)), &first); err != nil {
		t.Fatal(err)
	}
	if first.Object != "chat.completion.chunk" || first.Model != "small-1" || len(first.Choices) != 1 ||
		first.Choices[0].Delta.Role != "assistant" || first.Choices[0].Delta.Content != "one" {
		t.Fatalf("first chunk = %+v", first)
	}
	release()

	text, finish, total := "one", "", 0
	for {
		data := streamNext(t, rd)
		if data == "[DONE]" {
			break
		}
		if data == "EOF" {
			t.Fatal("the stream ended without [DONE]")
		}
		var c streamChunk
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("chunk %s: %v", data, err)
		}
		if c.ID != first.ID {
			t.Fatalf("chunk id %q, first was %q", c.ID, first.ID)
		}
		if len(c.Choices) == 0 {
			if c.Usage == nil || c.Usage.PromptTokens != 12 || c.Usage.CompletionTokens != 5 || c.Usage.TotalTokens != 17 {
				t.Fatalf("usage chunk = %s", data)
			}
			total++
			continue
		}
		text += c.Choices[0].Delta.Content
		if fr := c.Choices[0].FinishReason; fr != nil {
			finish = *fr
		}
	}
	if text != "one two three" || finish != "stop" || total != 1 {
		t.Fatalf("text %q, finish %q, %d usage chunks", text, finish, total)
	}

	// fake-a was asked for a stream with usage, with the operation's settings.
	var sent map[string]any
	if err := json.Unmarshal(fakeA.Requests()[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	opts, _ := sent["stream_options"].(map[string]any)
	if sent["stream"] != true || opts["include_usage"] != true || sent["max_tokens"] != float64(512) {
		t.Fatalf("vendor body = %s", fakeA.Requests()[0].Body)
	}

	// The row has the full usage.
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", "support.reply", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Calls) != 1 {
		t.Fatalf("calls = %+v", list.Calls)
	}
	row := list.Calls[0]
	if row.ID != callID || !row.Stream || row.Status != "ok" || row.Vendor != "fake-a" || row.FinishReason != "stop" ||
		row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 || row.CostSource != core.CostPriceTable || row.CostUSD <= 0 {
		t.Fatalf("row = %+v", row)
	}
}
