// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
)

// With capture off a span keeps only the allowlist's attributes, trace metadata and event attributes, and counts
// the rest; its fields read the same as with capture on. keep_attributes adds exact names and prefixes.
func TestCaptureOffMapsOnlyAllowlisted(t *testing.T) {
	const words = "the user's own words"
	raw := rawSpan("execute_tool lookup",
		event("exception", spanStart, attr("exception.type", "Timeout"), attr("exception.message", words)),
		event("gen_ai.user.message", spanStart, attr("body", words)))
	resource := otlp.Attrs{"service.name": "shop-agent", "host.name": "box-1", "app.build.note": words}
	own := otlp.Attrs{
		"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "lookup", "gen_ai.tool.call.id": "call-7",
		"gen_ai.usage.input_tokens": "12", "bobr.user": "user-7", "bobr.metadata.plan": "pro",
		"traceloop.association.properties.customer_id": "acme-1", "traceloop.association.properties.note": words,
		"langfuse.trace.metadata.topic": words, "metadata": `{"note":"` + words + `"}`,
		"session.title": words, "gen_ai.prompt": words, "app.note": words, "app.flags.beta": "on",
		"gen_ai.tool.call.arguments": `{"q":"` + words + `"}`,
	}
	on := otlp.MapSpanForTest(raw, resource, own)
	off := otlp.MapSpanCaptureOffForTest(raw, resource, own, nil)

	want := map[string]string{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.call.id": "call-7",
		"gen_ai.usage.input_tokens": "12", "resource.host.name": "box-1"}
	if !maps.Equal(off.Attributes, want) {
		t.Errorf("attributes %v, want %v", off.Attributes, want)
	}
	if off.TraceMetadata != nil || !maps.Equal(on.TraceMetadata, map[string]string{"plan": "pro", "note": words, "topic": words}) {
		t.Errorf("trace metadata %v with capture off, %v with it on; want none and every key", off.TraceMetadata, on.TraceMetadata)
	}
	// app.build.note, bobr.metadata.plan, traceloop's note, langfuse's topic, metadata, session.title, app.note and
	// app.flags.beta.
	if off.DroppedAttributes != 8 || on.DroppedAttributes != 0 {
		t.Errorf("dropped %d with capture off, %d with it on; want 8 and 0", off.DroppedAttributes, on.DroppedAttributes)
	}
	if len(off.Events) != 2 || !maps.Equal(off.Events[0].Attributes, map[string]string{"exception.type": "Timeout"}) ||
		off.Events[1].Name != "gen_ai.user.message" || off.Events[1].Attributes != nil {
		t.Errorf("events %+v", off.Events)
	}
	// Capture off changes no field: the trace filters read them.
	same := func(r core.SpanRecord) core.SpanRecord {
		r.Attributes, r.TraceMetadata, r.Events, r.DroppedAttributes = nil, nil, nil, 0
		return r
	}
	if a, b := same(on), same(off); !slices.Equal(a.Tags, b.Tags) || a.Tool != b.Tool || a.UserID != b.UserID ||
		a.Tenant != b.Tenant || a.Type != b.Type || a.Service != b.Service || a.ErrorType != b.ErrorType || a.Tool != "lookup" ||
		a.Tenant != "acme-1" || a.UserID != "user-7" {
		t.Errorf("fields with capture on %+v, off %+v", a, b)
	}
	for _, v := range off.Attributes {
		if strings.Contains(v, words) {
			t.Errorf("an attribute keeps the user's words: %v", off.Attributes)
		}
	}

	kept := otlp.MapSpanCaptureOffForTest(raw, resource, own, []string{"app.note", "app.flags.", "langfuse.trace.metadata.",
		"bobr.metadata."})
	if kept.Attributes["app.note"] != words || kept.Attributes["app.flags.beta"] != "on" || kept.TraceMetadata["topic"] != words ||
		kept.TraceMetadata["plan"] != "pro" || kept.Attributes["session.title"] != "" || kept.DroppedAttributes != 4 {
		t.Errorf("keep_attributes: attributes %v, trace metadata %v, dropped %d", kept.Attributes, kept.TraceMetadata, kept.DroppedAttributes)
	}
}

// Past the 16 KiB of attributes a span keeps, what capture off drops is still counted.
func TestCaptureOffCountsPastTheLimit(t *testing.T) {
	own := otlp.Attrs{"z.note": "x"}
	for _, k := range []string{"app.a", "app.b", "app.c", "app.d", "app.e"} {
		own[k] = strings.Repeat("v", 4096)
	}
	rec := otlp.MapSpanCaptureOffForTest(rawSpan("w"), otlp.Attrs{}, own, []string{"app."})
	if len(rec.Attributes) != 3 || rec.DroppedAttributes != 1 {
		t.Errorf("%d attributes, %d dropped; want 3 and 1", len(rec.Attributes), rec.DroppedAttributes)
	}
}

// Capture is decided per trace as for its text: an operation with capture off keeps only the allowlist, its model
// call's span included, and a trace whose operation has capture on keeps every attribute in the same request.
func TestCaptureOffPerOperation(t *testing.T) {
	srv := slice(t)
	// The chat span's row takes the operation service.name.chat: shop-api.chat.
	srv.MustCLI(t, "op", "add", "shop-api.chat", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "shop-api.chat", "--patch", `{"settings":{"capture":false}}`, "--reason", "test")
	refresh(t, srv)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	call := chatSpan(0, attr("session.title", "refund please"), attr("gen_ai.response.id", "r-1"))
	quiet := toolSpan(1, 0, "gen_ai.operation.name", "execute_tool", "bobr.operation", "shop-api.chat", "gen_ai.tool.name", "lookup",
		"tool.argument.note", "order 1234")
	loud := toolSpan(2, -1, "gen_ai.operation.name", "execute_tool", "bobr.operation", "shop-api.other", "gen_ai.tool.name", "lookup",
		"tool.argument.note", "order 1234")
	loud.TraceId = bytes.Repeat([]byte{0x5c}, 16) // a trace of its own: capture off holds for the whole trace
	if out := ingest(in, srv, export(t, call, quiet, loud), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	if rows := otelRows(t, srv); len(rows) != 1 || rows[0].Operation != "shop-api.chat" {
		t.Fatalf("rows %+v", rows)
	}
	spans := map[string]core.SpanRecord{}
	for _, s := range append(traceSpans(t, srv, testTrace), traceSpans(t, srv, fmt.Sprintf("%x", loud.TraceId))...) {
		spans[s.SpanID] = s
	}
	for id, want := range map[string]struct {
		attrs   map[string]string
		dropped int
	}{
		"0000000000000001": {map[string]string{"gen_ai.operation.name": "chat", "gen_ai.response.id": "r-1",
			"gen_ai.usage.input_tokens": "100", "gen_ai.usage.output_tokens": "10"}, 1},
		"0000000000000002": {map[string]string{"gen_ai.operation.name": "execute_tool"}, 1},
		"0000000000000003": {map[string]string{"gen_ai.operation.name": "execute_tool", "tool.argument.note": "order 1234"}, 0},
	} {
		s := spans[id]
		if !maps.Equal(s.Attributes, want.attrs) || s.DroppedAttributes != want.dropped {
			t.Errorf("span %s (%s): attributes %v, dropped %d; want %v, %d", id, s.Operation, s.Attributes, s.DroppedAttributes,
				want.attrs, want.dropped)
		}
	}
	if s := spans["0000000000000002"]; s.Tool != "lookup" || s.Operation != "shop-api.chat" {
		t.Errorf("the quiet tool span: tool %q, operation %q", s.Tool, s.Operation)
	}
}
