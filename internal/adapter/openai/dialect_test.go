// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// dialectHi is a minimal request: one user message, "hi", at the given level.
func dialectHi(l core.ThinkingLevel) *core.Request {
	return &core.Request{Thinking: l, Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

// dialectSame fails unless got and want are the same JSON value: the whole body, so a stray key fails it.
func dialectSame(t *testing.T, name string, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v: %s", name, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want: %v: %s", name, err, want)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\ngot  %s\nwant %s", name, got, want)
	}
}

// thinkingKeys is every key a thinking form writes.
var thinkingKeys = []string{"reasoning_effort", "reasoning", "thinking", "enable_thinking", "chat_template_kwargs"}

func TestDialectThinkingForms(t *testing.T) {
	levels := []core.ThinkingLevel{core.ThinkingUnset, core.ThinkingNone, core.ThinkingLow, core.ThinkingMax}
	// The key and value each form writes, by level, in the order of levels. "" writes no thinking key.
	forms := map[string][4]string{
		"":                          {"", `"reasoning_effort":"none"`, `"reasoning_effort":"low"`, `"reasoning_effort":"xhigh"`},
		core.DialectReasoningEffort: {"", `"reasoning_effort":"none"`, `"reasoning_effort":"low"`, `"reasoning_effort":"xhigh"`},
		core.DialectReasoning:       {"", `"reasoning":{"effort":"none"}`, `"reasoning":{"effort":"low"}`, `"reasoning":{"effort":"xhigh"}`},
		core.DialectThinkingType: {"", `"thinking":{"type":"disabled"}`, `"thinking":{"type":"enabled"}`,
			`"thinking":{"type":"enabled"}`},
		core.DialectEnableThinking: {"", `"enable_thinking":false`, `"enable_thinking":true`, `"enable_thinking":true`},
		core.DialectChatTemplateKwargs: {"", `"chat_template_kwargs":{"enable_thinking":false}`,
			`"chat_template_kwargs":{"enable_thinking":true}`, `"chat_template_kwargs":{"enable_thinking":true}`},
		core.DialectNone: {"", "", "", ""},
	}
	for form, want := range forms {
		for i, l := range levels {
			name := "form " + form + " level " + string(l)
			b, err := EncodeRequest(dialectHi(l), core.Target{VendorModel: "m", Dialect: core.Dialect{Thinking: form}})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			body := `{"model":"m","messages":[{"role":"user","content":"hi"}]`
			if want[i] != "" {
				body += "," + want[i]
			}
			dialectSame(t, name, b, body+"}")
			var top map[string]json.RawMessage
			_ = json.Unmarshal(b, &top)
			n := 0
			for _, k := range thinkingKeys {
				if _, ok := top[k]; ok {
					n++
				}
			}
			if n > 1 || (want[i] == "" && n != 0) {
				t.Errorf("%s: %d thinking keys in %s", name, n, b)
			}
		}
	}
}

// TestDialectDefaultIsToday: the empty dialect and the defaults named in full send the same bytes the adapter sent
// before dialects, for a request with every field and for a stream.
func TestDialectDefaultIsToday(t *testing.T) {
	temp, topP := 0.2, 0.9
	req := &core.Request{Format: "openai", MaxTokens: 64, Temperature: &temp, TopP: &topP, Stop: []string{"END"},
		Thinking: core.ThinkingMax, PromptCacheKey: "k1", Messages: dialectHi("").Messages,
		Extra: map[string]json.RawMessage{"user": json.RawMessage(`"u-1"`), "seed": json.RawMessage(`7`)}}
	want := `{"max_tokens":64,"messages":[{"role":"user","content":"hi"}],"model":"m","prompt_cache_key":"k1",` +
		`"reasoning_effort":"xhigh","seed":7,"service_tier":"priority","stop":["END"],"temperature":0.2,"top_p":0.9,"user":"u-1"}`
	wantStream := `{"max_tokens":64,"messages":[{"role":"user","content":"hi"}],"model":"m","prompt_cache_key":"k1",` +
		`"reasoning_effort":"xhigh","seed":7,"service_tier":"priority","stop":["END"],"stream":true,` +
		`"stream_options":{"include_usage":true},"temperature":0.2,"top_p":0.9,"user":"u-1"}`
	for _, d := range []core.Dialect{{}, {Thinking: core.DialectReasoningEffort, StreamUsage: core.DialectIncludeUsage}} {
		tg := core.Target{VendorModel: "m", ServiceTier: "priority", Dialect: d}
		b, err := EncodeRequest(req, tg)
		if err != nil || string(b) != want {
			t.Errorf("dialect %+v:\ngot  %s (%v)\nwant %s", d, b, err, want)
		}
		b, err = encodeStreamRequest(req, tg)
		if err != nil || string(b) != wantStream {
			t.Errorf("dialect %+v, stream:\ngot  %s (%v)\nwant %s", d, b, err, wantStream)
		}
		// The foundation's plainest golden body.
		b, _ = EncodeRequest(dialectHi(""), core.Target{VendorModel: "m-1", Dialect: d})
		if string(b) != `{"messages":[{"role":"user","content":"hi"}],"model":"m-1"}` {
			t.Errorf("dialect %+v, plain: %s", d, b)
		}
	}
}

