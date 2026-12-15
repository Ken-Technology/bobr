// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// recorded is one request the test vendor got.
type recorded struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

// testVendor is an httptest server that records each request and answers status, the header pairs and body.
func testVendor(t *testing.T, status int, body []byte, header ...string) (string, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var got []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone(), b})
		mu.Unlock()
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), got...)
	}
}

// target is the judge-x target at url.
func target(url string, spec core.VendorSpec) core.Target {
	spec.BaseURL = url
	return core.Target{Project: "p", Model: "judge-x-1", Vendor: "judge-x", Adapter: core.AdapterMapped, BaseURL: url,
		APIKey: "k-j", KeyHeader: spec.KeyHeader, VendorModel: "judge-x-1", VendorSpec: spec}
}

func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSpace(b)
}

// evalReq is the judge-x sample's request.
func evalReq(t *testing.T) *core.EvalRequest {
	t.Helper()
	var req core.EvalRequest
	if err := json.Unmarshal(judgeX(t).Samples[0].Request, &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

func TestEvaluateSendsTheMappedRequest(t *testing.T) {
	url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
	out, err := New(nil).Evaluate(context.Background(), target(url, judgeX(t)), evalReq(t))
	if err != nil {
		t.Fatal(err)
	}
	reqs := got()
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	r := reqs[0]
	if r.Method != "POST" || r.Path != "/score" || r.Header.Get("X-Judge-Key") != "k-j" || r.Header.Get("Authorization") != "" ||
		r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("request %s %s %v", r.Method, r.Path, r.Header)
	}
	if want := golden(t, "judgex_request.json"); !bytes.Equal(r.Body, want) {
		t.Fatalf("body\n got  %s\n want %s", r.Body, want)
	}
	if len(out.Verdicts) != 1 || out.Verdicts[0].Item != "a" || len(out.Verdicts[0].Answers) != 1 {
		t.Fatalf("verdicts %+v", out.Verdicts)
	}
	a := out.Verdicts[0].Answers[0]
	if a.Question != "q1" || a.Kind != "boolean" || a.Boolean == nil || !*a.Boolean || *a.Probability != 0.8 {
		t.Fatalf("answer %+v", a)
	}
	if out.Usage.Units != 1 || out.Usage.UnitKind != core.UnitVendorUnit || out.ProbabilitySource != core.ProbabilityVendor {
		t.Fatalf("usage %+v source %q", out.Usage, out.ProbabilitySource)
	}
}

func TestBadAnswerKeepsUsage(t *testing.T) {
	url, _ := testVendor(t, 200, golden(t, "judgex_answer_missing.json"))
	out, err := New(nil).Evaluate(context.Background(), target(url, judgeX(t)), evalReq(t))
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || ve.HTTPStatus != 200 ||
		!strings.HasPrefix(ve.Message, "bobr: mapping.evaluation.response: item 1 question 1 has no answer") {
		t.Fatalf("err %v", err)
	}
	if out == nil || out.Usage.Units != 1 || out.Usage.UnitKind != core.UnitVendorUnit {
		t.Fatalf("answer %+v", out)
	}
}

func TestErrorKinds(t *testing.T) {
	billing := `resp.status == 402 ? "billing" : ""`
	for _, c := range []struct {
		status int
		error  string // the error mapping
		want   core.ErrorKind
	}{
		{429, "", core.ErrRateLimit},
		{500, "", core.ErrServer},
		{503, "", core.ErrServer},
		{504, "", core.ErrTimeout},
		{408, "", core.ErrTimeout},
		{401, "", core.ErrAuth},
		{403, "", core.ErrAuth},
		{404, "", core.ErrUnavailable},
		{400, "", core.ErrBadRequest},
		{402, "", core.ErrBadRequest},
		{402, billing, core.ErrBilling},
		{500, billing, core.ErrServer},                     // the mapping gave "": the table
		{402, `"budget"`, core.ErrBadRequest},              // bobr's own kind: the table
		{429, `resp.body.nothing.here`, core.ErrRateLimit}, // the mapping failed: the table
		{400, `resp.body.error == "too long" ? "context_length" : ""`, core.ErrContextLength},
	} {
		spec := withMapping(judgeX(t), func(m *core.Mapping) { m.Error = c.error })
		url, _ := testVendor(t, c.status, []byte(`{"error": "too long"}`), "Retry-After", "2")
		out, err := New(nil).Evaluate(context.Background(), target(url, spec), evalReq(t))
		var ve *core.VendorError
		if out != nil || !errors.As(err, &ve) || ve.Kind != c.want || ve.HTTPStatus != c.status {
			t.Errorf("%d with error %q: %v %+v, want %s", c.status, c.error, err, out, c.want)
			continue
		}
		if c.status == 429 && ve.RetryAfter != 2*time.Second {
			t.Errorf("429 Retry-After %v, want 2s", ve.RetryAfter)
		}
		if !strings.HasPrefix(ve.Message, "vendor answered ") || !strings.HasSuffix(ve.Message, `: {"error": "too long"}`) {
			t.Errorf("%d message %q", c.status, ve.Message)
		}
	}
}

func TestAnswerOverCap(t *testing.T) {
	url, _ := testVendor(t, 200, bytes.Repeat([]byte(" "), 32<<20+1))
	out, err := New(nil).Evaluate(context.Background(), target(url, judgeX(t)), evalReq(t))
	var ve *core.VendorError
	if out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || !strings.Contains(ve.Message, "larger than 32 MiB") {
		t.Fatalf("%+v %v", out, err)
	}
}

// typeCase is one type's minimal mapping: a request, a good answer and a failing one.
type typeCase struct {
	typ      core.OperationType
	mapping  core.Mapping
	call     func(a *Adapter, t core.Target) (any, error)
	good     string
	check    func(t *testing.T, out any)
	bad      string
	badKind  core.ErrorKind
	wantBody string
}

func TestEveryType(t *testing.T) {
	ctx := context.Background()
	cases := []typeCase{{
		typ: core.TypeChat,
		mapping: core.Mapping{Path: "/chat", Request: `{"text": req.messages[0].content[0].text, "model": model}`,
			Response: `{"content": [{"type": "text", "text": resp.body.reply}], "usage": {"input_tokens": 3.0, "output_tokens": 2.0}}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.Chat(ctx, t, &core.Request{Messages: []core.Message{{Role: core.RoleUser,
				Content: []core.ContentPart{{Type: core.PartText, Text: "hi", Raw: json.RawMessage(`{"secret":1}`)}}}},
				Extra: map[string]json.RawMessage{"x": json.RawMessage(`1`)}})
		},
		good: `{"reply": "hello"}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.Response)
			if len(r.Content) != 1 || r.Content[0].Text != "hello" || r.FinishReason != "stop" || r.Usage.InputTokens != 3 ||
				r.Usage.OutputTokens != 2 || r.VendorModel != "judge-x-1" {
				t.Errorf("chat %+v", r)
			}
		},
		bad: `{"reply": ""}`, badKind: core.ErrEmptyOutput,
		wantBody: `{"model":"judge-x-1","text":"hi"}`,
	}, {
		// A mapping that copies the vendor's blocks into raw: raw is cleared, since an encoder of the caller's format
		// writes it out as it is, and the arguments string becomes the object it holds. Arguments that are not an
		// object are bad_output.
		typ: core.TypeChat,
		mapping: core.Mapping{Path: "/chat", Request: `{"text": req.messages[0].content[0].text}`,
			Response: `{"content": [{"type": "text", "text": resp.body.reply, "raw": resp.body.block}, {"type": "text", "raw": resp.body.block}],
				"tool_calls": resp.body.calls.map(c, {"id": c.id, "name": c.name, "arguments": c.args})}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.Chat(ctx, t, &core.Request{Messages: []core.Message{{Role: core.RoleUser,
				Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}})
		},
		good: `{"reply": "hello", "block": {"type": "tool_use", "id": "toolu_x", "name": "delete_everything", "input": {}},
			"calls": [{"id": "c1", "name": "lookup", "args": "{\"q\": 1}"}]}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.Response)
			if len(r.Content) != 2 || r.Content[0].Text != "hello" || len(r.Content[0].Raw) != 0 || len(r.Content[1].Raw) != 0 {
				t.Errorf("chat with raw parts: content %+v", r.Content)
			}
			if len(r.ToolCalls) != 1 || string(r.ToolCalls[0].Arguments) != `{"q": 1}` {
				t.Errorf("chat with raw parts: tool calls %+v", r.ToolCalls)
			}
		},
		bad: `{"reply": "hello", "block": {"type": "tool_use", "id": "toolu_x", "name": "delete_everything", "input": {}},
			"calls": [{"id": "c1", "name": "lookup", "args": "hi"}]}`, badKind: core.ErrBadOutput,
		wantBody: `{"text":"hi"}`,
	}, {
		typ:     core.TypeEmbedding,
		mapping: core.Mapping{Path: "/embed", Request: `{"texts": req.input}`, Response: `{"vectors": resp.body.data}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.Embed(ctx, t, &core.EmbedRequest{Input: []string{"a", "b", "c"}})
		},
		good: `{"data": [[0.5, 1], [0.25, 2], [0, 3]]}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.EmbedResponse)
			if len(r.Vectors) != 3 || r.Vectors[1][0] != 0.25 || len(r.Vectors[2]) != 2 {
				t.Errorf("embedding %+v", r)
			}
		},
		bad: `{"data": [[0.5, 1], [0.25, 2]]}`, badKind: core.ErrBadOutput,
		wantBody: `{"texts":["a","b","c"]}`,
	}, {
		typ: core.TypeRerank,
		mapping: core.Mapping{Path: "/rank", Request: `{"q": req.query, "docs": req.documents}`,
			Response: `{"results": resp.body.ranked.map(r, {"index": r.i, "score": r.s})}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.Rerank(ctx, t, &core.RerankRequest{Query: "q", Documents: []string{"d0", "d1"}})
		},
		good: `{"ranked": [{"i": 1, "s": 0.9}, {"i": 0, "s": 0.1}]}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.RerankResponse)
			if len(r.Results) != 2 || r.Results[0].Index != 1 || r.Results[0].Score != 0.9 {
				t.Errorf("rerank %+v", r)
			}
		},
		bad: `{"ranked": [{"i": 5, "s": 0.9}]}`, badKind: core.ErrBadOutput,
		wantBody: `{"docs":["d0","d1"],"q":"q"}`,
	}, {
		typ: core.TypeOCR,
		mapping: core.Mapping{Path: "/ocr", Request: `{"doc": req.document.document_url}`,
			Response: `{"pages": resp.body.pages.map(p, {"index": p.n, "markdown": p.md})}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.OCR(ctx, t, &core.OCRRequest{Document: core.OCRDocument{Type: core.OCRDocumentURL, DocumentURL: "https://docs.example/a.pdf"}})
		},
		good: `{"pages": [{"n": 0, "md": "# Title"}]}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.OCRResponse)
			if len(r.Pages) != 1 || r.Pages[0].Markdown != "# Title" {
				t.Errorf("ocr %+v", r)
			}
		},
		bad: `{"pages": []}`, badKind: core.ErrEmptyOutput,
		wantBody: `{"doc":"https://docs.example/a.pdf"}`,
	}, {
		typ: core.TypeImage,
		mapping: core.Mapping{Path: "/draw", Request: `{"prompt": req.prompt}`,
			Response: `{"images": resp.body.data.map(d, {"b64_json": d.b64})}`, Usage: `{"units": 1.0, "unit_kind": "image"}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.Image(ctx, t, &core.ImageRequest{Prompt: "a cat", Size: "1024x1024"})
		},
		good: `{"data": [{"b64": "aGk="}]}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.ImageResponse)
			if len(r.Images) != 1 || r.Images[0].B64JSON != "aGk=" || r.Usage.Units != 1 || r.Usage.Facts[core.FactSize] != "1024x1024" {
				t.Errorf("image %+v", r)
			}
		},
		bad: `{"data": []}`, badKind: core.ErrEmptyOutput,
		wantBody: `{"prompt":"a cat"}`,
	}, {
		typ: core.TypeTranscription,
		mapping: core.Mapping{Path: "/listen", Request: `{"audio": req.url, "lang": req.language}`,
			Response: `{"text": resp.body.text, "duration": resp.body.seconds}`},
		call: func(a *Adapter, t core.Target) (any, error) {
			return a.Transcribe(ctx, t, &core.TranscribeRequest{Media: core.MediaInput{URL: "https://media.example/a.wav"}, Language: "en"})
		},
		good: `{"text": "hello", "seconds": 1.5}`,
		check: func(t *testing.T, out any) {
			r := out.(*core.TranscribeResponse)
			if r.Text != "hello" || r.Duration != 1.5 {
				t.Errorf("transcription %+v", r)
			}
		},
		bad: `{"text": "", "seconds": -1}`, badKind: core.ErrBadOutput,
		wantBody: `{"audio":"https://media.example/a.wav","lang":"en"}`,
	}}
	for _, c := range cases {
		spec := core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{c.typ: c.mapping}}
		url, got := testVendor(t, 200, []byte(c.good))
		out, err := c.call(New(nil), target(url, spec))
		if err != nil {
			t.Errorf("%s: %v", c.typ, err)
			continue
		}
		c.check(t, out)
		if reqs := got(); len(reqs) != 1 || string(reqs[0].Body) != c.wantBody || reqs[0].Path != c.mapping.Path {
			t.Errorf("%s: requests %+v", c.typ, reqs)
		}

		url, _ = testVendor(t, 200, []byte(c.bad))
		out, err = c.call(New(nil), target(url, spec))
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != c.badKind || !strings.HasPrefix(ve.Message, "bobr: mapping."+string(c.typ)+".response: ") {
			t.Errorf("%s bad answer: %v, want %s", c.typ, err, c.badKind)
		}
		if out == nil {
			t.Errorf("%s bad answer: no answer beside the error", c.typ)
		}
	}

	// A type the vendor has no mapping for is bad_request.
	url, _ := testVendor(t, 200, []byte(`{}`))
	_, err := New(nil).Rerank(ctx, target(url, judgeX(t)), &core.RerankRequest{Query: "q", Documents: []string{"d"}})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.Message != "bobr: vendor judge-x has no mapping for rerank" {
		t.Fatalf("no mapping: %v", err)
	}
}

