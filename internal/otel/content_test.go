// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeCaptures holds the capture of testCall in project demo. With late, Read answers ErrNotFound until Flush
// is called; with never, it always does, and Flush waits for its context. With hang, Read waits for its context,
// as a store whose connection hangs does, or 5 seconds when the context has no deadline. Each Read and Flush
// notes how long its context had left.
type fakeCaptures struct {
	mu                sync.Mutex
	req, resp         []byte
	truncated         bool
	late, never, hang bool
	flushed           bool
	reads             int
	deadlineless      bool          // a Read or Flush got a context with no deadline
	mostLeft          time.Duration // the longest any Read's or Flush's context had left
}

// note keeps how long ctx has left. The caller holds f.mu.
func (f *fakeCaptures) note(ctx context.Context) {
	if dl, ok := ctx.Deadline(); ok {
		f.mostLeft = max(f.mostLeft, time.Until(dl))
	} else {
		f.deadlineless = true
	}
}

// left returns the longest any Read's or Flush's context had left, and false when one had no deadline.
func (f *fakeCaptures) left() (time.Duration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mostLeft, !f.deadlineless
}

func (f *fakeCaptures) Read(ctx context.Context, project, callID string) ([]byte, []byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	f.note(ctx)
	if f.hang {
		select {
		case <-ctx.Done():
			return nil, nil, false, ctx.Err()
		case <-time.After(5 * time.Second):
			return nil, nil, false, errors.New("the read had no deadline")
		}
	}
	if project != "demo" || callID != testCall || f.never || f.late && !f.flushed {
		return nil, nil, false, core.Errorf(core.ErrNotFound, "no capture of call %s", callID)
	}
	return f.req, f.resp, f.truncated, nil
}

func (f *fakeCaptures) Flush(ctx context.Context) error {
	f.mu.Lock()
	f.flushed = true
	f.note(ctx)
	never := f.never
	f.mu.Unlock()
	if never {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (f *fakeCaptures) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func newCaptures(t *testing.T, req core.Request, resp core.Response) *fakeCaptures {
	t.Helper()
	rq, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeCaptures{req: rq, resp: rs}
}

func text(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

// supportCapture is a request with system instructions, a user text, an assistant tool call and its result, and
// an answer with reasoning and text.
func supportCapture(t *testing.T) *fakeCaptures {
	return newCaptures(t, core.Request{
		System: []core.ContentPart{text("You are a support agent.")},
		Messages: []core.Message{
			{Role: core.RoleSystem, Content: []core.ContentPart{text("Answer briefly.")}},
			{Role: core.RoleUser, Content: []core.ContentPart{text("Where is order 42?")}},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "find_order", Arguments: json.RawMessage(`{"order": 42}`)}}},
			{Role: core.RoleTool, ToolCallID: "call_1", Content: []core.ContentPart{text("shipped")}},
		},
	}, core.Response{
		Content:      []core.ContentPart{{Type: core.PartThinking, Text: "Look it up."}, text("Your order <42> shipped.")},
		FinishReason: "stop",
	})
}

const (
	wantSystem = `[{"type":"text","content":"You are a support agent."},{"type":"text","content":"Answer briefly."}]`
	wantInput  = `[{"role":"user","parts":[{"type":"text","content":"Where is order 42?"}]},` +
		`{"role":"assistant","parts":[{"type":"tool_call","id":"call_1","name":"find_order","arguments":{"order":42}}]},` +
		`{"role":"tool","parts":[{"type":"tool_call_response","id":"call_1","response":"shipped"}]}]`
	wantOutput = `[{"role":"assistant","parts":[{"type":"reasoning","content":"Look it up."},` +
		`{"type":"text","content":"Your order <42> shipped."}],"finish_reason":"stop"}]`
)

// contentOf builds the spans of end and applies the mode; it returns the attempt span's attributes.
func contentOf(ctx context.Context, mode string, end core.CallEnd, refBase string, captures CaptureReader) map[string]any {
	spans := BuildSpans(end, SpanInput{})
	applyContent(ctx, mode, end, spans, refBase, captures)
	return attrsOf(spans[1])
}

// textKeys are the attribute names that carry text or a reference to it.
func textKeys(a map[string]any) []string {
	var out []string
	for k := range a {
		if strings.Contains(k, "messages") || strings.Contains(k, "system_instructions") || k == attrContentTruncated {
			out = append(out, k)
		}
	}
	return out
}

