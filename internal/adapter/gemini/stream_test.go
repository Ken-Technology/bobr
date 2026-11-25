// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The stream goldens in testdata (stream_<name>.sse) are streamGenerateContent?alt=sse bodies in the shape of
// Google's public reference (https://ai.google.dev/api/generate-content#method:-models.streamgeneratecontent):
// each event one GenerateContentResponse, events ending with \r\n\r\n. The text in them is invented.

// sseServer is an httptest server that records each request and answers status with contentType and body. With
// hold set, it writes body, flushes, and waits until hold is closed or the client goes.
type sseServer struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []sent
}

func newSSE(t *testing.T, status int, contentType string, headers map[string]string, body []byte, hold <-chan struct{}) *sseServer {
	t.Helper()
	s := &sseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		b, _ := io.ReadAll(hr.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, sent{Method: hr.Method, Path: hr.URL.Path, RawPath: hr.URL.EscapedPath(), Query: hr.URL.RawQuery,
			Header: hr.Header.Clone(), Body: b})
		s.mu.Unlock()
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write(body)
		_ = http.NewResponseController(w).Flush()
		if hold != nil {
			select {
			case <-hold:
			case <-hr.Context().Done():
			}
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *sseServer) got() []sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sent(nil), s.reqs...)
}

// streamOf serves body as an event stream and returns the opened stream.
func streamOf(t *testing.T, body string) core.Stream {
	t.Helper()
	srv := newSSE(t, 200, "text/event-stream", nil, []byte(body), nil)
	st, err := New(http.DefaultClient).ChatStream(context.Background(), goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL), hi())
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// readAll reads a stream to its end: the chunks, then the error that ended it (nil for io.EOF).
func readAll(t *testing.T, st core.Stream) ([]*core.Chunk, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out []*core.Chunk
	for range 100 {
		c, err := st.Next(ctx)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
	t.Fatal("the stream never ended")
	return nil, nil
}

func golden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// wantKind fails unless err is a *core.VendorError of kind, and returns it.
func wantKind(t *testing.T, err error, kind core.ErrorKind) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != kind {
		t.Fatalf("error = %v, want %s", err, kind)
	}
	return ve
}

// texts is the text of each chunk's text parts.
func texts(chunks []*core.Chunk) []string {
	var out []string
	for _, c := range chunks {
		var b strings.Builder
		for _, p := range c.Content {
			if p.Type == core.PartText {
				b.WriteString(p.Text)
			}
		}
		out = append(out, b.String())
	}
	return out
}

func TestGeminiStreamRequest(t *testing.T) {
	req := &core.Request{System: []core.ContentPart{{Type: core.PartText, Text: "be brief"}}, MaxTokens: 100,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "weather?"}}}},
		Tools:    []core.Tool{{Name: "get_weather", Schema: json.RawMessage(`{"type":"object"}`)}}, Stream: true}

	// The body Chat sends for the same request.
	plain := newRecorder(t, 200, nil, []byte(okAnswer))
	if _, err := chat(t, goldenTarget{VendorModel: "gemini-2.5-flash"}.target(plain.URL), req); err != nil {
		t.Fatal(err)
	}
	want := plain.got()[0].Body

	srv := newSSE(t, 200, "text/event-stream", nil, []byte(golden(t, "stream_text.sse")), nil)
	tg := goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL)
	tg.VendorSpec.Query = map[string]string{"zeta": "1", "alt": "json"} // the stream's alt wins
	tg.Headers = map[string]string{"X-Team": "search"}
	st, err := New(http.DefaultClient).ChatStream(context.Background(), tg, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readAll(t, st); err != nil {
		t.Fatal(err)
	}
	r := srv.got()[0]
	if r.Method != http.MethodPost || r.Path != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" || r.Query != "alt=sse&zeta=1" {
		t.Errorf("request %s %s?%s", r.Method, r.Path, r.Query)
	}
	if r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("x-goog-api-key") != "k" ||
		r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Team") != "search" {
		t.Errorf("headers: %v", r.Header)
	}
	if !bytes.Equal(r.Body, want) {
		t.Errorf("body:\n got  %s\n want %s", r.Body, want)
	}
	if len(tg.Headers) != 1 || len(tg.VendorSpec.Query) != 2 || tg.VendorSpec.Query["alt"] != "json" {
		t.Errorf("ChatStream changed the target's maps: %v %v", tg.Headers, tg.VendorSpec.Query)
	}

	// Vertex, signed through auth.Apply after every header is set.
	registerTestSigners()
	srv = newSSE(t, 200, "text/event-stream", nil, []byte(golden(t, "stream_text.sse")), nil)
	tg = goldenTarget{VendorModel: "gemini-2.5-flash", Platform: "vertex", Region: "us-central1", Project: "p1"}.target(srv.URL)
	tg.APIKey = `{"type":"service_account","project_id":"p1"}`
	tg.VendorSpec.Auth = "test_sign"
	st, err = New(http.DefaultClient).ChatStream(context.Background(), tg, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readAll(t, st); err != nil {
		t.Fatal(err)
	}
	r = srv.got()[0]
	if r.Path != "/v1/projects/p1/locations/us-central1/publishers/google/models/gemini-2.5-flash:streamGenerateContent" || r.Query != "alt=sse" {
		t.Errorf("vertex request %s?%s", r.Path, r.Query)
	}
	if r.Header.Get("Authorization") != "Bearer signed" || r.Header.Get("x-goog-api-key") != "" || r.Header.Get("Accept") != "text/event-stream" {
		t.Errorf("vertex headers: %v", r.Header)
	}
	signMu.Lock()
	saw := signSaw
	signMu.Unlock()
	if saw.Get("Accept") != "text/event-stream" || saw.Get("Authorization") != "" {
		t.Errorf("the signer saw %v", saw)
	}
	if !bytes.Equal(r.Body, want) {
		t.Errorf("vertex body:\n got  %s\n want %s", r.Body, want)
	}
}