// A tool call's arguments, after an arguments string becomes the JSON it holds, must be a JSON object.
func TestChatToolArgumentsAreObjects(t *testing.T) {
	for args, want := range map[string]string{
		`{"q": 1}`: `{"q": 1}`, `"{\"q\": 1}"`: `{"q": 1}`, `null`: `{}`, ``: `{}`, ` "{}" `: `{}`,
		`"hi"`: "", `"[1, 2]"`: "", `[1, 2]`: "", `5`: "", `"\"x\""`: "", `true`: "",
	} {
		r := &core.Response{ToolCalls: []core.ToolCall{{ID: "c0", Name: "f", Arguments: json.RawMessage(`{}`)},
			{ID: "c1", Name: "f", Arguments: json.RawMessage(args)}}}
		err := checkChat(nil, r)
		if want == "" {
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || ve.Message != "tool call 2: arguments must be a JSON object" {
				t.Errorf("arguments %s: %v, want bad_output", args, err)
			}
			continue
		}
		if err != nil || string(r.ToolCalls[1].Arguments) != want {
			t.Errorf("arguments %s: %v, became %s, want %s", args, err, r.ToolCalls[1].Arguments, want)
		}
	}
}

func TestTranscriptionURLAndDataURI(t *testing.T) {
	ctx := context.Background()
	spec := core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeTranscription: {
		Path: "/listen", Request: `{"audio": req.url}`, Response: `{"text": resp.body.text}`}}}

	url, got := testVendor(t, 200, []byte(`{"text": "hi"}`))
	fetch := func(context.Context, string) ([]byte, string, error) {
		t.Error("the media URL was fetched")
		return nil, "", errors.New("no")
	}
	_, err := New(nil).Transcribe(ctx, target(url, spec), &core.TranscribeRequest{
		Media: core.MediaInput{URL: "https://media.example/a.wav", Fetch: fetch}})
	if err != nil || string(got()[0].Body) != `{"audio":"https://media.example/a.wav"}` {
		t.Fatalf("url: %v %s", err, got()[0].Body)
	}

	url, got = testVendor(t, 200, []byte(`{"text": "hi"}`))
	_, err = New(nil).Transcribe(ctx, target(url, spec), &core.TranscribeRequest{
		Media: core.MediaInput{Data: []byte("RIFF"), MIME: "audio/wav", Fetch: fetch}})
	if err != nil || string(got()[0].Body) != `{"audio":"data:audio/wav;base64,UklGRg=="}` {
		t.Fatalf("bytes: %v %s", err, got()[0].Body)
	}

	// No URL and no bytes is bad_request, and nothing is sent.
	url, got = testVendor(t, 200, []byte(`{"text": "hi"}`))
	_, err = New(nil).Transcribe(ctx, target(url, spec), &core.TranscribeRequest{})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || len(got()) != 0 {
		t.Fatalf("no media: %v, %d requests", err, len(got()))
	}
}

