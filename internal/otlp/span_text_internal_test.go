// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/traces"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The stored shape, the cut and the media limits on spans built by hand. The tests through the ingester and
// Postgres are in span_text_test.go.

func strAttr(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// tspan is a span with resource and own attributes and its OTLP span.
func tspan(resource, own Attrs, raw *tracepb.Span) *spanIn {
	if raw == nil {
		raw = &tracepb.Span{}
	}
	return &spanIn{span: &Span{TraceID: ruleTrace, SpanID: "5d000000000000aa"}, raw: raw, resource: resource, own: own}
}

// wantJSON checks that got is the JSON want, with keys in any order.
func wantJSON(t *testing.T, what string, got any, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(marshal(got), &g); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s: %s\nwant %s", what, marshal(got), want)
	}
}

// Each side is keyed by the attribute names found on it, values parsed as JSON when they are JSON; the output
// holds the status message and the exception events.
func TestSpanTextShape(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC)
	raw := &tracepb.Span{Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "bad"},
		Events: []*tracepb.Span_Event{
			{Name: "gen_ai.choice", TimeUnixNano: uint64(at.UnixNano()), Attributes: []*commonpb.KeyValue{strAttr("x", "y")}},
			{Name: "exception", TimeUnixNano: uint64(at.UnixNano()), Attributes: []*commonpb.KeyValue{
				strAttr("exception.type", "ValueError"), strAttr("exception.message", "boom"), strAttr("exception.stacktrace", "at x")}},
		}}
	s := tspan(Attrs{"service.name": "shop-agent"}, Attrs{
		"gen_ai.operation.name":       "execute_tool",
		"gen_ai.tool.call.arguments":  `{"order_id":"1234"}`,
		"gen_ai.retrieval.query.text": "shipping policy",
		"gen_ai.prompt.0.content":     "hi",
		"bobr.output":                 "",
	}, raw)
	tx, found := spanText(s)
	if !found {
		t.Fatal("no text")
	}
	wantJSON(t, "input", tx.Input,
		`{"gen_ai.tool.call.arguments":{"order_id":"1234"},"gen_ai.retrieval.query.text":"shipping policy","gen_ai.prompt.0.content":"hi"}`)
	wantJSON(t, "output", tx.Output,
		`{"status_message":"bad","exceptions":[{"type":"ValueError","message":"boom","stacktrace":"at x","time":"2026-01-01T00:00:01Z"}]}`)

	// Langfuse's status message stands in for an empty OTLP one; it is not text of its own.
	tx, found = spanText(tspan(Attrs{}, Attrs{"langfuse.observation.status_message": "lf bad"}, nil))
	if !found || len(tx.Input) != 0 {
		t.Fatalf("langfuse status: %v %+v", found, tx)
	}
	wantJSON(t, "langfuse status", tx.Output, `{"status_message":"lf bad"}`)

	// No text attribute, an empty one, no status message and no exception: no text.
	if tx, found := spanText(tspan(Attrs{"service.name": "shop-agent"}, Attrs{"gen_ai.operation.name": "chat", "bobr.input": ""},
		&tracepb.Span{Events: []*tracepb.Span_Event{{Name: "gen_ai.choice"}}})); found {
		t.Fatalf("a span with no text: %+v", tx)
	}

	// Only the span's own attributes are text: every span of a resource shares the resource's. A number keeps its
	// digits.
	tx, _ = spanText(tspan(Attrs{"bobr.input": "from the resource", "input.value": "r", "bobr.output": "r",
		"langfuse.observation.status_message": "r"}, Attrs{"bobr.input": "12345678901234567890"}, nil))
	if got := string(marshal(tx.Input)); got != `{"bobr.input":12345678901234567890}` || len(tx.Output) != 0 {
		t.Fatalf("input %s, output %s", got, marshal(tx.Output))
	}
	if tx, found := spanText(tspan(Attrs{"bobr.input": "from the resource"}, Attrs{}, nil)); found {
		t.Fatalf("resource text read: %+v", tx)
	}

	// A name longer than maxTextKey is not read: its base64 never reaches the capture.
	long := "gen_ai.prompt." + strings.Repeat("A", maxTextKey-len("gen_ai.prompt.")+1)
	tx, _ = spanText(tspan(Attrs{}, Attrs{long: "x", long[:maxTextKey]: "y"}, nil))
	if got := string(marshal(tx.Input)); got != `{"`+long[:maxTextKey]+`":"y"}` {
		t.Fatalf("a long name: %.200s", got)
	}

	// A name is measured as JSON writes it: one of control characters, 6 bytes each there, is not read, so 512
	// of them cannot push a side past maxTextSide.
	own := Attrs{"bobr.input": "kept"}
	for i := range maxAttrs {
		own[fmt.Sprintf("gen_ai.prompt.%d.", i)+strings.Repeat("\x01", 1000)] = "x"
	}
	tx, _ = spanText(tspan(Attrs{}, own, nil))
	if got := string(marshal(tx.Input)); got != `{"bobr.input":"kept"}` {
		t.Fatalf("names of control characters: %d bytes, %.200s", len(got), got)
	}
}