func TestDialectStreamOptions(t *testing.T) {
	req := dialectHi(core.ThinkingLow)
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"stream_options": json.RawMessage(`{"include_usage":false}`)}
	asked := `{"model":"m","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"low","stream":true,` +
		`"stream_options":{"include_usage":true}}`
	unasked := `{"model":"m","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"low","stream":true}`
	for usage, want := range map[string]string{
		"": asked, core.DialectIncludeUsage: asked, core.DialectAlways: unasked, core.DialectNone: unasked,
	} {
		b, err := encodeStreamRequest(req, core.Target{VendorModel: "m", Dialect: core.Dialect{StreamUsage: usage}})
		if err != nil {
			t.Fatal(err)
		}
		dialectSame(t, "stream_usage "+usage, b, want)
	}
	// With no stream_options in Extra, always and none still send none.
	req.Extra = nil
	b, _ := encodeStreamRequest(req, core.Target{VendorModel: "m", Dialect: core.Dialect{StreamUsage: core.DialectNone}})
	dialectSame(t, "none, no Extra", b, unasked)
}

// dialectGot is what a dialectServer got: each request's body.
type dialectGot struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (g *dialectGot) last(t *testing.T) []byte {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.bodies) == 0 {
		t.Fatal("the server got no request")
	}
	return g.bodies[len(g.bodies)-1]
}