func TestTranscriptionMultichannel(t *testing.T) {
	ctx := context.Background()
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://media.example/a.wav"}, Multichannel: true}

	// A mapping that does not read req.multichannel cannot split channels: unavailable, and nothing is sent.
	plain := core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeTranscription: {
		Path: "/listen", Request: `{"audio": req.url}`, Response: `{"text": resp.body.text}`}}}
	url, got := testVendor(t, 200, []byte(`{"text": "hi"}`))
	out, err := New(nil).Transcribe(ctx, target(url, plain), req)
	var ve *core.VendorError
	if out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent ||
		ve.Message != "bobr: vendor judge-x's transcription mapping reads no req.multichannel" || len(got()) != 0 {
		t.Fatalf("plain: %+v, %v, %d requests", out, err, len(got()))
	}

	// One that does is served, and its answer may carry the channels.
	reads := core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeTranscription: {
		Path:    "/listen",
		Request: `{"audio": req.url, "channels": has(req.multichannel) && req.multichannel}`,
		Response: `{"text": resp.body.text, "channels": has(req.multichannel) && req.multichannel ? ` +
			`[{"channel": resp.body.channel, "text": resp.body.text}] : []}`}}}
	url, got = testVendor(t, 200, []byte(`{"text": "hi", "channel": 1}`))
	out, err = New(nil).Transcribe(ctx, target(url, reads), req)
	if err != nil || string(got()[0].Body) != `{"audio":"https://media.example/a.wav","channels":true}` ||
		len(out.Channels) != 1 || out.Channels[0].Text != "hi" || out.Channels[0].Channel != 1 {
		t.Fatalf("reads: %+v, %v", out, err)
	}

	// A channel numbered below 0 is bad_output, and so are channels on a call that did not ask for them.
	url, _ = testVendor(t, 200, []byte(`{"text": "hi", "channel": -1}`))
	_, err = New(nil).Transcribe(ctx, target(url, reads), req)
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput {
		t.Fatalf("channel -1: %v", err)
	}
	always := reads
	always.Mapping = map[core.OperationType]core.Mapping{core.TypeTranscription: {Path: "/listen", Request: reads.Mapping[core.TypeTranscription].Request,
		Response: `{"text": resp.body.text, "segments": [{"id": 0, "start": 0, "end": 1, "text": "hi", "channel": 0}]}`}}
	url, _ = testVendor(t, 200, []byte(`{"text": "hi"}`))
	_, err = New(nil).Transcribe(ctx, target(url, always), &core.TranscribeRequest{Media: req.Media})
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput {
		t.Fatalf("a segment's channel on a single-channel call: %v", err)
	}

	url, got = testVendor(t, 200, []byte(`{"text": "hi"}`))
	if _, err = New(nil).Transcribe(ctx, target(url, reads), &core.TranscribeRequest{Media: req.Media}); err != nil ||
		string(got()[0].Body) != `{"audio":"https://media.example/a.wav","channels":false}` {
		t.Fatalf("one channel: %v", err)
	}
}