// textSide reads the table and every registered family's sources: a family's system side is input.
func TestTextSide(t *testing.T) {
	for name, want := range map[string]string{
		"bobr.input": "input", "gen_ai.system_instructions": "input", "gen_ai.prompt.3.content": "input", "gen_ai.prompt": "input",
		"llm.input_messages.0.message.content": "input", "ai.prompt": "input", "mlflow.spanInputs": "input",
		"traceloop.entity.input": "input", "langfuse.trace.input": "input", "input.value": "input",
		"gen_ai.completion.0.content": "output", "retrieval.documents.0.document.content": "output", "ai.toolCall.result": "output",
		"gen_ai.tool.call.result": "output", "langfuse.observation.output": "output", "mlflow.spanOutputs": "output",
		"gen_ai.operation.name": "", "langfuse.observation.status_message": "", "gen_ai.promptx": "", "retrieval.documents": "",
		"exception.message": "output", "ai.result.text": "output", "reranker.output_documents.0.document.content": "output",
		"llm.prompts.0": "input", "embedding.embeddings.0.embedding.text": "input", "embedding.embeddings.0.embedding.vector": "",
	} {
		if got := textSide(name); got != want {
			t.Errorf("textSide(%q) = %q, want %q", name, got, want)
		}
	}
	for _, f := range families() {
		for _, src := range f.Text {
			want := map[string]string{"system": "input", "input": "input", "output": "output"}[src.Side]
			if got := textSide(src.Attr); got != want {
				t.Errorf("family %s: textSide(%q) = %q, want %q", f.Name, src.Attr, got, want)
			}
			if got := textSide(src.Attr + ".0.x"); src.Shape == TextIndexed && got != want {
				t.Errorf("family %s: textSide(%q) = %q, want %q", f.Name, src.Attr+".0.x", got, want)
			}
		}
	}
}

// The names read as text and task 42's textAttr list stay equal (a security rule: a text name missing from
// textAttr would reach a span's attributes column; one missing here is text bobr loses). Langfuse's status
// message is text both ways, read as status_message.
func TestTextSourcesAreTextAttrs(t *testing.T) {
	for _, src := range spanTextSources {
		name := src.attr
		if src.prefix {
			name += "x"
		}
		if !textAttr(name) {
			t.Errorf("%q is read as text but passes textAttr", name)
		}
	}
	for _, f := range families() {
		for _, src := range f.Text {
			if !textAttr(src.Attr) || (src.Shape == TextIndexed && !textAttr(src.Attr+".0")) {
				t.Errorf("family %s: %q is read as text but passes textAttr", f.Name, src.Attr)
			}
		}
	}
	for _, name := range textNames {
		if textSide(name) == "" && name != "langfuse.observation.status_message" {
			t.Errorf("textAttr keeps %q out of the columns, but it is not read as text", name)
		}
	}
	for _, p := range textPrefixes {
		if textSide(p+"0.x") == "" {
			t.Errorf("textAttr keeps names starting %q out of the columns, but they are not read as text", p)
		}
	}
	if name := textEmbeddingPrefix + "0" + textEmbeddingSuffix; textSide(name) == "" {
		t.Errorf("textAttr keeps %q out of the columns, but it is not read as text", name)
	}
}