func TestContentModes(t *testing.T) {
	ctx := context.Background()
	ref := "/admin/v1/calls/" + testCall + "/capture"
	for base, want := range map[string]string{"": ref, "https://bobr.example.com/": "https://bobr.example.com" + ref} {
		for _, mode := range []string{core.ContentRef, "", "other"} {
			f := supportCapture(t)
			a := contentOf(ctx, mode, okEnd(), base, f)
			if a["gen_ai.input.messages_ref"] != want || a["gen_ai.output.messages_ref"] != want || len(textKeys(a)) != 2 {
				t.Errorf("mode %q base %q: %v", mode, base, textKeys(a))
			}
			if f.readCount() != 0 {
				t.Errorf("mode %q read the capture", mode)
			}
		}
	}

	end := okEnd()
	spans := BuildSpans(end, SpanInput{})
	before := len(spans[1].Attributes)
	applyContent(ctx, core.ContentNone, end, spans, "", supportCapture(t))
	if n := len(spans[1].Attributes); n != before {
		t.Errorf("none added %d attributes", n-before)
	}

	a := contentOf(ctx, core.ContentFull, okEnd(), "https://bobr.example.com", supportCapture(t))
	wantAttrs(t, "full", a, map[string]any{
		"gen_ai.system_instructions": wantSystem,
		"gen_ai.input.messages":      wantInput,
		"gen_ai.output.messages":     wantOutput,
		"gen_ai.input.messages_ref":  nil,
		"gen_ai.output.messages_ref": nil,
		attrContentTruncated:         nil,
	})

	// No system instructions: the attribute is left out.
	f := newCaptures(t, core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{text("hi")}}}},
		core.Response{Content: []core.ContentPart{text("hello")}, FinishReason: "stop"})
	wantAttrs(t, "full without system", contentOf(ctx, core.ContentFull, okEnd(), "", f), map[string]any{
		"gen_ai.system_instructions": nil,
		"gen_ai.input.messages":      `[{"role":"user","parts":[{"type":"text","content":"hi"}]}]`,
	})

	// Only the row with a capture gets text: the failed first attempt of a fallback gets none.
	end = okEnd()
	first := okRow("0195f0a8-7c3e-7000-8000-000000000002", 1)
	first.Status, first.HasCapture = "error", false
	end.Rows[0].Attempt, end.Rows[0].FellBack = 2, true
	end.Rows = append([]core.CallRow{first}, end.Rows...)
	spans = BuildSpans(end, SpanInput{})
	applyContent(ctx, core.ContentFull, end, spans, "", supportCapture(t))
	if keys := textKeys(attrsOf(spans[1])); len(keys) != 0 {
		t.Errorf("the failed attempt carries %v", keys)
	}
	if attrsOf(spans[2])["gen_ai.input.messages"] != wantInput {
		t.Errorf("the answered attempt has no input messages: %v", textKeys(attrsOf(spans[2])))
	}
	if keys := textKeys(attrsOf(spans[0])); len(keys) != 0 {
		t.Errorf("the call span carries %v", keys)
	}
}

func TestContentSensitiveNone(t *testing.T) {
	off := false
	cases := map[string]func(*core.CallEnd){
		"sensitive row":  func(e *core.CallEnd) { e.Rows[0].Sensitive = true },
		"sensitive call": func(e *core.CallEnd) { e.Resolved.Sensitive = true },
		"capture off":    func(e *core.CallEnd) { e.Resolved.Settings.Capture = &off },
		"no capture":     func(e *core.CallEnd) { e.Rows[0].HasCapture = false },
		"eval call":      func(e *core.CallEnd) { e.Rows[0].Source = core.SourceEval },
	}
	for name, change := range cases {
		for _, mode := range []string{core.ContentFull, core.ContentRef} {
			end := okEnd()
			change(&end)
			f := supportCapture(t)
			if keys := textKeys(contentOf(context.Background(), mode, end, "", f)); len(keys) != 0 {
				t.Errorf("%s, %s: %v", name, mode, keys)
			}
			if n := f.readCount(); n != 0 {
				t.Errorf("%s, %s: the capture was read %d times", name, mode, n)
			}
		}
	}
}

func TestContentCaptureLate(t *testing.T) {
	f := supportCapture(t)
	f.late = true
	if a := contentOf(context.Background(), core.ContentFull, okEnd(), "", f); a["gen_ai.input.messages"] != wantInput ||
		a["gen_ai.output.messages"] != wantOutput {
		t.Errorf("a capture stored after the call: %v", textKeys(a))
	}
	if f.readCount() != 2 {
		t.Errorf("%d reads, want 2 (before and after the flush)", f.readCount())
	}

	// The caller's deadline, shorter than captureWait, bounds the reads and the wait for the writer: none of them
	// had more of it left than the caller gave.
	for _, reader := range []CaptureReader{&fakeCaptures{never: true}, nil} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		a := contentOf(ctx, core.ContentFull, okEnd(), "", reader)
		cancel()
		if keys := textKeys(a); len(keys) != 0 {
			t.Errorf("reader %T without the capture: %v", reader, keys)
		}
		if f, ok := reader.(*fakeCaptures); ok {
			if left, ok := f.left(); !ok || left > 200*time.Millisecond {
				t.Errorf("reader %T: a read or the flush had %s left (deadline %v); want the caller's 200ms at most", reader, left, ok)
			}
		}
	}

	// With no deadline of the caller's, the reads and the wait for the writer take captureWait at most together:
	// a store that hangs and a writer that never stores both give up on time.
	if captureWait != 5*time.Second {
		t.Errorf("captureWait %s, want 5s", captureWait)
	}
	defer func(d time.Duration) { captureWait = d }(captureWait)
	captureWait = 100 * time.Millisecond
	for name, reader := range map[string]*fakeCaptures{"never stored": {never: true}, "read hangs": {hang: true}} {
		a := contentOf(context.Background(), core.ContentFull, okEnd(), "", reader)
		if keys := textKeys(a); len(keys) != 0 {
			t.Errorf("%s: %v", name, keys)
		}
		if left, ok := reader.left(); !ok || left > captureWait {
			t.Errorf("%s: a read or the flush had %s left (deadline %v); want captureWait %s at most", name, left, ok, captureWait)
		}
	}
}