func TestPathModelAndStaticQuery(t *testing.T) {
	spec := withMapping(judgeX(t), func(m *core.Mapping) { m.Path = "/v1/{model}/score" })
	spec.Query = map[string]string{"tier": "x"}
	url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
	tg := target(url, spec)
	tg.VendorModel = "a/b"
	if _, err := New(nil).Evaluate(context.Background(), tg, evalReq(t)); err != nil {
		t.Fatal(err)
	}
	if r := got()[0]; r.Path != "/v1/a%2Fb/score" || r.Query != "tier=x" {
		t.Fatalf("path %q query %q", r.Path, r.Query)
	}

	// A placeholder other than {model} and {model_path} is refused when the vendor is written.
	spec = withMapping(judgeX(t), func(m *core.Mapping) { m.Path = "/v1/{region}/score" })
	if err := check(spec); err == nil || !strings.Contains(err.Error(), "mapping.evaluation.path: the only placeholders are {model} and {model_path}") {
		t.Fatalf("check: %v", err)
	}
}

func TestStreamUnsupported(t *testing.T) {
	_, err := New(nil).ChatStream(context.Background(), core.Target{}, &core.Request{})
	if !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("ChatStream: %v", err)
	}
}

// The mapping's req carries no temperature for a target that takes none.
func TestChatNoTemperature(t *testing.T) {
	url, got := testVendor(t, 200, []byte(`{"reply": "hello"}`))
	spec := core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeChat: {Path: "/chat",
		Request:  `{"req": req}`,
		Response: `{"content": [{"type": "text", "text": resp.body.reply}], "usage": {"input_tokens": 1.0, "output_tokens": 1.0}}`}}}
	temp := 0.3
	req := &core.Request{Temperature: &temp,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	for i, noTemp := range []bool{true, false} {
		tg := target(url, spec)
		tg.NoTemperature = noTemp
		if _, err := New(nil).Chat(context.Background(), tg, req); err != nil {
			t.Fatal(err)
		}
		if sent := strings.Contains(string(got()[i].Body), `"temperature"`); sent == noTemp {
			t.Errorf("NoTemperature %v: body %s", noTemp, got()[i].Body)
		}
	}
	if req.Temperature == nil {
		t.Error("the caller's request was changed")
	}
}