// The largest value is cut first, at a character boundary, until the side with "truncated": true fits; a side
// that fits is not touched.
func TestCutSide(t *testing.T) {
	big, small := strings.Repeat("a", 900<<10), strings.Repeat("b", 300<<10)
	side := map[string]any{"bobr.input": big, "input.value": small}
	if !cutSide(side, maxTextSide) {
		t.Fatal("not cut")
	}
	cut, _ := side["bobr.input"].(string)
	if n := len(marshal(side)); n > maxTextSide || side["truncated"] != true || side["input.value"] != small ||
		len(cut) == 0 || len(cut) >= len(big) || !strings.HasPrefix(big, cut) {
		t.Fatalf("cut to %d bytes: truncated %v, input.value whole %v, bobr.input %d bytes", n, side["truncated"],
			side["input.value"] == small, len(cut))
	}

	// A cut through a two-byte character ends before it.
	accents := strings.Repeat("é", 100)
	side = map[string]any{"x": accents}
	cutSide(side, 100)
	if got := side["x"].(string); got != strings.Repeat("é", 5) || !utf8.ValidString(got) {
		t.Fatalf("cut through a character: %q", got)
	}

	// A value that is not a string becomes the first bytes of its JSON text.
	side = map[string]any{"o": []any{strings.Repeat("c", 500)}, "s": "short"}
	cutSide(side, 200)
	if got, ok := side["o"].(string); !ok || !strings.HasPrefix(got, `["ccc`) || side["s"] != "short" || len(marshal(side)) > 200 {
		t.Fatalf("an array cut: %s", marshal(side))
	}

	// 512 values of 64 KiB: each value is marshaled about once, never the whole side once per cut. Measured in
	// bytes allocated, which no other test moves while this one runs: a cut that re-marshals the side each round
	// allocates over 1,000 times the side here, this one about 2 times. TotalAlloc counts the whole process, so
	// this test must stay sequential: no t.Parallel() here.
	side = map[string]any{}
	for i := range 512 {
		side[fmt.Sprintf("llm.input_messages.%d.message.content", i)] = strings.Repeat("m", 64<<10)
	}
	size := uint64(len(marshal(side)))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cut2 := cutSide(side, maxTextSide)
	runtime.ReadMemStats(&after)
	if n := len(marshal(side)); !cut2 || n > maxTextSide || n < maxTextSide-128<<10 || side["truncated"] != true {
		t.Fatalf("512 values: cut %v to %d bytes, truncated %v", cut2, n, side["truncated"])
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 20*size {
		t.Fatalf("512 values: the cut allocated %d MiB for a %d MiB side", alloc>>20, size>>20)
	}

	// A side under the limit, or at it without the key, is untouched.
	for _, limit := range []int{maxTextSide, len(marshal(map[string]any{"x": small}))} {
		side = map[string]any{"x": small}
		if cutSide(side, limit) || len(side) != 1 || side["x"] != small {
			t.Fatalf("limit %d: a side that fits was cut", limit)
		}
	}
}

// Keys of a JSON value that become one when their data URIs are replaced keep every value: the later one takes
// a number. (An attribute name is too short to hold a data URI.)
func TestMediaKeysDoNotCollide(t *testing.T) {
	in := New(nil, nil, nil, clockAt(time.Now()), slog.New(slog.DiscardHandler), Options{}) // no media box: no URI is kept
	a, b := dataURI(t, "image/png", 1536), dataURI(t, "image/png", 1536)
	obj := map[string]any{"img " + a: "a", "img " + b: "b", "img " + traces.MediaNotKept: "kept"}
	tx := core.SpanText{Input: map[string]any{"bobr.input": obj}}
	in.keepMedia(context.Background(), &core.Snapshot{}, &core.SpanRecord{Project: "demo"}, &tx)
	values := map[any]bool{}
	for _, v := range obj {
		values[v] = true
	}
	if len(obj) != 3 || !values["a"] || !values["b"] || obj["img "+traces.MediaNotKept] != "kept" {
		t.Fatalf("keys: %.300s", marshal(obj))
	}
	for _, k := range []string{"img " + traces.MediaNotKept + " (2)", "img " + traces.MediaNotKept + " (3)"} {
		if _, ok := obj[k]; !ok {
			t.Fatalf("no key %q: %.300s", k, marshal(obj))
		}
	}
}

// captureAll records the captures it takes.
type captureAll struct {
	mu   sync.Mutex
	rows []core.CallRow
	req  [][]byte
}

func (c *captureAll) Capture(_ context.Context, row core.CallRow, req, _ []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows, c.req = append(c.rows, row), append(c.req, req)
	return true
}

type clockAt time.Time

func (c clockAt) Now() time.Time { return time.Time(c) }

// dataURI is a data URI of n random bytes.
func dataURI(t *testing.T, typ string, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// The media limits, through keepSpanText on Postgres: 20 items a span, 10 MiB an item, base64 that decodes, and a
// media box; a URI not kept becomes [media not kept] and the text is still captured.
func TestMediaLimits(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(key, traces.MediaBoxPurpose)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	snap := &core.Snapshot{Project: "demo"}
	newIn := func(withBox bool) (*Ingester, *captureAll) {
		c := &captureAll{}
		in := New(st, nil, c, clockAt(now), slog.New(slog.DiscardHandler), Options{})
		if withBox {
			in.SetMediaBox(box)
		}
		return in, c
	}
	// keep posts one span whose bobr.input is text, and answers its captured input and its trace_media rows.
	keep := func(in *Ingester, c *captureAll, spanID, text string) (string, int) {
		t.Helper()
		rec := &core.SpanRecord{ID: core.NewID(), Project: "demo", TraceID: ruleTrace, SpanID: spanID}
		s := tspan(Attrs{}, Attrs{"bobr.input": text}, nil)
		if has, dropped := in.keepSpanText(ctx, snap, s, rec); !has || dropped {
			t.Fatalf("span %s: has text %v, dropped %v", spanID, has, dropped)
		}
		if len(c.rows) != 1 || c.rows[0].CallID != rec.ID || c.rows[0].ID != rec.ID || c.rows[0].Project != "demo" {
			t.Fatalf("span %s: captures %+v", spanID, c.rows)
		}
		var n int
		if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM trace_media WHERE project = 'demo' AND span_id = $1`, spanID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		var input struct {
			Value any `json:"bobr.input"`
		}
		if err := json.Unmarshal(c.req[0], &input); err != nil {
			t.Fatalf("span %s: %v: %s", spanID, err, c.req[0])
		}
		if s, ok := input.Value.(string); ok {
			return s, n
		}
		return string(marshal(input.Value)), n
	}

	// 21 different items in one span: the first 20 are kept, the 21st is not.
	var uris []string
	for range 21 {
		uris = append(uris, dataURI(t, "image/png", 1536))
	}
	in, c := newIn(true)
	got, rows := keep(in, c, "5d00000000000021", strings.Join(uris, "\n"))
	parts := strings.Split(got, "\n")
	if rows != traces.MediaMaxPerSpan || len(parts) != 21 || parts[20] != traces.MediaNotKept || strings.Contains(got, "base64,") {
		t.Fatalf("21 items: %d rows, text %.300s", rows, got)
	}
	for i, p := range parts[:20] {
		if !strings.HasPrefix(p, "@@@bobrMedia:type=image/png|id=") {
			t.Fatalf("item %d: %q", i, p)
		}
	}

	// An item of exactly 10 MiB is kept; one byte more is not; base64 that does not decode is not.
	exact := dataURI(t, "application/octet-stream", traces.MediaMaxBytes)
	in, c = newIn(true)
	if got, rows := keep(in, c, "5d000000000000a1", "x "+exact+" y"); rows != 1 || !strings.HasPrefix(got, "x @@@bobrMedia:type=application/octet-stream|id=") {
		t.Fatalf("10 MiB: %d rows, %.200s", rows, got)
	}
	over := dataURI(t, "application/octet-stream", traces.MediaMaxBytes+1)
	in, c = newIn(true)
	if got, rows := keep(in, c, "5d000000000000a2", "x "+over+" y"); rows != 0 || got != "x "+traces.MediaNotKept+" y" {
		t.Fatalf("over 10 MiB: %d rows, %.200s", rows, got)
	}
	in, c = newIn(true)
	if got, rows := keep(in, c, "5d000000000000a3", "data:image/png;base64,"+strings.Repeat("A", 2001)); rows != 0 || got != traces.MediaNotKept {
		t.Fatalf("bad base64: %d rows, %.200s", rows, got)
	}

	// A data URI in an object key is media too; Langfuse's tokens are kept as written.
	lf := "@@@langfuseMedia:type=image/png|id=lf-1|source=bytes@@@"
	in, c = newIn(true)
	got, rows = keep(in, c, "5d000000000000a5", fmt.Sprintf(`{%q:%q}`, dataURI(t, "image/png", 1536), lf))
	if rows != 1 || !strings.HasPrefix(got, `{"@@@bobrMedia:type=image/png|id=`) || !strings.HasSuffix(got, `@@@":"`+lf+`"}`) ||
		strings.Contains(got, "base64,") {
		t.Fatalf("a key and a Langfuse token: %d rows, %.300s", rows, got)
	}

	// No capture writer: nothing stored, no media either (a new item: an item another span stored keeps its span id).
	in = New(st, nil, nil, clockAt(now), slog.New(slog.DiscardHandler), Options{})
	in.SetMediaBox(box)
	rec := &core.SpanRecord{ID: core.NewID(), Project: "demo", TraceID: ruleTrace, SpanID: "5d000000000000a6"}
	if has, dropped := in.keepSpanText(ctx, snap, tspan(Attrs{}, Attrs{"bobr.input": dataURI(t, "image/png", 1536)}, nil), rec); has || dropped {
		t.Fatalf("no capture writer: has text %v, dropped %v", has, dropped)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM trace_media WHERE project = 'demo' AND span_id = '5d000000000000a6'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("no capture writer: %d media rows, %v", n, err)
	}

	// No media box: no row, and the text is still captured.
	in, c = newIn(false)
	if got, rows := keep(in, c, "5d000000000000a4", fmt.Sprintf(`{"image":%q,"note":"kept"}`, uris[0])); rows != 0 ||
		!bytes.Contains(c.req[0], []byte(`"note":"kept"`)) || !strings.Contains(string(c.req[0]), traces.MediaNotKept) {
		t.Fatalf("no box: %d rows, %s %.200s", rows, c.req[0], got)
	}
}
