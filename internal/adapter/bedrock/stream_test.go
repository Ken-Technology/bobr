// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The stream_*.json golden files are event lists recorded from AWS's public docs for ConverseStream and the
// event-stream encoding, with invented text: each frame's headers and its JSON payload, with the padding field
// p AWS sends. The tests encode them with the eventstream encoder, so no binary file is checked in.

// streamFrame encodes one frame with string headers and payload.
func streamFrame(t *testing.T, headers map[string]string, payload []byte) []byte {
	t.Helper()
	var msg eventstream.Message
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		msg.Headers.Set(name, eventstream.StringValue(headers[name]))
	}
	msg.Payload = payload
	var out bytes.Buffer
	if err := eventstream.NewEncoder().Encode(&out, msg); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// eventFrame is an event frame of type typ with payload.
func eventFrame(t *testing.T, typ, payload string) []byte {
	t.Helper()
	return streamFrame(t, map[string]string{":message-type": "event", ":event-type": typ, ":content-type": "application/json"}, []byte(payload))
}

// exceptionFrame is an exception frame of type typ with message.
func exceptionFrame(t *testing.T, typ, message string) []byte {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"message": message})
	return streamFrame(t, map[string]string{":message-type": "exception", ":exception-type": typ, ":content-type": "application/json"}, payload)
}

// streamGolden reads testdata/stream_<name>.json and returns its frames encoded, one slice per frame, so a test
// can cut or damage one.
func streamGolden(t *testing.T, name string) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "stream_"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Frames []struct {
			Headers map[string]string `json:"headers"`
			Payload json.RawMessage   `json:"payload"`
		} `json:"frames"`
	}
	decodeStrict(t, raw, &g)
	out := make([][]byte, len(g.Frames))
	for i, f := range g.Frames {
		var payload []byte
		if len(f.Payload) > 0 {
			payload = bodyBytes(t, f.Payload)
		}
		out[i] = streamFrame(t, f.Headers, payload)
	}
	return out
}

// streamServe starts a test server that answers 200 with the event-stream content type, the header
// x-amzn-RequestId: req-1 and body, and records the request.
func streamServe(t *testing.T, body []byte) (*httptest.Server, *seen) {
	t.Helper()
	return serve(t, 200, map[string]string{"Content-Type": eventStreamType, "x-amzn-RequestId": "req-1"}, body)
}

// streamHi is a one-message request.
func streamHi() *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

