// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
)

// bedrockStreamPath is the fake's ConverseStream path for anthropic.claude-x-v1:0, escaped as on the wire.
const bedrockStreamPath = "/model/anthropic.claude-x-v1%3A0/converse-stream"

// bedrockStreamEvent is one decoded frame: its event type and payload.
type bedrockStreamEvent struct {
	Type    string
	Payload string
}

// bedrockFrameCounter counts the bytes the decoder read of the current frame, as the adapter's frameReader does,
// so a body that ends inside a frame is told from one that ends between two frames: the decoder answers io.EOF
// for both when the cut falls between two parts of a frame.
type bedrockFrameCounter struct {
	r io.Reader
	n int
}

func (c *bedrockFrameCounter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// bedrockStreamDo sends a POST of body to the ConverseStream path, signed with secret unless it is "", and
// decodes the frames of a 200 answer with the eventstream decoder. A body that ends inside a frame fails the test.
func bedrockStreamDo(t *testing.T, v *Vendor, body, secret string) (*http.Response, []bedrockStreamEvent) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+bedrockStreamPath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.amazon.eventstream")
	if secret != "" {
		bedrockSign(t, req, secret, "", bedrockHash(body))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp, nil
	}
	var out []bedrockStreamEvent
	dec := eventstream.NewDecoder()
	in := &bedrockFrameCounter{r: resp.Body}
	for {
		in.n = 0
		msg, err := dec.Decode(in, nil)
		if errors.Is(err, io.EOF) && in.n == 0 {
			return resp, out
		}
		if err != nil {
			t.Fatalf("frame %d, after %d bytes of it: %v", len(out), in.n, err)
		}
		if mt := msg.Headers.Get(":message-type"); mt == nil || mt.String() != "event" ||
			msg.Headers.Get(":content-type").String() != "application/json" {
			t.Fatalf("frame %d headers %v", len(out), msg.Headers)
		}
		out = append(out, bedrockStreamEvent{msg.Headers.Get(":event-type").String(), string(msg.Payload)})
	}
}

// bedrockStreamTypes is the event types of events.
func bedrockStreamTypes(events []bedrockStreamEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Type
	}
	return out
}