// dialectServer answers every request with contentType and body, and records what it got.
func dialectServer(t *testing.T, contentType, body string) (core.Target, *dialectGot) {
	t.Helper()
	got := &dialectGot{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.mu.Lock()
		got.bodies = append(got.bodies, b)
		got.mu.Unlock()
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return core.Target{Vendor: "own", Adapter: "openai", BaseURL: srv.URL + "/v1", VendorModel: "m"}, got
}

func dialectAnswer(usage string) string {
	return `{"id":"c1","object":"chat.completion","model":"m","choices":[{"index":0,` +
		`"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":` + usage + `}`
}

func TestDialectCostFieldRequestAndAnswer(t *testing.T) {
	or := core.Dialect{CostField: core.DialectOpenRouter}
	b, err := EncodeRequest(dialectHi(""), core.Target{VendorModel: "m", Dialect: or})
	if err != nil {
		t.Fatal(err)
	}
	dialectSame(t, "openrouter body", b, `{"model":"m","messages":[{"role":"user","content":"hi"}],"usage":{"include":true}}`)

	cost := 0.0123
	for name, c := range map[string]struct {
		dialect core.Dialect
		usage   string
		want    *float64
	}{
		"openrouter":           {or, `{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6,"cost":0.0123}`, &cost},
		"no dialect":           {core.Dialect{}, `{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6,"cost":0.0123}`, nil},
		"negative":             {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":-1}`, nil},
		"a string":             {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":"0.1"}`, nil},
		"missing":              {or, `{"prompt_tokens":5,"completion_tokens":1}`, nil},
		"null":                 {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":null}`, nil},
		"zero is a real cost":  {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":0}`, new(float64)},
		"too large to be real": {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":1e999}`, nil},
		// The ledger's numeric(18,9) holds less than 1e9: such a cost is no cost, so the row is still written.
		"too large for the ledger": {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":2e9}`, nil},
		"the bound itself":         {or, `{"prompt_tokens":5,"completion_tokens":1,"cost":1e9}`, nil},
	} {
		tg, got := dialectServer(t, "application/json", dialectAnswer(c.usage))
		tg.Dialect = c.dialect
		resp, err := New(http.DefaultClient).Chat(context.Background(), tg, dialectHi(""))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if gotCost := resp.Usage.VendorCostUSD; (gotCost == nil) != (c.want == nil) || (gotCost != nil && *gotCost != *c.want) {
			t.Errorf("%s: VendorCostUSD %v, want %v", name, gotCost, c.want)
		}
		if resp.Usage.InputTokens != 5 || resp.Usage.OutputTokens != 1 {
			t.Errorf("%s: usage %+v", name, resp.Usage)
		}
		var sent map[string]any
		_ = json.Unmarshal(got.last(t), &sent)
		if _, asked := sent["usage"]; asked != (c.dialect.CostField != "") {
			t.Errorf("%s: sent %v", name, sent)
		}
	}
}

func TestDialectReasoningDecode(t *testing.T) {
	answer := func(message string) []byte {
		return []byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":` + message + `,"finish_reason":"stop"}]}`)
	}
	think := core.ContentPart{Type: core.PartThinking, Text: "think"}
	hi := core.ContentPart{Type: core.PartText, Text: "hi"}
	for name, c := range map[string]struct {
		message string
		want    []core.ContentPart
	}{
		"reasoning_content": {`{"role":"assistant","content":"hi","reasoning_content":"think"}`, []core.ContentPart{think, hi}},
		"reasoning":         {`{"role":"assistant","content":"hi","reasoning":"think"}`, []core.ContentPart{think, hi}},
		"both: reasoning_content wins": {`{"role":"assistant","content":"hi","reasoning_content":"think","reasoning":"other"}`,
			[]core.ContentPart{think, hi}},
		"an empty reasoning_content falls back": {`{"role":"assistant","content":"hi","reasoning_content":"","reasoning":"think"}`,
			[]core.ContentPart{think, hi}},
		"a reasoning object is ignored": {`{"role":"assistant","content":"hi","reasoning":{"effort":"low","summary":"x"}}`,
			[]core.ContentPart{hi}},
		"a reasoning array is ignored": {`{"role":"assistant","content":"hi","reasoning":["x"]}`, []core.ContentPart{hi}},
		"null reasoning":               {`{"role":"assistant","content":"hi","reasoning_content":null}`, []core.ContentPart{hi}},
	} {
		resp, err := DecodeResponse(answer(c.message))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(resp.Content, c.want) {
			t.Errorf("%s: content %+v, want %+v", name, resp.Content, c.want)
		}
	}

	// Reasoning with a tool call and no text is an answer.
	resp, err := DecodeResponse(answer(`{"role":"assistant","content":null,"reasoning_content":"think",` +
		`"tool_calls":[{"id":"t1","type":"function","function":{"name":"f","arguments":"{}"}}]}`))
	if err != nil || len(resp.ToolCalls) != 1 || !reflect.DeepEqual(resp.Content, []core.ContentPart{think}) {
		t.Fatalf("reasoning and a tool call: %+v %v", resp, err)
	}

	// Reasoning alone is empty_output, or refused, with the thinking part kept in the response.
	for kind, body := range map[core.ErrorKind][]byte{
		core.ErrEmptyOutput: answer(`{"role":"assistant","content":"","reasoning_content":"think"}`),
		core.ErrRefused:     answer(`{"role":"assistant","content":null,"refusal":"No.","reasoning":"think"}`),
	} {
		resp, err := DecodeResponse(body)
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != kind || resp == nil || !reflect.DeepEqual(resp.Content, []core.ContentPart{think}) {
			t.Errorf("%s: %+v %v", kind, resp, err)
		}
	}

	// bobr's own answer never writes the reasoning keys.
	resp, _ = DecodeResponse(answer(`{"role":"assistant","content":"hi","reasoning_content":"think"}`))
	out, err := EncodeResponse(resp, "small-1", 1)
	if err != nil || strings.Contains(string(out), `"reasoning_content"`) || strings.Contains(string(out), `"reasoning"`) ||
		strings.Contains(string(out), "think") {
		t.Errorf("encoded answer = %s (%v)", out, err)
	}
}

// dialectEvents is an event stream of the given data, one event each.
func dialectEvents(data ...string) string {
	var b strings.Builder
	for _, d := range data {
		b.WriteString("data: " + d + "\n\n")
	}
	return b.String()
}

// dialectDrain reads a stream to io.EOF and returns every chunk.
func dialectDrain(t *testing.T, st core.Stream) []*core.Chunk {
	t.Helper()
	defer st.Close()
	var out []*core.Chunk
	for {
		c, err := st.Next(context.Background())
		if err == io.EOF {
			if _, again := st.Next(context.Background()); again != io.EOF {
				t.Fatalf("Next after the end = %v", again)
			}
			return out
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		out = append(out, c)
	}
}

func dialectStream(t *testing.T, d core.Dialect, req *core.Request, events string) ([]*core.Chunk, []byte) {
	t.Helper()
	tg, got := dialectServer(t, "text/event-stream", events)
	tg.Dialect = d
	st, err := New(http.DefaultClient).ChatStream(context.Background(), tg, req)
	if err != nil {
		t.Fatal(err)
	}
	return dialectDrain(t, st), got.last(t)
}

func TestDialectReasoningStream(t *testing.T) {
	events := dialectEvents(
		`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"a"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"reasoning":"b"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"reasoning":{"summary":"x"},"content":"c"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":"d","content":"e"},"finish_reason":"stop"}]}`,
		`[DONE]`)
	chunks, _ := dialectStream(t, core.Dialect{}, dialectHi(""), events)
	want := [][]core.ContentPart{
		{{Type: core.PartThinking, Text: "a"}},
		{{Type: core.PartThinking, Text: "b"}},
		{{Type: core.PartText, Text: "c"}},
		{{Type: core.PartThinking, Text: "d"}, {Type: core.PartText, Text: "e"}},
	}
	if len(chunks) != len(want) {
		t.Fatalf("%d chunks, want %d", len(chunks), len(want))
	}
	for i, c := range chunks {
		if !reflect.DeepEqual(c.Content, want[i]) {
			t.Errorf("chunk %d: %+v, want %+v", i, c.Content, want[i])
		}
	}
	if chunks[3].FinishReason != "stop" {
		t.Errorf("finish = %q", chunks[3].FinishReason)
	}
}

func TestDialectCountedStreamUsage(t *testing.T) {
	// 41 bytes of request text: the system prompt (14) and the user's text (27). The image and the assistant's
	// thinking part are not text and count nothing.
	req := &core.Request{System: []core.ContentPart{{Type: core.PartText, Text: "You are brief."}}, Messages: []core.Message{
		{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "What is the capital of Peru"},
			{Type: core.PartImage, ImageURL: "https://example.com/a.png"}}},
	}}
	// 13 bytes of text and 8 of reasoning.
	stream := []string{
		`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"hmm"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":" Peru"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"The city"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"content":" Lima"},"finish_reason":"stop"}]}`,
	}
	none := core.Dialect{StreamUsage: core.DialectNone}
	want := &core.Usage{InputTokens: 11, OutputTokens: 4, ReasoningTokens: 2, UnitsCounted: true}
	for name, events := range map[string]string{
		"ends with [DONE]":                    dialectEvents(append(stream, `[DONE]`)...),
		"the body ends after a finish reason": dialectEvents(stream...),
	} {
		chunks, sent := dialectStream(t, none, req, events)
		if len(chunks) != len(stream)+1 {
			t.Fatalf("%s: %d chunks", name, len(chunks))
		}
		for _, c := range chunks[:len(stream)] {
			if c.Usage != nil {
				t.Errorf("%s: a vendor chunk carries usage %+v", name, c.Usage)
			}
		}
		if last := chunks[len(stream)]; !reflect.DeepEqual(last, &core.Chunk{Usage: want}) {
			t.Errorf("%s: last chunk %+v, usage %+v; want only %+v", name, last, last.Usage, want)
		}
		if strings.Contains(string(sent), "stream_options") {
			t.Errorf("%s: sent %s", name, sent)
		}
	}

	// With no reasoning text, ReasoningTokens is 0.
	chunks, _ := dialectStream(t, none, req, dialectEvents(stream[2], stream[3], `[DONE]`))
	if u := chunks[len(chunks)-1].Usage; !reflect.DeepEqual(u, &core.Usage{InputTokens: 11, OutputTokens: 4, UnitsCounted: true}) {
		t.Errorf("no reasoning: usage %+v", u)
	}

	// A stream that answers only a tool call counts its name and arguments as output: 8 and 12 bytes, 5 tokens.
	tool := dialectEvents(
		`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1",`+
			`"type":"function","function":{"name":"get_city","arguments":""}}]},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":\"Peru\"}"}}]},`+
			`"finish_reason":"tool_calls"}]}`,
		`[DONE]`)
	chunks, _ = dialectStream(t, none, req, tool)
	if u := chunks[len(chunks)-1].Usage; !reflect.DeepEqual(u, &core.Usage{InputTokens: 11, OutputTokens: 5, UnitsCounted: true}) {
		t.Errorf("a tool call: usage %+v", u)
	}

	// A host that sends usage anyway: that usage comes through, and nothing is counted.
	usage := `{"id":"c1","choices":[],"usage":{"prompt_tokens":30,"completion_tokens":9,"total_tokens":39}}`
	chunks, _ = dialectStream(t, none, req, dialectEvents(append(stream, usage, `[DONE]`)...))
	if len(chunks) != len(stream)+1 {
		t.Fatalf("usage sent: %d chunks", len(chunks))
	}
	if u := chunks[len(stream)].Usage; u == nil || u.InputTokens != 30 || u.OutputTokens != 9 || u.UnitsCounted {
		t.Errorf("usage sent: %+v", u)
	}

	// The default dialect counts nothing: a stream with no usage chunk ends with no usage, as before dialects.
	for _, d := range []core.Dialect{{}, {StreamUsage: core.DialectAlways}} {
		chunks, _ = dialectStream(t, d, req, dialectEvents(append(stream, `[DONE]`)...))
		if len(chunks) != len(stream) {
			t.Errorf("dialect %+v: %d chunks, want %d", d, len(chunks), len(stream))
		}
		for _, c := range chunks {
			if c.Usage != nil {
				t.Errorf("dialect %+v: usage %+v", d, c.Usage)
			}
		}
	}
}

func TestDialectStreamCost(t *testing.T) {
	events := dialectEvents(
		`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
		`{"id":"c1","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5,"cost":0.5}}`,
		`[DONE]`)
	for name, c := range map[string]struct {
		dialect core.Dialect
		want    *float64
	}{
		"openrouter":                {core.Dialect{CostField: core.DialectOpenRouter}, func() *float64 { v := 0.5; return &v }()},
		"openrouter, usage unasked": {core.Dialect{CostField: core.DialectOpenRouter, StreamUsage: core.DialectAlways}, func() *float64 { v := 0.5; return &v }()},
		"no dialect":                {core.Dialect{}, nil},
	} {
		chunks, sent := dialectStream(t, c.dialect, dialectHi(""), events)
		if len(chunks) != 2 || chunks[1].Usage == nil || chunks[1].Usage.InputTokens != 3 {
			t.Fatalf("%s: chunks %+v", name, chunks)
		}
		if got := chunks[1].Usage.VendorCostUSD; (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: VendorCostUSD %v, want %v", name, got, c.want)
		}
		var body map[string]any
		_ = json.Unmarshal(sent, &body)
		if _, asked := body["usage"]; asked != (c.dialect.CostField != "") {
			t.Errorf("%s: sent %s", name, sent)
		}
	}
}

// TestDialectCallerThinkingNeverSent: an OpenAI-format caller's own thinking fields are never sent. A model that
// declares no levels (the level unset) gets none in any dialect, and one with a level gets only the field its
// dialect writes. Other Extra fields still go.
func TestDialectCallerThinkingNeverSent(t *testing.T) {
	extra := map[string]json.RawMessage{"seed": json.RawMessage(`7`), "reasoning_effort": json.RawMessage(`"high"`),
		"reasoning": json.RawMessage(`{"effort":"high"}`), "thinking": json.RawMessage(`{"type":"enabled"}`),
		"enable_thinking": json.RawMessage(`true`), "chat_template_kwargs": json.RawMessage(`{"enable_thinking":true}`)}
	forms := []string{"", core.DialectReasoningEffort, core.DialectReasoning, core.DialectThinkingType,
		core.DialectEnableThinking, core.DialectChatTemplateKwargs, core.DialectNone}
	for _, form := range forms {
		tg := core.Target{VendorModel: "m", Dialect: core.Dialect{Thinking: form}}
		req := dialectHi(core.ThinkingUnset)
		req.Format, req.Extra = "openai", extra
		b, err := EncodeRequest(req, tg)
		if err != nil {
			t.Fatal(err)
		}
		dialectSame(t, "form "+form+", no levels", b, `{"model":"m","messages":[{"role":"user","content":"hi"}],"seed":7}`)
		b, err = encodeStreamRequest(req, tg)
		if err != nil {
			t.Fatal(err)
		}
		var top map[string]json.RawMessage
		_ = json.Unmarshal(b, &top)
		for _, k := range thinkingKeys {
			if _, ok := top[k]; ok {
				t.Errorf("form %s, no levels, stream: sent %s in %s", form, k, b)
			}
		}

		req.Thinking = core.ThinkingLow
		b, _ = EncodeRequest(req, tg)
		want, _ := EncodeRequest(&core.Request{Format: "openai", Thinking: core.ThinkingLow, Messages: req.Messages,
			Extra: map[string]json.RawMessage{"seed": json.RawMessage(`7`)}}, tg)
		dialectSame(t, "form "+form+", level low", b, string(want))
	}
}

// TestDialectExtraBodyNeverWins: a caller's Extra never replaces a field a dialect wrote, and tenancy's ExtraBody
// that sets one to another value is refused with kind privacy, nothing sent: neither value would keep both the
// claim and the request.
func TestDialectExtraBodyNeverWins(t *testing.T) {
	req := dialectHi(core.ThinkingNone)
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"enable_thinking": json.RawMessage(`true`), "usage": json.RawMessage(`{"include":false}`)}
	tg := core.Target{VendorModel: "m", Dialect: core.Dialect{Thinking: core.DialectEnableThinking, CostField: core.DialectOpenRouter},
		ExtraBody: map[string]json.RawMessage{"usage": json.RawMessage(`{"include":true}`), "zdr": json.RawMessage(`true`)}}
	b, err := EncodeRequest(req, tg)
	if err != nil {
		t.Fatal(err)
	}
	dialectSame(t, "enable_thinking", b, `{"model":"m","messages":[{"role":"user","content":"hi"}],"enable_thinking":false,`+
		`"usage":{"include":true},"zdr":true}`)

	for _, claim := range []map[string]json.RawMessage{{"enable_thinking": json.RawMessage(`true`)}, {"usage": json.RawMessage(`{"include":false}`)}} {
		tg.ExtraBody = claim
		if _, err := EncodeRequest(req, tg); !privacyRefused(err) {
			t.Errorf("claim %s: %v, want a privacy refusal, not sent", claim, err)
		}
	}
	tg.Dialect.Thinking = core.DialectThinkingType
	tg.ExtraBody = map[string]json.RawMessage{"thinking": json.RawMessage(`{"type":"enabled"}`)}
	req.Extra = nil
	if _, err := EncodeRequest(req, tg); !privacyRefused(err) {
		t.Errorf("thinking_type: %v, want a privacy refusal, not sent", err)
	}
}

// privacyRefused reports whether err is a claim's refusal: kind privacy, NotSent.
func privacyRefused(err error) bool {
	ve, ok := errors.AsType[*core.VendorError](err)
	return ok && ve.Kind == core.ErrPrivacy && ve.NotSent
}