// streamOpen opens a stream on body.
func streamOpen(t *testing.T, body []byte) core.Stream {
	t.Helper()
	srv, _ := streamServe(t, body)
	st, err := New(srv.Client()).ChatStream(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, streamHi())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// drain reads st to its end and returns the chunks and the error that ended it.
func drain(t *testing.T, st core.Stream) ([]core.Chunk, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out []core.Chunk
	for {
		c, err := st.Next(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, *c)
	}
}

// wantKind checks err is a *core.VendorError of kind with message.
func wantKind(t *testing.T, err error, kind core.ErrorKind, message string) {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != kind || message != "" && ve.Message != message {
		t.Fatalf("error %v, want %s %q", err, kind, message)
	}
}

// text is the chunk with one text part.
func text(s string) core.Chunk {
	return core.Chunk{Content: []core.ContentPart{{Type: core.PartText, Text: s}}}
}

// sameChunks compares got with want, ignoring ID, VendorModel and Usage.Raw, and checks every chunk carries the
// response id and the vendor model.
func sameChunks(t *testing.T, got, want []core.Chunk, id string) {
	t.Helper()
	plain := make([]core.Chunk, len(got))
	for i, c := range got {
		if c.ID != id || c.VendorModel != testModel {
			t.Errorf("chunk %d: ID %q, VendorModel %q", i, c.ID, c.VendorModel)
		}
		c.ID, c.VendorModel = "", ""
		if c.Usage != nil {
			u := *c.Usage
			u.Raw = nil
			c.Usage = &u
		}
		plain[i] = c
	}
	if !reflect.DeepEqual(plain, want) {
		g, _ := json.Marshal(plain)
		w, _ := json.Marshal(want)
		t.Fatalf("chunks\n got  %s\n want %s", g, w)
	}
}

func TestBedrockStreamRequest(t *testing.T) {
	const secret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	target := func(url string) core.Target {
		return core.Target{BaseURL: url, VendorModel: testModel, APIKey: `{"access_key_id":"AKIDEXAMPLE","secret_access_key":"` + secret + `"}`,
			VendorSpec: core.VendorSpec{Adapter: "bedrock", Auth: core.AuthSigV4, Region: "us-east-1"}}
	}
	req := streamHi()
	req.MaxTokens, req.Stop = 64, []string{"END"}

	chat, sc := serve(t, 200, nil, okBody)
	if _, err := New(chat.Client()).Chat(context.Background(), target(chat.URL), req); err != nil {
		t.Fatal(err)
	}
	srv, s := streamServe(t, bytes.Join(streamGolden(t, "text"), nil))
	st, err := New(srv.Client()).ChatStream(context.Background(), target(srv.URL), req)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if s.method != "POST" || s.uri != "/model/anthropic.claude-x-v1%3A0/converse-stream" {
		t.Errorf("the server got %s %s", s.method, s.uri)
	}
	if got := s.header.Get("Accept"); got != "application/vnd.amazon.eventstream" {
		t.Errorf("Accept = %q", got)
	}
	if !bytes.Equal(s.body, sc.body) {
		t.Errorf("body\n stream %s\n chat   %s", s.body, sc.body)
	}
	authz := s.header.Get("Authorization")
	if !strings.HasPrefix(authz, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") || !strings.Contains(authz, "/us-east-1/bedrock/aws4_request") ||
		strings.Contains(authz, secret) || !strings.Contains(authz, "SignedHeaders=accept;") {
		t.Errorf("Authorization = %q", authz)
	}
}

func TestBedrockStreamText(t *testing.T) {
	got, err := drain(t, streamOpen(t, bytes.Join(streamGolden(t, "text"), nil)))
	if err != io.EOF {
		t.Fatalf("the stream ended with %v, want io.EOF", err)
	}
	sameChunks(t, got, []core.Chunk{text("Hel"), text("lo"), {FinishReason: "stop"},
		{Usage: &core.Usage{InputTokens: 12, OutputTokens: 5, CacheReadTokens: 3, CacheWriteTokens: 2}}}, "req-1")
	if raw := got[3].Usage.Raw; !bytes.Contains(raw, []byte(`"inputTokens":12`)) {
		t.Errorf("Usage.Raw = %s", raw)
	}
}

// Usage.Raw never points into the payload buffer, which the next Decode reuses: encoding/json copies a
// RawMessage as it decodes it.
func TestBedrockStreamUsageRawOwnsItsBytes(t *testing.T) {
	payload := []byte(`{"usage":{"inputTokens":12,"outputTokens":5,"totalTokens":17},"metrics":{"latencyMs":10}}`)
	c, err := (&converseStream{}).event("metadata", payload)
	if err != nil || c == nil || c.Usage == nil {
		t.Fatalf("chunk %+v, %v", c, err)
	}
	want := string(c.Usage.Raw)
	for i := range payload {
		payload[i] = 'x'
	}
	if got := string(c.Usage.Raw); got != want || !strings.Contains(got, `"inputTokens":12`) {
		t.Fatalf("Usage.Raw = %s after the buffer was reused, want %s", got, want)
	}
}

func TestBedrockStreamToolCall(t *testing.T) {
	got, err := drain(t, streamOpen(t, bytes.Join(streamGolden(t, "tool_call"), nil)))
	if err != io.EOF {
		t.Fatalf("the stream ended with %v, want io.EOF", err)
	}
	sameChunks(t, got, []core.Chunk{
		text("Let me look."),
		{ToolCalls: []core.ToolCallDelta{{Index: 0, ID: "tooluse_kZJMlvQmRJ6eAyJE5GIl7Q", Name: "find_order"}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 0, Arguments: `{"order_id":`}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 0, Arguments: ` "A-1001"}`}}},
		{FinishReason: "tool_calls"},
		{Usage: &core.Usage{InputTokens: 340, OutputTokens: 61}},
	}, "req-1")
}

