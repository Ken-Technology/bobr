// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// captured is one capture a recordCapturer took.
type captured struct {
	row      core.CallRow
	req, res []byte
}

// recordCapturer keeps every capture it is given and says it stored it.
type recordCapturer struct {
	mu  sync.Mutex
	got []captured
}

func (c *recordCapturer) Capture(_ context.Context, row core.CallRow, req, res []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, captured{row, req, res})
	return true
}

// keepStore is a store with no database that keeps the rows it takes.
type keepStore struct {
	memStore
	rows []core.CallRow
}

func (s *keepStore) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	s.rows = append(s.rows, rows...)
	return s.memStore.InsertCalls(ctx, rows)
}

// captureOne posts one chat span with extra attributes to an ingester with no database and returns the
// capture it made, decoded; it fails the test when there is not exactly one.
func captureOne(t *testing.T, extra ...*commonpb.KeyValue) (core.Request, core.Response) {
	t.Helper()
	c := &recordCapturer{}
	in := otlp.New(&keepStore{}, (*snapshotOf)(&core.Snapshot{Project: "demo"}), c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	if out := memIngest(in, export(t, chatSpan(0, extra...))); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	if len(c.got) != 1 {
		t.Fatalf("%d captures, want 1", len(c.got))
	}
	return decodeCapture(t, c.got[0].req, c.got[0].res)
}

func decodeCapture(t *testing.T, req, res []byte) (core.Request, core.Response) {
	t.Helper()
	var r core.Request
	var s core.Response
	if req != nil {
		if err := json.Unmarshal(req, &r); err != nil {
			t.Fatalf("request %q: %v", req, err)
		}
	}
	if res != nil {
		if err := json.Unmarshal(res, &s); err != nil {
			t.Fatalf("response %q: %v", res, err)
		}
	}
	return r, s
}

func textPart(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

func textMsg(role core.Role, texts ...string) core.Message {
	m := core.Message{Role: role}
	for _, s := range texts {
		m.Content = append(m.Content, textPart(s))
	}
	return m
}

// registerIndexed adds a family that reads OpenInference's indexed input messages, so the test does not
// depend on which families are registered.
var registerIndexed = sync.OnceFunc(func() {
	otlp.Register(otlp.Family{Name: "test_indexed", Rank: 92, Text: []otlp.TextSource{{Attr: "llm.input_messages",
		Side: "input", Shape: otlp.TextIndexed, RoleKey: "message.role", ContentKey: "message.content"}}})
})

// Each shape a family writes messages in becomes bobr's request and response; a part that is not text is skipped.
func TestTextsShapes(t *testing.T) {
	registerIndexed()

	// The GenAI parts shape, as genai-chat.json writes it.
	c := &recordCapturer{}
	in := otlp.New(&keepStore{}, (*snapshotOf)(&core.Snapshot{Project: "demo"}), c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	if out := in.Ingest(context.Background(), core.IngestInput{Project: "demo", JSON: true, Body: fixture(t)}); out.Status != http.StatusOK {
		t.Fatalf("fixture: %+v", out)
	}
	if len(c.got) != 1 {
		t.Fatalf("fixture: %d captures", len(c.got))
	}
	req, res := decodeCapture(t, c.got[0].req, c.got[0].res)
	if !reflect.DeepEqual(req, core.Request{Messages: []core.Message{textMsg(core.RoleUser, "Where is my order 1234?")}}) ||
		!reflect.DeepEqual(res.Content, []core.ContentPart{textPart("Order 1234 ships today.")}) || res.FinishReason != "stop" {
		t.Errorf("genai parts: %+v %+v", req, res)
	}

	for _, tc := range []struct {
		name   string
		attrs  []*commonpb.KeyValue
		want   core.Request
		output []core.ContentPart
	}{
		{"openai", []*commonpb.KeyValue{attr("gen_ai.input.messages", `[{"role":"user","content":"hi"}]`)},
			core.Request{Messages: []core.Message{textMsg(core.RoleUser, "hi")}}, nil},
		{"messages object", []*commonpb.KeyValue{attr("gen_ai.input.messages",
			`{"messages":[{"role":"developer","content":"Be brief."},{"role":"user","content":"hello"},{"role":"assistant","content":"hey"},{"role":"critic","content":"ok"},{"role":"model","content":"noted"}]}`)},
			core.Request{System: []core.ContentPart{textPart("Be brief.")},
				Messages: []core.Message{textMsg(core.RoleUser, "hello"), textMsg(core.RoleAssistant, "hey"), textMsg(core.RoleUser, "ok"),
					textMsg(core.RoleAssistant, "noted")}}, nil},
		{"plain string", []*commonpb.KeyValue{attr("gen_ai.input.messages", `"just one question"`)},
			core.Request{Messages: []core.Message{textMsg(core.RoleUser, "just one question")}}, nil},
		{"indexed", []*commonpb.KeyValue{
			attr("llm.input_messages.0.message.role", "system"), attr("llm.input_messages.0.message.content", "You sort mail."),
			attr("llm.input_messages.1.message.role", "user"), attr("llm.input_messages.1.message.content", "Sort this note."),
			attr("llm.input_messages.3.message.role", "user"), attr("llm.input_messages.3.message.content", "after a gap")},
			core.Request{System: []core.ContentPart{textPart("You sort mail.")}, Messages: []core.Message{textMsg(core.RoleUser, "Sort this note.")}}, nil},
		{"system instructions", []*commonpb.KeyValue{
			attr("gen_ai.system_instructions", `[{"type":"text","content":"You help in a shop."}]`),
			attr("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"look"},{"type":"blob","modality":"image","content":"aGk="}]}]`),
			attr("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"tool_call","name":"find"},{"type":"text","content":"done"}],"finish_reason":"tool_call"}]`)},
			core.Request{System: []core.ContentPart{textPart("You help in a shop.")}, Messages: []core.Message{textMsg(core.RoleUser, "look")}},
			[]core.ContentPart{textPart("done")}},
		{"openai parts", []*commonpb.KeyValue{attr("gen_ai.input.messages",
			`[{"role":"user","content":[{"type":"text","text":"what is this"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]`)},
			core.Request{Messages: []core.Message{textMsg(core.RoleUser, "what is this")}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, res := captureOne(t, tc.attrs...)
			if !reflect.DeepEqual(req, tc.want) || !reflect.DeepEqual(res.Content, tc.output) {
				t.Errorf("request %+v response %+v, want %+v %+v", req, res, tc.want, tc.output)
			}
		})
	}

	// A span with only system text still has a list of messages: the call detail shows turns only with one.
	c = &recordCapturer{}
	in = otlp.New(&keepStore{}, (*snapshotOf)(&core.Snapshot{Project: "demo"}), c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	if out := memIngest(in, export(t, chatSpan(0, attr("gen_ai.system_instructions", `[{"type":"text","content":"Be kind."}]`)))); out.Status != http.StatusOK {
		t.Fatalf("system only: %+v", out)
	}
	if len(c.got) != 1 {
		t.Fatalf("system only: %d captures", len(c.got))
	}
	if got := string(c.got[0].req); got != `{"system":[{"type":"text","text":"Be kind."}],"messages":[]}` {
		t.Errorf("system only: request %s", got)
	}

	// A span whose text does not parse, or holds no text part, makes no capture.
	c = &recordCapturer{}
	in = otlp.New(&keepStore{}, (*snapshotOf)(&core.Snapshot{Project: "demo"}), c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	if out := memIngest(in, export(t, chatSpan(0, attr("gen_ai.input.messages", "[not json")),
		chatSpan(1, attr("gen_ai.input.messages", `[{"role":"user","content":[{"type":"image_url"}]}]`)))); out.Status != http.StatusOK {
		t.Fatalf("no text: %+v", out)
	}
	if len(c.got) != 0 {
		t.Errorf("no text: %d captures", len(c.got))
	}
}

// Each side keeps at most 1 MiB of text: parts in order, the part past the limit cut at a character
// boundary, the rest dropped.
func TestTextCutAtOneMiB(t *testing.T) {
	const mib = 1 << 20
	textLen := func(req core.Request) (n int, valid bool) {
		valid = true
		for _, p := range req.System {
			n, valid = n+len(p.Text), valid && utf8.ValidString(p.Text)
		}
		for _, m := range req.Messages {
			for _, p := range m.Content {
				n, valid = n+len(p.Text), valid && utf8.ValidString(p.Text)
			}
		}
		return n, valid
	}
	messages := func(texts ...string) string {
		var list []map[string]string
		for _, s := range texts {
			list = append(list, map[string]string{"role": "user", "content": s})
		}
		b, _ := json.Marshal(list)
		return string(b)
	}

	// 1.5 MiB of text in three messages: the second is cut, the third dropped. The answer has its own 1 MiB.
	third := mib / 2
	req, res := captureOne(t, attr("gen_ai.input.messages", messages(strings.Repeat("a", third*2-10), strings.Repeat("b", third), "c")),
		attr("gen_ai.output.messages", messages(strings.Repeat("d", mib+100))))
	if n, _ := textLen(req); n != mib || len(req.Messages) != 2 || len(req.Messages[1].Content[0].Text) != mib-(third*2-10) {
		t.Errorf("request: %d bytes of text in %d messages, want 1,048,576 in 2", n, len(req.Messages))
	}
	if len(res.Content) != 1 || len(res.Content[0].Text) != mib {
		t.Errorf("response: %d parts", len(res.Content))
	}

	// The cut falls inside "é" (2 bytes): the text ends before it.
	req, _ = captureOne(t, attr("gen_ai.input.messages", messages(strings.Repeat("a", mib-1)+strings.Repeat("é", mib/4))))
	if n, valid := textLen(req); n != mib-1 || !valid {
		t.Errorf("multi-byte cut: %d bytes, valid UTF-8 %v; want 1,048,575", n, valid)
	}

	// 1 MiB of newlines is 2 MiB of JSON: the text is cut further so the request fits the capture writer's
	// 2 MiB whole, and stays JSON the call detail reads as messages.
	c := &recordCapturer{}
	in := otlp.New(&keepStore{}, (*snapshotOf)(&core.Snapshot{Project: "demo"}), c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	if out := memIngest(in, export(t, chatSpan(0, attr("gen_ai.input.messages", messages(strings.Repeat("\n", mib)))))); out.Status != http.StatusOK {
		t.Fatalf("escaped text: %+v", out)
	}
	if len(c.got) != 1 {
		t.Fatalf("escaped text: %d captures", len(c.got))
	}
	if n := len(c.got[0].req); n > 2*mib {
		t.Errorf("escaped text: request %d bytes, want at most 2 MiB", n)
	}
	req, _ = decodeCapture(t, c.got[0].req, nil)
	if n, _ := textLen(req); n < mib-100 || n >= mib {
		t.Errorf("escaped text: %d bytes of text kept, want just under 1 MiB", n)
	}
}

// postFixture posts genai-chat.json, with old replaced by new, to an ingester on the server's store and
// capture writer that logs to log.
func postFixture(t *testing.T, srv *servertest.Server, log *slog.Logger, old, new string) {
	t.Helper()
	clk := &fixedClock{t: spanStart}
	in := otlp.New(srv.Store, srv.Parts.Registry, srv.Parts.Capturer, clk, log, otlp.Options{})
	body := fixture(t)
	if old != "" {
		body = bytes.ReplaceAll(body, []byte(old), []byte(new))
	}
	if out := ingest(in, srv, body, true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	srv.Settle(t)
}

// readCapture is the capture of a call opened by the server's capture writer.
func readCapture(t *testing.T, srv *servertest.Server, callID string) (req, res []byte, err error) {
	t.Helper()
	w, ok := srv.Parts.Capturer.(*capture.Writer)
	if !ok {
		t.Fatalf("the server's capturer is a %T", srv.Parts.Capturer)
	}
	req, res, _, err = w.Read(context.Background(), srv.Project, callID)
	return req, res, err
}

// The fixture's messages are stored as the row's capture, as a request and a response the call detail shows.
func TestIngestCapturesText(t *testing.T) {
	srv := slice(t)
	postFixture(t, srv, slog.New(slog.DiscardHandler), "", "")
	rows := otelRows(t, srv)
	if len(rows) != 1 || !rows[0].HasCapture {
		t.Fatalf("rows: %+v", rows)
	}
	reqText, resText, err := readCapture(t, srv, rows[0].CallID)
	if err != nil {
		t.Fatal(err)
	}
	req, res := decodeCapture(t, reqText, resText)
	if len(req.Messages) != 1 || req.Messages[0].Role != core.RoleUser || len(req.Messages[0].Content) != 1 ||
		req.Messages[0].Content[0].Text != "Where is my order 1234?" {
		t.Errorf("request: %s", reqText)
	}
	if len(res.Content) != 1 || res.Content[0].Text != "Order 1234 ships today." || res.FinishReason != "stop" {
		t.Errorf("response: %s", resText)
	}
}

// Capture follows the settings: the project's defaults for an unknown operation, the registered
// operation's own settings over them.
func TestIngestCaptureSettings(t *testing.T) {
	srv := slice(t)
	patch := func(path, body string) {
		t.Helper()
		if resp, out := srv.Do(t, "PATCH", path, body, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, out)
		}
		refresh(t, srv)
	}
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	post := func(i int) core.CallRow {
		t.Helper()
		sp := chatSpan(i, attr("gen_ai.input.messages", fmt.Sprintf(`[{"role":"user","content":"question %d"}]`, i)))
		sp.TraceId = bytes.Repeat([]byte{byte(0x60 + i)}, 16) // a trace each: a trace stored with capture off stays off
		if out := ingest(in, srv, export(t, sp), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
			t.Fatalf("post %d: %+v", i, out)
		}
		srv.Settle(t)
		for _, r := range otelRows(t, srv) {
			if strings.HasSuffix(r.ExternalID, fmt.Sprintf(":%016x", i+1)) {
				return r
			}
		}
		t.Fatalf("no row for span %d", i)
		return core.CallRow{}
	}
	stored := func(r core.CallRow) bool {
		t.Helper()
		_, _, err := readCapture(t, srv, r.CallID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			t.Fatal(err)
		}
		if (err == nil) != r.HasCapture {
			t.Fatalf("has_capture %v, capture read: %v", r.HasCapture, err)
		}
		return err == nil
	}

	patch("/admin/v1/objects/settings/project", `{"patch":{"defaults":{"capture":false}}}`)
	if r := post(0); r.Operation != "shop-api.chat" || stored(r) {
		t.Errorf("capture off in the defaults, unknown operation: %+v", r)
	}

	patch("/admin/v1/objects/settings/project", `{"patch":{"defaults":{"capture":true}}}`)
	srv.MustCLI(t, "op", "add", "shop-api.chat", "--group", "support", "--model", "small-1")
	patch("/admin/v1/objects/operation/shop-api.chat", `{"patch":{"settings":{"capture":false}}}`)
	if r := post(1); stored(r) {
		t.Errorf("capture off on the operation: %+v", r)
	}

	patch("/admin/v1/objects/operation/shop-api.chat", `{"patch":{"settings":{"capture":true}}}`)
	if r := post(2); !stored(r) {
		t.Errorf("capture on: %+v", r)
	}
}

// lineLog keeps every log line, with its attributes, as text.
type lineLog struct {
	mu    *sync.Mutex
	lines *[]string
	attrs []slog.Attr
}

func newLineLog() lineLog { return lineLog{mu: &sync.Mutex{}, lines: &[]string{}} }

func (lineLog) Enabled(context.Context, slog.Level) bool { return true }

func (h lineLog) Handle(_ context.Context, r slog.Record) error {
	line := r.Message
	for _, a := range h.attrs {
		line += " " + a.String()
	}
	r.Attrs(func(a slog.Attr) bool {
		line += " " + a.String()
		return true
	})
	h.mu.Lock()
	*h.lines = append(*h.lines, line)
	h.mu.Unlock()
	return nil
}

func (h lineLog) WithAttrs(as []slog.Attr) slog.Handler {
	h.attrs = append(append([]slog.Attr(nil), h.attrs...), as...)
	return h
}

func (h lineLog) WithGroup(string) slog.Handler { return h }

// A sensitive operation's text is stored nowhere: not in the row, not as a capture, not in a log line;
// the span is counted text_dropped_sensitive.
func TestIngestSensitiveDropsText(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "op", "add", "shop-api.chat", "--group", "support", "--model", "small-1", "--sensitive")
	refresh(t, srv)
	log := newLineLog()
	const secret = "ingest secret 7731"
	postFixture(t, srv, slog.New(log), "Where is my order 1234?", secret)

	rows := otelRows(t, srv)
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	r := rows[0]
	if r.HasCapture || !r.Sensitive || r.Operation != "shop-api.chat" {
		t.Errorf("row: %+v", r)
	}
	got := stats(t, srv, spanStart)
	if got["text_dropped_sensitive"] != 1 || got["accepted"] != 1 {
		t.Errorf("counts %v, want text_dropped_sensitive 1 and accepted 1", got)
	}
	var row string
	if err := srv.Store.Pool().QueryRow(context.Background(),
		`SELECT to_jsonb(c)::text FROM calls c WHERE project = $1 AND id = $2`, srv.Project, r.ID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	// The whole text, not its digits: the row holds UUIDs and times, and one of them can hold 7731.
	if strings.Contains(row, secret) {
		t.Errorf("the text is in the row: %s", row)
	}
	if _, _, err := srv.Store.GetCapture(context.Background(), srv.Project, r.CallID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("capture: %v, want not found", err)
	}
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM captures WHERE project = $1`, srv.Project).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d captures in the project (%v)", n, err)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	for _, line := range *log.lines {
		if strings.Contains(line, secret) {
			t.Errorf("the text is in a log line: %s", line)
		}
	}
}

// brokenRegistry is a registry that reads no snapshot, as when the database does not answer.
type brokenRegistry struct{}

func (brokenRegistry) Snapshot(string) (*core.Snapshot, error) {
	return nil, errors.New("registry: the database did not answer")
}

// When the registry cannot be read the operation may be sensitive: the span's text is stored nowhere, the row
// is sensitive, and the span is counted text_dropped_sensitive.
func TestIngestUnreadableRegistryDropsText(t *testing.T) {
	c := &recordCapturer{}
	st := &keepStore{}
	in := otlp.New(st, brokenRegistry{}, c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	sp := chatSpan(0, attr("gen_ai.input.messages", `[{"role":"user","content":"card 4242 secret"}]`))
	if out := memIngest(in, export(t, sp)); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	if len(c.got) != 0 {
		t.Errorf("%d captures, want none", len(c.got))
	}
	if len(st.rows) != 1 || !st.rows[0].Sensitive || st.rows[0].HasCapture {
		t.Errorf("rows: %+v", st.rows)
	}
	if st.stats["text_dropped_sensitive"] != 1 || st.stats["accepted"] != 1 {
		t.Errorf("counts %v, want text_dropped_sensitive 1 and accepted 1", st.stats)
	}
}

// An override that matches the row's tenant turns capture off for it, as the gateway applies overrides; a
// narrower one turns it on again, and another tenant is not touched. Each call is a trace of its own: capture off
// for one span of a trace holds for the whole trace.
func TestCaptureOverrides(t *testing.T) {
	off, on := false, true
	snap := &core.Snapshot{Project: "demo", Overrides: []core.OverrideSpec{
		{Tenant: "tenant-a", Settings: core.Settings{Capture: &off}},
		{Tenant: "tenant-b", Settings: core.Settings{Capture: &off}},
		{Tenant: "tenant-b", Operation: "shop-api.chat", Settings: core.Settings{Capture: &on}},
	}}
	c := &recordCapturer{}
	in := otlp.New(&keepStore{}, (*snapshotOf)(snap), c, &fixedClock{t: spanStart}, slog.New(slog.DiscardHandler), otlp.Options{})
	text := attr("gen_ai.input.messages", `[{"role":"user","content":"hello"}]`)
	spans := []*tracepb.Span{chatSpan(0, text, attr("bobr.tenant", "tenant-a")),
		chatSpan(1, text, attr("bobr.tenant", "tenant-b")), chatSpan(2, text, attr("bobr.tenant", "tenant-c"))}
	for i, sp := range spans {
		sp.TraceId = bytes.Repeat([]byte{byte(0x60 + i)}, 16)
	}
	if out := memIngest(in, export(t, spans...)); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	var tenants []string
	for _, g := range c.got {
		tenants = append(tenants, g.row.Tenant)
	}
	slices.Sort(tenants)
	if !slices.Equal(tenants, []string{"tenant-b", "tenant-c"}) {
		t.Errorf("captured tenants %v, want tenant-b and tenant-c", tenants)
	}
}