func TestContentCut(t *testing.T) {
	ctx := context.Background()
	// A 300 KiB user message of 3-byte characters, shifted so the 262,144th byte falls inside one.
	var value string
	for pad := 0; pad < 3; pad++ {
		msg := strings.Repeat("a", pad) + strings.Repeat("€", 300<<10/3)
		f := newCaptures(t, core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{text(msg)}}}},
			core.Response{Content: []core.ContentPart{text("ok")}, FinishReason: "stop"})
		full := compactJSON([]message{{Role: "user", Parts: []part{{Type: "text", Content: msg}}}})
		if utf8.RuneStart(full[maxContentBytes]) {
			continue
		}
		a := contentOf(ctx, core.ContentFull, okEnd(), "", f)
		value, _ = a["gen_ai.input.messages"].(string)
		if len(value) > 262144 || len(value) < 262144-3 || !utf8.ValidString(value) || !strings.HasPrefix(full, value) {
			t.Errorf("cut value: %d bytes, valid UTF-8 %v", len(value), utf8.ValidString(value))
		}
		if a[attrContentTruncated] != true || a["gen_ai.output.messages"] == nil {
			t.Errorf("cut: truncated %v, output %v", a[attrContentTruncated], a["gen_ai.output.messages"])
		}
		break
	}
	if value == "" {
		t.Fatal("no message put the cut inside a character")
	}

	// A tool call's raw arguments keep invalid UTF-8. Each bad byte becomes a 3-byte U+FFFD before the cut, so
	// 200 KiB of arguments that grow to 400 KiB is still cut to 256 KiB.
	args := json.RawMessage(`{"q":"` + strings.Repeat("a\xff", 100<<10) + `"}`)
	f := newCaptures(t, core.Request{Messages: []core.Message{{Role: core.RoleAssistant,
		ToolCalls: []core.ToolCall{{ID: "call_1", Name: "find_order", Arguments: args}}}}},
		core.Response{Content: []core.ContentPart{text("ok")}, FinishReason: "stop"})
	a := contentOf(ctx, core.ContentFull, okEnd(), "", f)
	value, _ = a["gen_ai.input.messages"].(string)
	if len(value) > maxContentBytes || len(value) < maxContentBytes-3 || !utf8.ValidString(value) || a[attrContentTruncated] != true {
		t.Errorf("invalid UTF-8 arguments: %d bytes, valid UTF-8 %v, truncated %v", len(value), utf8.ValidString(value), a[attrContentTruncated])
	}

	// The writer cut the capture: the flag is set, and a half that no longer decodes gives no attribute.
	f = supportCapture(t)
	f.truncated = true
	if a := contentOf(ctx, core.ContentFull, okEnd(), "", f); a[attrContentTruncated] != true || a["gen_ai.input.messages"] != wantInput {
		t.Errorf("a capture marked truncated: %v", textKeys(a))
	}
	f = supportCapture(t)
	f.truncated, f.resp = true, f.resp[:len(f.resp)/2]
	if a := contentOf(ctx, core.ContentFull, okEnd(), "", f); a[attrContentTruncated] != true || a["gen_ai.output.messages"] != nil ||
		a["gen_ai.input.messages"] != wantInput {
		t.Errorf("a cut answer: %v", textKeys(a))
	}

	// Images: a URL is kept; a data URI carries its media type and no bytes. A data URI with no comma, or with a
	// media type longer than RFC 6838 allows, carries no media type: what stands there may be the bytes.
	const payload = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk"
	f = newCaptures(t, core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
		text("What is this?"),
		{Type: core.PartImage, ImageURL: "data:image/png;base64," + payload},
		{Type: core.PartImage, ImageURL: "https://img.example.com/cat.png"},
		{Type: core.PartImage, ImageURL: "data:image/png" + payload},
		{Type: core.PartImage, ImageURL: "data:image/" + strings.Repeat("p", 300) + ";base64," + payload},
	}}}}, core.Response{Content: []core.ContentPart{text("A cat.")}, FinishReason: "stop"})
	a = contentOf(ctx, core.ContentFull, okEnd(), "", f)
	in, _ := a["gen_ai.input.messages"].(string)
	want := `[{"role":"user","parts":[{"type":"text","content":"What is this?"},{"type":"blob","modality":"image","mime_type":"image/png"},` +
		`{"type":"uri","modality":"image","uri":"https://img.example.com/cat.png"},` +
		`{"type":"blob","modality":"image"},{"type":"blob","modality":"image"}]}]`
	if in != want || strings.Contains(in, payload) {
		t.Errorf("images: %s", in)
	}
}