// The forced output tool bobr_json, which JSON output is sent as, comes back as the answer's text.
func TestBedrockStreamJSONTool(t *testing.T) {
	body := bytes.Join([][]byte{
		eventFrame(t, "messageStart", `{"role":"assistant"}`),
		eventFrame(t, "contentBlockStart", `{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"tooluse_1","name":"bobr_json"}}}`),
		eventFrame(t, "contentBlockDelta", `{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{\"ok\":"}}}`),
		eventFrame(t, "contentBlockDelta", `{"contentBlockIndex":0,"delta":{"toolUse":{"input":"true}"}}}`),
		eventFrame(t, "messageStop", `{"stopReason":"tool_use"}`),
	}, nil)
	got, err := drain(t, streamOpen(t, body))
	if err != io.EOF {
		t.Fatalf("the stream ended with %v, want io.EOF", err)
	}
	sameChunks(t, got, []core.Chunk{text(`{"ok":`), text("true}"), {FinishReason: "stop"}}, "req-1")
}

func TestBedrockStreamReasoning(t *testing.T) {
	got, err := drain(t, streamOpen(t, bytes.Join(streamGolden(t, "reasoning"), nil)))
	if err != io.EOF {
		t.Fatalf("the stream ended with %v, want io.EOF", err)
	}
	sameChunks(t, got, []core.Chunk{
		{Content: []core.ContentPart{{Type: core.PartThinking, Text: "The user greets me."}}},
		{Content: []core.ContentPart{{Type: core.PartThinking, Signature: "EqoBCkgIARABGAIiQHx0c2lnbmF0dXJl"}}},
		text("Hi there."),
		{FinishReason: "stop"},
		{Usage: &core.Usage{InputTokens: 20, OutputTokens: 48}},
	}, "req-1")
}

// With no x-amzn-RequestId the stream makes an id, as Chat does, and frames that end after messageStop end
// the stream with no usage chunk.
func TestBedrockStreamNoMetadata(t *testing.T) {
	frames := streamGolden(t, "text")
	srv, _ := serve(t, 200, map[string]string{"Content-Type": eventStreamType}, bytes.Join(frames[:5], nil))
	st, err := New(srv.Client()).ChatStream(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, streamHi())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := drain(t, st)
	if err != io.EOF || len(got) == 0 || !strings.HasPrefix(got[0].ID, "gen-") {
		t.Fatalf("%+v, %v", got, err)
	}
	sameChunks(t, got, []core.Chunk{text("Hel"), text("lo"), {FinishReason: "stop"}}, got[0].ID)
	// Every later Next is io.EOF too.
	if _, err := st.Next(context.Background()); err != io.EOF {
		t.Errorf("Next after the end: %v", err)
	}
}

func TestBedrockStreamEndedEarly(t *testing.T) {
	frames := streamGolden(t, "text")
	third := frames[2]
	for name, body := range map[string][]byte{
		"after one delta":          bytes.Join(frames[:2], nil),
		"inside a frame's prelude": append(bytes.Join(frames[:2], nil), third[:6]...),
		"inside a frame's payload": append(bytes.Join(frames[:2], nil), third[:len(third)-10]...),
		"inside a frame's CRC":     append(bytes.Join(frames[:2], nil), third[:len(third)-2]...),
		"after the last content":   bytes.Join(frames[:4], nil),
		// The decoder reads a payload cut short as io.EOF at the frame's CRC: the stream counts the frame's bytes.
		"inside metadata's headers after stop": append(bytes.Join(frames[:5], nil), frames[5][:20]...),
		"inside metadata's payload after stop": append(bytes.Join(frames[:5], nil), frames[5][:len(frames[5])-10]...),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := drain(t, streamOpen(t, body))
			wantKind(t, err, core.ErrServer, "the answer ended early")
			if len(got) == 0 || !reflect.DeepEqual(got[0].Content, text("Hel").Content) {
				t.Fatalf("chunks %+v", got)
			}
		})
	}
}