func TestBedrockFakeStream(t *testing.T) {
	v := Start(t)
	v.Key = bedrockTestAKID + ":" + bedrockTestSecret

	resp, events := bedrockStreamDo(t, v, bedrockTestBody, bedrockTestSecret)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/vnd.amazon.eventstream" ||
		!strings.HasPrefix(resp.Header.Get("x-amzn-RequestId"), "fake-") {
		t.Fatalf("a signed request: %d %v", resp.StatusCode, resp.Header)
	}
	want := []string{"messageStart", "contentBlockDelta", "contentBlockStop", "messageStop", "metadata"}
	if got := bedrockStreamTypes(events); !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	var delta struct {
		ContentBlockIndex int `json:"contentBlockIndex"`
		Delta             struct {
			Text string `json:"text"`
		} `json:"delta"`
	}
	var stop struct {
		StopReason string `json:"stopReason"`
	}
	var meta struct {
		Usage struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
			TotalTokens  int `json:"totalTokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(events[1].Payload), &delta) != nil || delta.Delta.Text != "hello" || delta.ContentBlockIndex != 0 ||
		events[0].Payload != `{"role":"assistant"}` ||
		json.Unmarshal([]byte(events[3].Payload), &stop) != nil || stop.StopReason != "end_turn" ||
		json.Unmarshal([]byte(events[4].Payload), &meta) != nil || meta.Usage.InputTokens != 12 || meta.Usage.OutputTokens != 5 || meta.Usage.TotalTokens != 17 {
		t.Fatalf("events %+v", events)
	}
	last := v.Requests()[len(v.Requests())-1]
	if last.Path != "/model/anthropic.claude-x-v1:0/converse-stream" || last.Pattern != "POST /model/{id}/converse-stream" {
		t.Errorf("the log holds path %q, pattern %q", last.Path, last.Pattern)
	}

	// An unsigned or wrongly signed request gets 403.
	for name, secret := range map[string]string{"unsigned": "", "another secret": "another-secret"} {
		resp, _ := bedrockStreamDo(t, v, bedrockTestBody, secret)
		if resp.StatusCode != 403 || !strings.HasPrefix(resp.Header.Get("X-Amzn-ErrorType"), "InvalidSignatureException:") {
			t.Errorf("%s: %d %s, want 403 InvalidSignatureException", name, resp.StatusCode, resp.Header.Get("X-Amzn-ErrorType"))
		}
	}
	// So does a request signed for one body that sends another: the signature holds, the body hash does not.
	changed, _ := http.NewRequest("POST", v.URL+bedrockStreamPath, strings.NewReader(`{"messages":[{"role":"user","content":[{"text":"changed"}]}]}`))
	bedrockSign(t, changed, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	if resp, err := http.DefaultClient.Do(changed); err != nil {
		t.Fatal(err)
	} else {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 403 || !strings.HasPrefix(resp.Header.Get("X-Amzn-ErrorType"), "InvalidSignatureException:") {
			t.Errorf("a body changed after signing: %d %s, want 403 InvalidSignatureException", resp.StatusCode, resp.Header.Get("X-Amzn-ErrorType"))
		}
	}

	// BreakAfter ends the body after that many pieces, with no messageStop or metadata.
	v.Script(Reply{Text: "one two", Stream: &StreamReply{BreakAfter: 1}})
	_, events = bedrockStreamDo(t, v, bedrockTestBody, bedrockTestSecret)
	if got := bedrockStreamTypes(events); !slices.Equal(got, []string{"messageStart", "contentBlockDelta"}) ||
		!strings.Contains(events[1].Payload, `"text":"one"`) {
		t.Fatalf("BreakAfter 1: %+v", events)
	}

	// Pieces nil splits the text before each space; the reply's usage and finish reason are sent.
	v.Script(Reply{Text: "one two", FinishReason: "length", Usage: &Usage{Prompt: 30, Completion: 9, Cached: 10}})
	_, events = bedrockStreamDo(t, v, bedrockTestBody, bedrockTestSecret)
	if len(events) != 6 || !strings.Contains(events[1].Payload, `"text":"one"`) || !strings.Contains(events[2].Payload, `"text":" two"`) ||
		!strings.Contains(events[4].Payload, `"stopReason":"max_tokens"`) ||
		!strings.Contains(events[5].Payload, `"inputTokens":20`) || !strings.Contains(events[5].Payload, `"cacheReadInputTokens":10`) {
		t.Fatalf("a scripted reply: %+v", events)
	}

	// Cache writes are counted apart from inputTokens, as on converse.
	v.Script(Reply{Usage: &Usage{Prompt: 100, Completion: 9, Cached: 20, CacheWrite: 30, CacheWriteLong: 10}})
	_, events = bedrockStreamDo(t, v, bedrockTestBody, bedrockTestSecret)
	if meta := events[len(events)-1]; meta.Type != "metadata" || !strings.Contains(meta.Payload, `"inputTokens":40`) ||
		!strings.Contains(meta.Payload, `"cacheReadInputTokens":20`) || !strings.Contains(meta.Payload, `"cacheWriteInputTokens":40`) ||
		!strings.Contains(meta.Payload, `"totalTokens":109`) {
		t.Fatalf("cache writes: %+v", meta)
	}

	// Raw is the body as is; a scripted status is served in Bedrock's error shape.
	v.Script(Reply{Stream: &StreamReply{Raw: "not frames"}})
	req, _ := http.NewRequest("POST", v.URL+bedrockStreamPath, strings.NewReader(bedrockTestBody))
	bedrockSign(t, req, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	raw, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(raw.Body)
	raw.Body.Close()
	if raw.StatusCode != 200 || string(b) != "not frames" || raw.Header.Get("Content-Type") != "application/vnd.amazon.eventstream" {
		t.Errorf("Raw: %d %q", raw.StatusCode, b)
	}
	v.Script(Reply{Status: 429})
	if resp, _ := bedrockStreamDo(t, v, bedrockTestBody, bedrockTestSecret); resp.StatusCode != 429 ||
		!strings.HasPrefix(resp.Header.Get("X-Amzn-ErrorType"), "ThrottlingException:") {
		t.Errorf("Status 429: %d %s", resp.StatusCode, resp.Header.Get("X-Amzn-ErrorType"))
	}
}

// Hold stops the stream after the first piece until the test closes it, as on the OpenAI stream.
func TestBedrockFakeStreamHold(t *testing.T) {
	v := Start(t)
	hold := make(chan struct{})
	closed := false
	t.Cleanup(func() {
		if !closed {
			close(hold)
		}
	})
	v.Script(Reply{Text: "one two", Stream: &StreamReply{Hold: hold}})
	req, err := http.NewRequest("POST", v.URL+bedrockStreamPath, strings.NewReader(bedrockTestBody))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	got := make(chan string, 8)
	go func() {
		dec := eventstream.NewDecoder()
		for {
			msg, err := dec.Decode(resp.Body, nil)
			if err != nil {
				got <- "end"
				return
			}
			got <- msg.Headers.Get(":event-type").String() + " " + string(msg.Payload)
		}
	}()
	next := func(want string) {
		t.Helper()
		select {
		case e := <-got:
			if !strings.HasPrefix(e, want) {
				t.Fatalf("got %q, want %s", e, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s within 5 seconds", want)
		}
	}
	next("messageStart")
	next(`contentBlockDelta {"contentBlockIndex":0,"delta":{"text":"one"}}`)
	select {
	case e := <-got:
		t.Fatalf("got %q while the stream is held", e)
	case <-time.After(200 * time.Millisecond):
	}
	closed = true
	close(hold)
	next(`contentBlockDelta {"contentBlockIndex":0,"delta":{"text":" two"}}`)
	for _, want := range []string{"contentBlockStop", "messageStop", "metadata", "end"} {
		next(want)
	}
}