func TestGeminiStreamText(t *testing.T) {
	chunks, err := readAll(t, streamOf(t, golden(t, "stream_text.sse")))
	if err != nil {
		t.Fatal(err)
	}
	if got := texts(chunks); !reflect.DeepEqual(got, []string{"The fox", " jumps over", " the fence."}) {
		t.Fatalf("texts = %q", got)
	}
	if c := chunks[0]; c.ID != "stream-text-1" || c.VendorModel != "gemini-2.5-flash" || c.FinishReason != "" {
		t.Errorf("first chunk = %+v", c)
	}
	if chunks[1].FinishReason != "" || chunks[2].FinishReason != "stop" {
		t.Errorf("finish reasons %q, %q", chunks[1].FinishReason, chunks[2].FinishReason)
	}
	// The usage comes once, on the last chunk: the earlier events' usage is replaced, not sent.
	if chunks[0].Usage != nil || chunks[1].Usage != nil || chunks[2].Usage == nil {
		t.Fatalf("usage on chunks: %v, %v, %v", chunks[0].Usage, chunks[1].Usage, chunks[2].Usage)
	}
	u := *chunks[2].Usage
	if len(u.Raw) == 0 {
		t.Error("the last usage has no Raw")
	}
	u.Raw = nil
	want := core.Usage{InputTokens: 30, CacheReadTokens: 10, ReasoningTokens: 3, OutputTokens: 7, AudioInputTokens: 4, ImageInputTokens: 6}
	if !reflect.DeepEqual(u, want) {
		t.Errorf("last usage = %+v, want %+v", u, want)
	}
}

// Gemini puts usage on many events, and its input count drops when the cached count first appears; the
// pipeline keeps the highest of each count it is sent. So the stream sends one usage, the last the vendor sent:
// on the chunk that ends the answer, or alone just before whatever else ends the stream.
func TestGeminiStreamUsageOnce(t *testing.T) {
	events := strings.Split(golden(t, "stream_text.sse"), "\r\n\r\n")
	ev := func(i int) string { return events[i] + "\r\n\r\n" }
	usageOnly := `data: {"usageMetadata":{"promptTokenCount":40,"cachedContentTokenCount":10,"candidatesTokenCount":9},"responseId":"stream-text-1"}` + "\r\n\r\n"
	noUsage := func(i int) string { // event i without its usageMetadata
		return strings.Replace(ev(i), events[i][strings.Index(events[i], `"usageMetadata"`):strings.Index(events[i], `"modelVersion"`)], "", 1)
	}
	for _, c := range []struct {
		name  string
		body  string
		input int64 // the one usage sent
		cache int64
		kind  core.ErrorKind // "" for io.EOF
	}{
		{"finish", golden(t, "stream_text.sse"), 30, 10, ""},
		{"usage after the finish", noUsage(0) + noUsage(1) + noUsage(2) + usageOnly, 30, 10, ""},
		{"[DONE] before a finish", ev(0) + ev(1) + "data: [DONE]\r\n\r\n", 40, 0, ""},
		{"ended early", ev(0) + ev(1), 40, 0, core.ErrServer},
		{"error event", ev(0) + ev(1) + `data: {"error":{"code":503,"status":"UNAVAILABLE"}}` + "\r\n\r\n", 40, 0, core.ErrServer},
		{"event not JSON", ev(0) + "data: {\r\n\r\n", 40, 0, core.ErrBadOutput},
		{"event too large", ev(0) + "data: " + strings.Repeat("x", maxEvent+1) + "\r\n\r\n", 40, 0, core.ErrBadOutput},
	} {
		t.Run(c.name, func(t *testing.T) {
			chunks, err := readAll(t, streamOf(t, c.body))
			if c.kind == "" && err != nil {
				t.Fatal(err)
			}
			if c.kind != "" {
				wantKind(t, err, c.kind)
			}
			var got []core.Usage
			for _, ch := range chunks {
				if ch.Usage != nil {
					got = append(got, *ch.Usage)
				}
			}
			if len(got) != 1 || got[0].InputTokens != c.input || got[0].CacheReadTokens != c.cache {
				t.Fatalf("usages sent = %+v, want one with input %d and cache read %d", got, c.input, c.cache)
			}
			if last := chunks[len(chunks)-1]; last.Usage == nil || last.ID != "stream-text-1" {
				t.Errorf("the usage is not on the last chunk: %+v", last)
			}
		})
	}
}