func TestBedrockStreamBadCRC(t *testing.T) {
	damaged := "the vendor sent a damaged event-stream frame"
	flip := func(at func(frame []byte) int) []byte {
		frames := streamGolden(t, "text")
		f := frames[2] // the second delta: the first chunk comes before it
		f[at(f)] ^= 0x01
		return bytes.Join(frames, nil)
	}
	// A prelude of length 0 with a good CRC: the decoder refuses the length.
	zero := make([]byte, 12)
	binary.BigEndian.PutUint32(zero[8:], crc32.ChecksumIEEE(zero[:8]))
	for name, body := range map[string][]byte{
		"message CRC": flip(func(f []byte) int { return len(f) - 2 }),
		"prelude CRC": flip(func(f []byte) int { return 9 }),
		"payload":     flip(func(f []byte) int { return len(f) - 8 }),
		"length 0":    append(bytes.Join(streamGolden(t, "text")[:2], nil), zero...),
	} {
		t.Run(name, func(t *testing.T) {
			st := streamOpen(t, body)
			got, err := drain(t, st)
			wantKind(t, err, core.ErrServer, damaged)
			sameChunks(t, got, []core.Chunk{text("Hel")}, "req-1")
			// The stream stays ended.
			if _, again := st.Next(context.Background()); again != err {
				t.Errorf("Next after the error: %v", again)
			}
		})
	}

	// A frame over maxFrame is refused before it is read whole.
	defer func(n int) { maxFrame = n }(maxFrame)
	maxFrame = 300 // each golden frame is under 200 bytes
	big := eventFrame(t, "contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"`+strings.Repeat("a", 400)+`"}}`)
	_, err := drain(t, streamOpen(t, append(bytes.Join(streamGolden(t, "text")[:2], nil), big...)))
	wantKind(t, err, core.ErrServer, damaged)
}

func TestBedrockStreamNotJSON(t *testing.T) {
	start := eventFrame(t, "messageStart", `{"role":"assistant"}`)
	_, err := drain(t, streamOpen(t, append(start, eventFrame(t, "contentBlockDelta", "not json")...)))
	wantKind(t, err, core.ErrBadOutput, "the vendor sent an event that is not JSON")
	_, err = drain(t, streamOpen(t, append(start, eventFrame(t, "contentBlockDelta", `{"contentBlockIndex":"zero"}`)...)))
	wantKind(t, err, core.ErrBadOutput, "the vendor sent an event bobr cannot read")
	// An event type bobr does not know is skipped, whatever its payload.
	body := bytes.Join([][]byte{start, eventFrame(t, "citationDelta", "not json"), streamGolden(t, "text")[1]}, nil)
	got, err := drain(t, streamOpen(t, body))
	wantKind(t, err, core.ErrServer, "the answer ended early")
	sameChunks(t, got, []core.Chunk{text("Hel")}, "req-1")
}

func TestBedrockStreamExceptions(t *testing.T) {
	head := bytes.Join(streamGolden(t, "text")[:2], nil)
	for _, tc := range []struct {
		name    string
		body    []byte
		kind    core.ErrorKind
		message string
	}{
		{"throttlingException", bytes.Join(streamGolden(t, "throttling"), nil), core.ErrRateLimit,
			"throttlingException: Too many requests, please wait before trying again."},
		{"serviceUnavailableException", append(head, exceptionFrame(t, "serviceUnavailableException", "Service unavailable.")...), core.ErrServer,
			"serviceUnavailableException: Service unavailable."},
		{"internalServerException", append(head, exceptionFrame(t, "internalServerException", "")...), core.ErrServer, "internalServerException"},
		{"modelStreamErrorException", append(head, exceptionFrame(t, "modelStreamErrorException", "The model failed.")...), core.ErrServer,
			"modelStreamErrorException: The model failed."},
		{"validationException too long", append(head, exceptionFrame(t, "validationException", "Input is too long for requested model.")...),
			core.ErrContextLength, "validationException: Input is too long for requested model."},
		{"validationException", append(head, exceptionFrame(t, "validationException", "Malformed input request.")...), core.ErrBadRequest,
			"validationException: Malformed input request."},
		{"an exception bobr does not know", append(head, exceptionFrame(t, "newException", "x")...), core.ErrServer, "newException: x"},
		{"error frame", bytes.Join(streamGolden(t, "error"), nil), core.ErrServer,
			"InternalFailure: The request processing has failed because of an unknown error."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := drain(t, streamOpen(t, tc.body))
			wantKind(t, err, tc.kind, tc.message)
			sameChunks(t, got, []core.Chunk{text("Hel")}, "req-1")
		})
	}
}