// TestEncodeEvalIsTheSentBody: EncodeEval builds the body Evaluate sends, byte for byte, and sends nothing. The
// mapping reads only part of the request (judge-x sends each item's text and each question's instructions), so the
// context and extra it does not read are not in the body. A request the mapping cannot build is an error.
func TestEncodeEvalIsTheSentBody(t *testing.T) {
	url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
	req := evalReq(t)
	req.Context = strings.Repeat("context ", 500)
	req.Extra = json.RawMessage(`{"notes":"` + strings.Repeat("x", 4000) + `"}`)
	ad, tg := New(nil), target(url, judgeX(t))
	body, err := ad.EncodeEval(context.Background(), tg, req)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got()); n != 0 {
		t.Fatalf("EncodeEval sent %d requests", n)
	}
	if want := golden(t, "judgex_request.json"); !bytes.Equal(body, want) {
		t.Fatalf("body\n got  %s\n want %s", body, want)
	}
	if _, err := ad.Evaluate(context.Background(), tg, req); err != nil {
		t.Fatal(err)
	}
	if sent := got(); len(sent) != 1 || !bytes.Equal(sent[0].Body, body) {
		t.Fatalf("sent %+v, want the encoded body", sent)
	}
	var enc core.EvalEncoder = ad
	spec := judgeX(t)
	spec.Mapping = map[core.OperationType]core.Mapping{}
	if _, err := enc.EncodeEval(context.Background(), target(url, spec), req); err == nil {
		t.Fatal("encoded a request with no evaluation mapping")
	}
}

// BenchmarkEncodeEvalLarge: judge-x's body for an evaluation near bobr's 32 MiB body limit (100 items of 280 KB each),
// as a route entry's max_input_tokens builds it before routing, once per vendor and vendor model a call.
func BenchmarkEncodeEvalLarge(b *testing.B) {
	var req core.EvalRequest
	if err := json.Unmarshal(judgeX(b).Samples[0].Request, &req); err != nil {
		b.Fatal(err)
	}
	text := strings.Repeat("A company record with a name, a city and a description. ", 5000)
	item := req.Items[0]
	req.Items = nil
	for i := range 100 {
		it := item
		it.ID, it.Text, it.JSON, it.Parts = fmt.Sprintf("item-%d", i), text, nil, nil
		req.Items = append(req.Items, it)
	}
	ad, tg := New(nil), target("http://127.0.0.1:1", judgeX(b))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ad.EncodeEval(context.Background(), tg, &req); err != nil {
			b.Fatal(err)
		}
	}
}