func TestGeminiStreamThoughtAndCall(t *testing.T) {
	chunks, err := readAll(t, streamOf(t, golden(t, "stream_thought_call.sse")))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 {
		t.Fatalf("%d chunks, want 2", len(chunks))
	}
	want := []core.ContentPart{{Type: core.PartThinking,
		Text: "**Checking the forecast**\n\nThe user asks for the weather, so I call the tool.", Signature: "CiQBsig-thought"}}
	if !reflect.DeepEqual(chunks[0].Content, want) || len(chunks[0].ToolCalls) != 0 {
		t.Errorf("first chunk = %+v", chunks[0])
	}
	c := chunks[1]
	if len(c.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", c.ToolCalls)
	}
	d := c.ToolCalls[0]
	if d.Index != 0 || d.ID != "call_0" || d.Name != "get_weather" || !sameJSON(t, []byte(d.Arguments), []byte(`{"city":"Lisbon","unit":"celsius"}`)) {
		t.Errorf("tool call = %+v", d)
	}
	// The call's signature goes after the chunk's content, as Chat puts it.
	if !reflect.DeepEqual(c.Content, []core.ContentPart{{Type: core.PartThinking, Signature: "CiQBsig-call"}}) {
		t.Errorf("content = %+v", c.Content)
	}
	if c.FinishReason != "tool_calls" || c.Usage == nil || c.Usage.ReasoningTokens != 31 || c.Usage.OutputTokens != 9 {
		t.Errorf("finish %q usage %+v", c.FinishReason, c.Usage)
	}

	// Calls in two events count across the stream; a call's own id is kept; a call with no args is {}.
	chunks, err = readAll(t, streamOf(t,
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"a\",\"args\":{\"x\":1}}}]}}]}\r\n\r\n"+
			"data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"id\":\"fc-7\",\"name\":\"b\"}},{\"functionCall\":{\"name\":\"c\"}}]},\"finishReason\":\"STOP\"}]}\r\n\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got []core.ToolCallDelta
	for _, c := range chunks {
		got = append(got, c.ToolCalls...)
	}
	wantCalls := []core.ToolCallDelta{{Index: 0, ID: "call_0", Name: "a", Arguments: `{"x":1}`}, {Index: 1, ID: "fc-7", Name: "b", Arguments: "{}"},
		{Index: 2, ID: "call_2", Name: "c", Arguments: "{}"}}
	if !reflect.DeepEqual(got, wantCalls) || chunks[len(chunks)-1].FinishReason != "tool_calls" {
		t.Errorf("calls = %+v, finish %q", got, chunks[len(chunks)-1].FinishReason)
	}
	// No responseId and no modelVersion: one generated id for the whole stream, and the target's model.
	if !strings.HasPrefix(chunks[0].ID, "gen-") || chunks[1].ID != chunks[0].ID || chunks[0].VendorModel != "gemini-2.5-flash" {
		t.Errorf("ids %q %q, model %q", chunks[0].ID, chunks[1].ID, chunks[0].VendorModel)
	}
}

func TestGeminiStreamCRLF(t *testing.T) {
	crlf := golden(t, "stream_text.sse")
	want, err := readAll(t, streamOf(t, crlf))
	if err != nil {
		t.Fatal(err)
	}
	ids := func(cs []*core.Chunk) {
		for _, c := range cs {
			c.ID = ""
		}
	}
	ids(want)
	for name, body := range map[string]string{
		"lf":                    strings.ReplaceAll(crlf, "\r\n", "\n"),
		"comments and fields":   ": keep-alive\r\n\r\nevent: message\r\nid: 1\r\n" + crlf,
		"data split over lines": strings.Replace(crlf, `"text": "The fox"}],`, "\"text\": \"The fox\"}],\r\ndata: ", 1),
	} {
		got, err := readAll(t, streamOf(t, body))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ids(got)
		if !reflect.DeepEqual(got, want) {
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(want)
			t.Errorf("%s:\n got  %s\n want %s", name, gj, wj)
		}
	}
}

func TestGeminiStreamEndedEarly(t *testing.T) {
	events := strings.Split(golden(t, "stream_text.sse"), "\r\n\r\n")
	st := streamOf(t, events[0]+"\r\n\r\n"+events[1]+"\r\n\r\n")
	chunks, err := readAll(t, st)
	// The two text chunks, then the last usage the vendor sent, alone, before the error.
	if got := texts(chunks); !reflect.DeepEqual(got, []string{"The fox", " jumps over", ""}) || chunks[2].Usage == nil {
		t.Errorf("texts = %q", got)
	}
	if ve := wantKind(t, err, core.ErrServer); ve.Message != "the answer ended early" {
		t.Errorf("message = %q", ve.Message)
	}
	if _, err := st.Next(context.Background()); err == nil || err == io.EOF {
		t.Errorf("Next after the error = %v, want the error again", err)
	}

	// An event with no blank line after it is dropped, finish reason and all.
	_, err = readAll(t, streamOf(t, events[0]+"\r\n\r\n"+events[2]))
	wantKind(t, err, core.ErrServer)

	// A proxy's [DONE] ends the stream even with no finish reason.
	chunks, err = readAll(t, streamOf(t, events[0]+"\r\n\r\ndata: [DONE]\r\n\r\n"+events[1]+"\r\n\r\n"))
	if err != nil || len(chunks) != 2 || texts(chunks)[0] != "The fox" || chunks[1].Usage == nil {
		t.Errorf("[DONE]: %d chunks, %v", len(chunks), err)
	}
}

func TestGeminiStreamBlocked(t *testing.T) {
	st := streamOf(t, golden(t, "stream_blocked.sse"))
	// The usage comes first, in a chunk of its own, so the attempt's row records what the vendor billed.
	c, err := st.Next(context.Background())
	if err != nil {
		t.Fatalf("first Next = %v, want the usage chunk", err)
	}
	if c.Usage == nil || c.Usage.InputTokens != 18 || len(c.Content) != 0 || c.FinishReason != "" || c.ID != "stream-blocked-1" {
		t.Errorf("usage chunk = %+v", c)
	}
	_, err = st.Next(context.Background())
	if ve := wantKind(t, err, core.ErrRefused); ve.Message != "the vendor blocked the prompt: SAFETY" || ve.HTTPStatus != 200 {
		t.Errorf("error = %+v", ve)
	}

	// A safety finish before any text is refused too, by Chat's message; with no usage the error comes at once.
	_, err = readAll(t, streamOf(t, `data: {"candidates":[{"content":{"parts":[{"text":"x","thought":true}]}}]}`+"\r\n\r\n"+
		`data: {"candidates":[{"finishReason":"PROHIBITED_CONTENT"}]}`+"\r\n\r\n"))
	if ve := wantKind(t, err, core.ErrRefused); ve.Message != "the vendor stopped the answer: PROHIBITED_CONTENT" {
		t.Errorf("message = %q", ve.Message)
	}

	// A malformed call is bad_output, after its usage.
	chunks, err := readAll(t, streamOf(t, `data: {"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL"}],"usageMetadata":{"promptTokenCount":5}}`+"\r\n\r\n"))
	wantKind(t, err, core.ErrBadOutput)
	if len(chunks) != 1 || chunks[0].Usage == nil || chunks[0].Usage.InputTokens != 5 {
		t.Errorf("chunks = %+v", chunks)
	}
}

func TestGeminiStreamSafetyAfterText(t *testing.T) {
	chunks, err := readAll(t, streamOf(t, `data: {"candidates":[{"content":{"parts":[{"text":"Here is"}],"role":"model"},"index":0}],"responseId":"r1"}`+"\r\n\r\n"+
		`data: {"candidates":[{"content":{"parts":[],"role":"model"},"finishReason":"SAFETY","index":0}],"usageMetadata":{"promptTokenCount":8,"candidatesTokenCount":2},"responseId":"r1"}`+"\r\n\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[1].FinishReason != "content_filter" || chunks[1].Usage == nil || chunks[1].Usage.OutputTokens != 2 {
		t.Fatalf("chunks = %+v", chunks)
	}
	// A block reason after text ends the stream the same way.
	chunks, err = readAll(t, streamOf(t, `data: {"candidates":[{"content":{"parts":[{"text":"Here is"}]}}]}`+"\r\n\r\n"+
		`data: {"promptFeedback":{"blockReason":"OTHER"}}`+"\r\n\r\n"))
	if err != nil || len(chunks) != 2 || chunks[1].FinishReason != "content_filter" {
		t.Fatalf("block after text: %+v, %v", chunks, err)
	}
}

func TestGeminiStreamErrorEvent(t *testing.T) {
	chunks, err := readAll(t, streamOf(t, golden(t, "stream_error.sse")))
	if got := texts(chunks); !reflect.DeepEqual(got, []string{"Once upon", ""}) || chunks[1].Usage == nil || chunks[1].Usage.InputTokens != 9 {
		t.Errorf("chunks = %+v", chunks)
	}
	if ve := wantKind(t, err, core.ErrRateLimit); ve.Message != "Resource has been exhausted (e.g. check quota)." {
		t.Errorf("message = %q", ve.Message)
	}
	// The status decides first, then the code.
	for body, kind := range map[string]core.ErrorKind{
		`{"error":{"code":500,"message":"m","status":"NOT_FOUND"}}`: core.ErrUnavailable,
		`{"error":{"code":503,"message":"m"}}`:                      core.ErrServer,
		`{"error":{"code":403,"message":"m"}}`:                      core.ErrAuth,
		`{"error":{"code":400,"status":"INVALID_ARGUMENT"}}`:        core.ErrBadRequest,
		`{"error":{}}`: core.ErrServer,
	} {
		_, err := readAll(t, streamOf(t, "data: "+body+"\r\n\r\n"))
		wantKind(t, err, kind)
	}
	// An event that is not a JSON object.
	_, err = readAll(t, streamOf(t, "data: {\"candidates\": [\r\n\r\n"))
	if ve := wantKind(t, err, core.ErrBadOutput); ve.Message != "the vendor sent an event that is not JSON" {
		t.Errorf("message = %q", ve.Message)
	}
}

// Before the stream, an error answer is classified as Chat's is: one golden per error class.
func TestGeminiStreamErrors(t *testing.T) {
	files := goldenFiles(t, "error", "invalid_argument", "unauthenticated", "permission_denied", "not_found",
		"resource_exhausted", "retry_header", "internal", "unavailable", "deadline")
	for name, b := range files {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status       int               `json:"status"`
				Headers      map[string]string `json:"headers"`
				Body         json.RawMessage   `json:"body"`
				Kind         core.ErrorKind    `json:"kind"`
				RetryAfterMS int64             `json:"retry_after_ms"`
			}
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatal(err)
			}
			srv := newSSE(t, g.Status, "application/json", g.Headers, rawBody(g.Body), nil)
			st, err := New(http.DefaultClient).ChatStream(context.Background(), goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL), hi())
			if st != nil {
				t.Errorf("ChatStream returned a stream beside the error")
			}
			ve := wantKind(t, err, g.Kind)
			if ve.HTTPStatus != g.Status || ve.RetryAfter.Milliseconds() != g.RetryAfterMS {
				t.Errorf("HTTP %d retry %v, want HTTP %d retry %d ms", ve.HTTPStatus, ve.RetryAfter, g.Status, g.RetryAfterMS)
			}
		})
	}
	for _, c := range []struct {
		name   string
		status int
		header map[string]string
		body   string
		kind   core.ErrorKind
		retry  time.Duration
	}{
		{"429 with Retry-After", 429, map[string]string{"Retry-After": "7"}, `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`, core.ErrRateLimit, 7 * time.Second},
		{"404 unknown model", 404, nil, `{"error":{"code":404,"message":"models/nope is not found","status":"NOT_FOUND"}}`, core.ErrUnavailable, 0},
		{"500", 500, nil, `{"error":{"code":500,"message":"internal","status":"INTERNAL"}}`, core.ErrServer, 0},
		{"504", 504, nil, `{"error":{"code":504,"message":"deadline","status":"DEADLINE_EXCEEDED"}}`, core.ErrTimeout, 0},
		{"403", 403, nil, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`, core.ErrAuth, 0},
		{"401", 401, nil, `{"error":{"code":401,"message":"no key","status":"UNAUTHENTICATED"}}`, core.ErrAuth, 0},
		{"400", 400, nil, `{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`, core.ErrBadRequest, 0},
		{"200 that is not a stream", 200, nil, okAnswer, core.ErrBadOutput, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newSSE(t, c.status, "application/json", c.header, []byte(c.body), nil)
			st, err := New(http.DefaultClient).ChatStream(context.Background(), goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL), hi())
			if st != nil {
				t.Errorf("ChatStream returned a stream beside the error")
			}
			if ve := wantKind(t, err, c.kind); ve.RetryAfter != c.retry || ve.HTTPStatus != c.status {
				t.Errorf("retry %v HTTP %d", ve.RetryAfter, ve.HTTPStatus)
			}
		})
	}

	// A request refused before it is sent, and a vendor that cannot be reached.
	_, err := New(http.DefaultClient).ChatStream(context.Background(), goldenTarget{VendorModel: "m"}.target("http://127.0.0.1:9"), &core.Request{})
	wantKind(t, err, core.ErrBadRequest)
	srv := newSSE(t, 200, "text/event-stream", nil, nil, nil)
	srv.Close()
	_, err = New(http.DefaultClient).ChatStream(context.Background(), goldenTarget{VendorModel: "m"}.target(srv.URL), hi())
	if ve := wantKind(t, err, core.ErrServer); ve.Message != "connection failed" {
		t.Errorf("message = %q", ve.Message)
	}
}

func TestGeminiStreamEventTooLarge(t *testing.T) {
	text := strings.Repeat("x", maxEvent)
	for name, body := range map[string]string{
		"one line":   `data: {"candidates":[{"content":{"parts":[{"text":"` + text + `"}]}}]}` + "\r\n\r\n",
		"many lines": strings.Repeat("data: "+text[:1<<20]+"\r\n", 9) + "\r\n",
	} {
		_, err := readAll(t, streamOf(t, body))
		if ve := wantKind(t, err, core.ErrBadOutput); ve.Message != "the vendor sent an event larger than 8 MiB" {
			t.Errorf("%s: message = %q", name, ve.Message)
		}
	}
}

func TestGeminiStreamContextEnds(t *testing.T) {
	hold := make(chan struct{})
	srv := newSSE(t, 200, "text/event-stream", nil, []byte(strings.Split(golden(t, "stream_text.sse"), "\r\n\r\n")[0]+"\r\n\r\n"), hold)
	t.Cleanup(func() { close(hold) }) // before the server closes: cleanups run last first
	st, err := New(http.DefaultClient).ChatStream(context.Background(), goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL), hi())
	if err != nil {
		t.Fatal(err)
	}
	if c, err := st.Next(context.Background()); err != nil || texts([]*core.Chunk{c})[0] != "The fox" {
		t.Fatalf("first Next = %+v, %v", c, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	done := make(chan error, 1)
	var held *core.Chunk
	go func() {
		// The usage of the first event comes alone before the error.
		c, err := st.Next(ctx)
		if err == nil {
			held = c
			_, err = st.Next(ctx)
		}
		done <- err
	}()
	select {
	case err := <-done:
		wantKind(t, err, core.ErrCanceled)
		if held == nil || held.Usage == nil || held.Usage.InputTokens != 40 || len(held.Content) != 0 {
			t.Errorf("chunk before the error = %+v", held)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Next did not end when its context did")
	}
	if err := st.Close(); err != nil {
		t.Errorf("Close = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
}

// An event with nothing in it is skipped: Next reads on.
func TestGeminiStreamSkipsEmpty(t *testing.T) {
	chunks, err := readAll(t, streamOf(t, `data: {"candidates":[{"content":{"parts":[],"role":"model"},"index":0}],"modelVersion":"m","responseId":"r"}`+"\r\n\r\n"+
		`data: {"modelVersion":"m","responseId":"r"}`+"\r\n\r\n"+
		`data: {"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],"responseId":"r"}`+"\r\n\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || texts(chunks)[0] != "hi" || chunks[0].FinishReason != "stop" {
		t.Errorf("chunks = %+v", chunks)
	}
}