// An answer that is not a stream fails before the first frame, by Chat's error table.
func TestBedrockStreamErrors(t *testing.T) {
	for name, raw := range golden(t, "error_") {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status     int               `json:"status"`
				Headers    map[string]string `json:"headers"`
				Body       json.RawMessage   `json:"body"`
				Kind       core.ErrorKind    `json:"kind"`
				RetryAfter *float64          `json:"retry_after_seconds"`
			}
			decodeStrict(t, raw, &g)
			srv, _ := serve(t, g.Status, g.Headers, bodyBytes(t, g.Body))
			st, err := New(srv.Client()).ChatStream(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, streamHi())
			var ve *core.VendorError
			if st != nil || !errors.As(err, &ve) || ve.Kind != g.Kind || ve.HTTPStatus != g.Status {
				t.Fatalf("ChatStream = %v, %v; want %s with status %d", st, err, g.Kind, g.Status)
			}
		})
	}
	srv, _ := serve(t, 200, map[string]string{"Content-Type": "application/json"}, okBody)
	st, err := New(srv.Client()).ChatStream(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, streamHi())
	if st != nil {
		t.Fatal("a stream for a JSON answer")
	}
	wantKind(t, err, core.ErrBadOutput, "the vendor did not answer with an event stream")
}

func TestBedrockStreamContextEnds(t *testing.T) {
	frames := streamGolden(t, "text")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", eventStreamType)
		_, _ = w.Write(bytes.Join(frames[:2], nil))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done() // hold until the client goes
	}))
	t.Cleanup(srv.Close)
	open := func(ctx context.Context) core.Stream {
		st, err := New(srv.Client()).ChatStream(ctx, core.Target{BaseURL: srv.URL, VendorModel: testModel}, streamHi())
		if err != nil {
			t.Fatal(err)
		}
		if c, err := st.Next(context.Background()); err != nil || c.Content[0].Text != "Hel" {
			t.Fatalf("first chunk %+v, %v", c, err)
		}
		return st
	}

	// The Next context ends a read in progress.
	st := open(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() { _, err := st.Next(ctx); done <- err }()
	select {
	case err := <-done:
		wantKind(t, err, core.ErrCanceled, "")
	case <-time.After(5 * time.Second):
		t.Fatal("Next did not end with its context")
	}
	if st.Close() != nil || st.Close() != nil {
		t.Error("Close twice failed")
	}

	// So does the request's own context, with the Next context still live.
	reqCtx, reqCancel := context.WithCancel(context.Background())
	st = open(reqCtx)
	defer st.Close()
	time.AfterFunc(50*time.Millisecond, reqCancel)
	go func() { _, err := st.Next(context.Background()); done <- err }()
	select {
	case err := <-done:
		wantKind(t, err, core.ErrCanceled, "")
	case <-time.After(5 * time.Second):
		t.Fatal("Next did not end with the request's context")
	}
}
