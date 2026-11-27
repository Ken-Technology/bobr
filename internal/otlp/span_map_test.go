// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// rawSpan is an internal span of the test trace named name, 1 ms long, with events.
func rawSpan(name string, events ...*tracepb.Span_Event) *tracepb.Span {
	start := uint64(spanStart.UnixNano())
	return &tracepb.Span{TraceId: bytes.Repeat([]byte{0x5b}, 16), SpanId: []byte{0, 0, 0, 0, 0, 0, 0, 1}, Name: name,
		Kind: tracepb.Span_SPAN_KIND_INTERNAL, StartTimeUnixNano: start, EndTimeUnixNano: start + uint64(time.Millisecond),
		Events: events}
}

// mapOwn maps a span named name with only its own attributes.
func mapOwn(name string, own otlp.Attrs) core.SpanRecord {
	return otlp.MapSpanForTest(rawSpan(name), otlp.Attrs{}, own)
}

func event(name string, at time.Time, attrs ...*commonpb.KeyValue) *tracepb.Span_Event {
	return &tracepb.Span_Event{Name: name, TimeUnixNano: uint64(at.UnixNano()), Attributes: attrs}
}

// An explicit type wins over every family's rule; a family whose attribute is absent names none, so the next
// is asked; a model attribute alone makes a generation.
func TestTypePrecedence(t *testing.T) {
	for _, c := range []struct {
		name string
		own  otlp.Attrs
		want string
	}{
		{"bobr.span.type over gen_ai", otlp.Attrs{"bobr.span.type": "tool", "gen_ai.operation.name": "chat"}, "tool"},
		{"langfuse type lowercased", otlp.Attrs{"langfuse.observation.type": "GENERATION"}, "generation"},
		{"bobr.span.type over langfuse", otlp.Attrs{"bobr.span.type": "agent", "langfuse.observation.type": "tool"}, "agent"},
		{"a type outside the ten", otlp.Attrs{"bobr.span.type": "robot", "gen_ai.operation.name": "chat"}, "span"},
		{"a model attribute alone", otlp.Attrs{"gen_ai.request.model": "small-1"}, "generation"},
		{"gen_ai absent, traceloop asked", otlp.Attrs{"traceloop.span.kind": "tool"}, "tool"},
		{"gen_ai over traceloop", otlp.Attrs{"gen_ai.operation.name": "execute_tool", "traceloop.span.kind": "workflow"}, "tool"},
		{"llm over traceloop", otlp.Attrs{"openinference.span.kind": "CHAIN", "traceloop.span.kind": "tool"}, "chain"},
		{"ai's outer span", otlp.Attrs{"ai.operationId": "ai.generateText"}, "chain"},
		{"nothing", otlp.Attrs{"app.step": "1"}, "span"},
	} {
		if got := mapOwn("work", c.own).Type; got != c.want {
			t.Errorf("%s: type %q, want %q", c.name, got, c.want)
		}
	}
	// The explicit type's attribute is the type: it stays out of attributes; a rule's attribute stays in.
	rec := mapOwn("work", otlp.Attrs{"langfuse.observation.type": "agent", "traceloop.span.kind": "tool"})
	if _, ok := rec.Attributes["langfuse.observation.type"]; ok || rec.Attributes["traceloop.span.kind"] != "tool" {
		t.Errorf("attributes %v", rec.Attributes)
	}
}

// Each field takes the first value by family rank, then the general names, own attributes over the
// resource's; a value of "" is absent; service.version is the release only from the resource.
func TestFieldPrecedence(t *testing.T) {
	user := func(own otlp.Attrs) string { return mapOwn("w", own).UserID }
	if got := user(otlp.Attrs{"bobr.user": "u-b", "langfuse.user.id": "u-l", "user.id": "u-g"}); got != "u-b" {
		t.Errorf("user %q, want bobr.user", got)
	}
	if got := user(otlp.Attrs{"langfuse.user.id": "u-l", "user.id": "u-g", "enduser.id": "u-e"}); got != "u-l" {
		t.Errorf("user %q, want langfuse.user.id", got)
	}
	if got := user(otlp.Attrs{"user.id": "u-g", "enduser.id": "u-e"}); got != "u-g" {
		t.Errorf("user %q, want user.id", got)
	}
	if got := user(otlp.Attrs{"bobr.user": "", "langfuse.user.id": "u-l"}); got != "u-l" {
		t.Errorf("user %q, want langfuse.user.id over an empty bobr.user", got)
	}
	session := func(own otlp.Attrs) string { return mapOwn("w", own).SessionID }
	if got := session(otlp.Attrs{"bobr.session": "s-b", "gen_ai.conversation.id": "s-g"}); got != "s-b" {
		t.Errorf("session %q, want bobr.session", got)
	}
	if got := session(otlp.Attrs{"gen_ai.conversation.id": "s-g", "langfuse.session.id": "s-l", "session.id": "s-x"}); got != "s-g" {
		t.Errorf("session %q, want gen_ai.conversation.id", got)
	}
	if got := session(otlp.Attrs{"langfuse.session.id": "s-l", "session.id": "s-x"}); got != "s-l" {
		t.Errorf("session %q, want langfuse.session.id", got)
	}
	if got := session(otlp.Attrs{"session.id": "s-x"}); got != "s-x" {
		t.Errorf("session %q, want session.id", got)
	}

	res := otlp.Attrs{"service.name": "shop-agent", "service.version": "1.4.0", "deployment.environment.name": "staging",
		"bobr.user": "u-res"}
	rec := otlp.MapSpanForTest(rawSpan("w"), res, otlp.Attrs{"langfuse.environment": "production", "user.id": "u-own"})
	if rec.Environment != "production" || rec.Release != "1.4.0" || rec.UserID != "u-own" || rec.Service != "shop-agent" {
		t.Errorf("own over resource: environment %q, release %q, user %q, service %q", rec.Environment, rec.Release,
			rec.UserID, rec.Service)
	}
	if _, ok := rec.Attributes["resource.service.version"]; ok {
		t.Errorf("the release's resource attribute is in attributes: %v", rec.Attributes)
	}
	rec = otlp.MapSpanForTest(rawSpan("w"), res, otlp.Attrs{})
	if rec.Environment != "staging" || rec.UserID != "u-res" {
		t.Errorf("resource: environment %q, user %q", rec.Environment, rec.UserID)
	}
	rec = mapOwn("w", otlp.Attrs{"service.version": "9.9.9", "deployment.environment": "dev", "bobr.version": "v3",
		"gen_ai.agent.version": "v2", "bobr.trace.name": "run", "bobr.tenant": "acme"})
	if rec.Release != "" || rec.Attributes["service.version"] != "9.9.9" || rec.Environment != "dev" || rec.Version != "v3" ||
		rec.TraceName != "run" || rec.Tenant != "acme" {
		t.Errorf("own service.version: %+v", rec)
	}
}

// Tool and agent are set only on their own span type, from the span name when no attribute names them; the
// model only on a generation or an embedding.
func TestToolAndAgent(t *testing.T) {
	rec := mapOwn("lookup", otlp.Attrs{"gen_ai.operation.name": "execute_tool"})
	if rec.Type != "tool" || rec.Tool != "lookup" || rec.Agent != "" {
		t.Errorf("tool span without a tool attribute: %+v", rec)
	}
	rec = mapOwn("run", otlp.Attrs{"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "support-bot",
		"gen_ai.tool.name": "refund"})
	if rec.Type != "agent" || rec.Agent != "support-bot" || rec.Tool != "" || rec.Attributes["gen_ai.tool.name"] != "refund" {
		t.Errorf("agent span: %+v", rec)
	}
	if _, ok := rec.Attributes["gen_ai.agent.name"]; ok {
		t.Errorf("the agent's attribute is in attributes: %v", rec.Attributes)
	}
	if rec = mapOwn("planner", otlp.Attrs{"traceloop.span.kind": "agent"}); rec.Agent != "planner" {
		t.Errorf("agent span without an agent attribute: %+v", rec)
	}
	if rec = mapOwn("x", otlp.Attrs{"traceloop.span.kind": "tool", "traceloop.entity.name": "search"}); rec.Tool != "search" || rec.Agent != "" {
		t.Errorf("traceloop tool: %+v", rec)
	}
	if rec = mapOwn("x", otlp.Attrs{"ai.operationId": "ai.toolCall", "ai.toolCall.name": "weather"}); rec.Tool != "weather" {
		t.Errorf("ai tool: %+v", rec)
	}
	rec = mapOwn("chat", otlp.Attrs{"gen_ai.operation.name": "chat", "gen_ai.request.model": "small-1"})
	if rec.Model != "small-1" || rec.Tool != "" || rec.Agent != "" {
		t.Errorf("generation: %+v", rec)
	}
	if rec = mapOwn("emb", otlp.Attrs{"openinference.span.kind": "EMBEDDING", "embedding.model_name": "emb-1"}); rec.Model != "emb-1" {
		t.Errorf("embedding: %+v", rec)
	}
	rec = mapOwn("lookup", otlp.Attrs{"gen_ai.operation.name": "execute_tool", "gen_ai.request.model": "small-1"})
	if rec.Model != "" || rec.Attributes["gen_ai.request.model"] != "small-1" {
		t.Errorf("tool span with a model attribute: %+v", rec)
	}
}

// The level is the explicit one when it is one of the four, else the status's; the error type is error.type,
// else the first exception event's exception.type.
func TestLevelAndErrorType(t *testing.T) {
	if rec := mapOwn("w", otlp.Attrs{"langfuse.observation.level": "WARNING"}); rec.Level != "warning" {
		t.Errorf("level %q, want warning", rec.Level)
	}
	if rec := mapOwn("w", otlp.Attrs{"langfuse.observation.level": "LOUD"}); rec.Level != "default" ||
		rec.Attributes["langfuse.observation.level"] != "LOUD" {
		t.Errorf("level %q, attributes %v; want default, LOUD kept", rec.Level, rec.Attributes)
	}
	failed := rawSpan("w", event("start", spanStart),
		event("exception", spanStart, attr("exception.type", "Timeout"), attr("exception.message", "took too long")),
		event("exception", spanStart, attr("exception.type", "Other")))
	failed.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "took too long"}
	rec := otlp.MapSpanForTest(failed, otlp.Attrs{}, otlp.Attrs{"bobr.level": "LOUD"})
	if rec.Status != "error" || rec.Level != "error" || rec.ErrorType != "Timeout" {
		t.Errorf("failed span: status %q, level %q, error type %q", rec.Status, rec.Level, rec.ErrorType)
	}
	rec = otlp.MapSpanForTest(failed, otlp.Attrs{}, otlp.Attrs{"error.type": "PermissionDenied", "bobr.level": "debug"})
	if rec.ErrorType != "PermissionDenied" || rec.Level != "debug" {
		t.Errorf("error.type: error type %q, level %q", rec.ErrorType, rec.Level)
	}
	if _, ok := rec.Attributes["error.type"]; ok {
		t.Errorf("error.type is in attributes: %v", rec.Attributes)
	}
}

// Tags come from an array or a JSON array in a string, or a plain string as one tag: at most 20, each cut to
// 64 bytes, empty ones and repeats dropped.
func TestTagsRule(t *testing.T) {
	var many []string
	for i := range 25 {
		many = append(many, fmt.Sprintf("t%02d", i))
	}
	arr, _ := json.Marshal(many)
	long := strings.Repeat("a", 100)
	huge := `[` + strings.Repeat(`"x",`, 2100) + `"x"]` // over 8 KiB: too long to parse
	past := `[` + strings.Repeat(`"a",`, 256) + `"b"]`  // only the first 256 elements are read
	for _, c := range []struct {
		name string
		own  otlp.Attrs
		want []string
	}{
		{"25 tags", otlp.Attrs{"bobr.tags": string(arr)}, many[:20]},
		{"a JSON array in a string", otlp.Attrs{"langfuse.trace.tags": `["a","b"]`}, []string{"a", "b"}},
		{"a plain string", otlp.Attrs{"tag.tags": "solo"}, []string{"solo"}},
		{"a long tag", otlp.Attrs{"bobr.tags": long}, []string{long[:64]}},
		{"repeats and empty ones", otlp.Attrs{"bobr.tags": `["x"," ","x","y",""," y "]`}, []string{"x", "y"}},
		{"bobr over langfuse", otlp.Attrs{"bobr.tags": `["b"]`, "langfuse.trace.tags": `["l"]`}, []string{"b"}},
		{"a JSON array over 8 KiB is no tag", otlp.Attrs{"bobr.tags": huge}, nil},
		{"the 257th element is not read", otlp.Attrs{"bobr.tags": past}, []string{"a"}},
		{"a tag after 8 KiB of spaces is not read", otlp.Attrs{"bobr.tags": strings.Repeat(" ", 8<<10) + "x"}, nil},
		{"none", otlp.Attrs{}, nil},
	} {
		rec := mapOwn("w", c.own)
		if !slices.Equal(rec.Tags, c.want) {
			t.Errorf("%s: tags %q, want %q", c.name, rec.Tags, c.want)
		}
		for k := range c.own {
			if _, ok := rec.Attributes[k]; ok && len(c.want) > 0 && k != "langfuse.trace.tags" {
				t.Errorf("%s: %s is in attributes", c.name, k)
			}
		}
	}
	// The array too long to parse stays in attributes, cut to 4 KiB.
	if v := mapOwn("w", otlp.Attrs{"bobr.tags": huge}).Attributes["bobr.tags"]; v != huge[:4096] {
		t.Errorf("an array over 8 KiB: attributes hold %d bytes, want 4096", len(v))
	}
}

// Trace metadata keeps 50 keys of at most 1 KiB, 8 KiB in all; customer_id is the tenant; OpenInference's
// metadata object gives its top-level keys.
func TestMetadataLimits(t *testing.T) {
	own := otlp.Attrs{}
	for i := range 60 {
		own[fmt.Sprintf("bobr.metadata.k%02d", i)] = "v"
	}
	rec := mapOwn("w", own)
	if len(rec.TraceMetadata) != 50 || rec.TraceMetadata["k49"] != "v" || rec.TraceMetadata["k50"] != "" {
		t.Errorf("60 keys: %d kept: %v", len(rec.TraceMetadata), rec.TraceMetadata)
	}
	if len(rec.Attributes) != 0 {
		t.Errorf("metadata keys past 50 are in attributes: %v", rec.Attributes)
	}
	rec = mapOwn("w", otlp.Attrs{"bobr.metadata.big": strings.Repeat("é", 1024)}) // 2 KiB
	if v := rec.TraceMetadata["big"]; len(v) != 1024 || v != strings.Repeat("é", 512) {
		t.Errorf("a 2 KiB value is %d bytes", len(v))
	}
	own = otlp.Attrs{}
	for i := range 9 {
		own[fmt.Sprintf("langfuse.trace.metadata.k%d", i)] = strings.Repeat("x", 1000)
	}
	own["langfuse.trace.metadata.k9"] = "v" // fits, but k8 already ended the metadata
	rec = mapOwn("w", own)
	total := 0
	for k, v := range rec.TraceMetadata {
		total += len(k) + len(v)
	}
	if len(rec.TraceMetadata) != 8 || total > 8192 || rec.TraceMetadata["k8"] != "" || rec.TraceMetadata["k9"] != "" {
		t.Errorf("8 KiB: %d keys, %d bytes", len(rec.TraceMetadata), total)
	}
	rec = mapOwn("w", otlp.Attrs{
		"traceloop.association.properties.customer_id": "acme", "traceloop.association.properties.region": "eu",
		"metadata": `{"a":"x","b":{"c": 1},"region":"us"}`, "bobr.metadata.plan": "pro", "langfuse.trace.metadata.plan": "free",
	})
	want := map[string]string{"region": "eu", "a": "x", "b": `{"c":1}`, "plan": "pro"}
	if rec.Tenant != "acme" || !maps.Equal(rec.TraceMetadata, want) {
		t.Errorf("tenant %q, metadata %v, want acme and %v", rec.Tenant, rec.TraceMetadata, want)
	}
	if len(rec.Attributes) != 0 {
		t.Errorf("attributes %v, want none", rec.Attributes)
	}
	if rec = mapOwn("w", otlp.Attrs{"metadata": "not json"}); rec.TraceMetadata != nil || rec.Attributes["metadata"] != "not json" {
		t.Errorf("metadata that is not an object: %v, %v", rec.TraceMetadata, rec.Attributes)
	}
	huge := `{"a":"` + strings.Repeat("x", 8<<10) + `"}`
	if rec = mapOwn("w", otlp.Attrs{"metadata": huge}); rec.TraceMetadata != nil || len(rec.Attributes["metadata"]) != 4096 {
		t.Errorf("a metadata object over 8 KiB: metadata %d keys, attribute %d bytes", len(rec.TraceMetadata),
			len(rec.Attributes["metadata"]))
	}
}

// Attribute values are cut to 4 KiB, the attributes stop before 16 KiB, the resource's are resource.<name>.
func TestAttributesLimits(t *testing.T) {
	rec := mapOwn("w", otlp.Attrs{"app.big": strings.Repeat("y", 10<<10), "langfuse.observation.metadata.step": "2"})
	if len(rec.Attributes["app.big"]) != 4096 || rec.Attributes["langfuse.observation.metadata.step"] != "2" {
		t.Errorf("attributes: big %d bytes, step %q", len(rec.Attributes["app.big"]), rec.Attributes["langfuse.observation.metadata.step"])
	}
	own := otlp.Attrs{}
	for i := range 5 {
		own[fmt.Sprintf("a%d", i)] = strings.Repeat("z", 4096)
	}
	rec = mapOwn("w", own)
	total := 0
	for k, v := range rec.Attributes {
		total += len(k) + len(v)
	}
	if len(rec.Attributes) != 3 || total > 16384 || rec.Attributes["a3"] != "" || rec.Attributes["a4"] != "" {
		t.Errorf("16 KiB: %d attributes, %d bytes", len(rec.Attributes), total)
	}
	rec = otlp.MapSpanForTest(rawSpan("w"), otlp.Attrs{"service.name": "shop-agent", "host.name": "box-1", "bobr.call_id": "x"},
		otlp.Attrs{"app.step": "1", "bobr.sensitive": "false", "bobr.call_id": "y"})
	if want := map[string]string{"app.step": "1", "resource.host.name": "box-1"}; !maps.Equal(rec.Attributes, want) {
		t.Errorf("attributes %v, want %v", rec.Attributes, want)
	}
	// A key over 16 KiB can never fit, so it is never read: the keys after it are kept.
	long := strings.Repeat("k", 17<<10)
	rec = mapOwn("w", otlp.Attrs{"a." + long: "v", "b": "v", "bobr.metadata." + long: "v", "bobr.metadata.z": "v"})
	if !maps.Equal(rec.Attributes, map[string]string{"b": "v"}) || !maps.Equal(rec.TraceMetadata, map[string]string{"z": "v"}) {
		t.Errorf("a 17 KiB key: attributes %d, metadata %d", len(rec.Attributes), len(rec.TraceMetadata))
	}
	if rec = mapOwn("w", otlp.Attrs{}); rec.Attributes != nil || rec.TraceMetadata != nil || rec.Tags != nil || rec.Events != nil {
		t.Errorf("an empty span: %+v", rec)
	}
}

// Every span of a resource shares its values, so a long one is read only up to its cuts and the redactor's
// margin past them, never whole once per span: spans under 8 MiB values map about as fast as spans under
// values just past every cut. Redacting each whole value took about 2 s a span. So do many values each under
// its cut: the metadata ends at its first key that does not fit, so no value after it passes the redactor.
// Redacting all 511 took about 190 ms a span. The bound is relative, as the race detector slows the redactor
// about 20 times.
func TestLongResourceValues(t *testing.T) {
	const spans = 20
	// costs fails when spans under the long resource map much slower than spans under the short one.
	costs := func(name string, short, long otlp.Attrs, check func(core.SpanRecord)) {
		start := time.Now()
		for range spans {
			otlp.MapSpanForTest(rawSpan("w"), short, otlp.Attrs{})
		}
		took := time.Since(start)
		limit := 4*took + 200*time.Millisecond
		start = time.Now()
		for i := range spans {
			rec := otlp.MapSpanForTest(rawSpan("w"), long, otlp.Attrs{})
			if d := time.Since(start); d > limit {
				t.Fatalf("%s: %d spans took %v; %d under the short resource took %v", name, i+1, d, spans, took)
			}
			if i == 0 {
				check(rec)
			}
		}
	}
	resource := func(n int) otlp.Attrs {
		v := strings.Repeat("a", n)
		return otlp.Attrs{"service.name": v, "process.command_line": v, "bobr.user": v, "bobr.level": v,
			"bobr.metadata.k": v, "openinference.span.kind": v, "metadata": `{"k":"` + v + `"}`,
			"bobr.tags": `[` + strings.Repeat(`"a",`, n/4) + `"a"]`}
	}
	// 8 KiB is past every cut and its margin.
	costs("8 MiB values", resource(8<<10), resource(8<<20), func(rec core.SpanRecord) {
		if len(rec.Service) != 256 || len(rec.UserID) != 256 || rec.Level != "default" || rec.Type != "span" ||
			len(rec.TraceMetadata["k"]) != 1024 || rec.Tags != nil || len(rec.Attributes["resource.bobr.tags"]) != 4096 {
			t.Errorf("service %d bytes, user %d bytes, level %q, type %q, metadata %d bytes, tags %d, tags attribute %d bytes",
				len(rec.Service), len(rec.UserID), rec.Level, rec.Type, len(rec.TraceMetadata["k"]), len(rec.Tags),
				len(rec.Attributes["resource.bobr.tags"]))
		}
	})
	// Spaces are trimmed only within the first 8 KiB of a tags value: TrimSpace over the whole value read it once a span.
	spaces := func(n int) otlp.Attrs {
		return otlp.Attrs{"service.name": "shop-agent", "bobr.tags": "x" + strings.Repeat(" ", n)}
	}
	costs("8 MiB of spaces after a tag", spaces(8<<10), spaces(8<<20), func(rec core.SpanRecord) {
		if !slices.Equal(rec.Tags, []string{"x"}) {
			t.Errorf("tags %q", rec.Tags)
		}
	})
	values := func(n int) otlp.Attrs { // n metadata values of 1.5 KiB: each is read whole, its cut and margin
		a := otlp.Attrs{"service.name": "shop-agent"}
		for i := range n {
			a[fmt.Sprintf("bobr.metadata.k%03d", i)] = strings.Repeat("a", 1536)
		}
		return a
	}
	// 7 keys of 1 KiB fit in 8 KiB; the 8th ends the metadata. A resource holds at most 512 attributes.
	costs("511 metadata values", values(8), values(511), func(rec core.SpanRecord) {
		if len(rec.TraceMetadata) != 7 || rec.TraceMetadata["k006"] == "" || rec.Attributes != nil {
			t.Errorf("metadata %d keys, attributes %d", len(rec.TraceMetadata), len(rec.Attributes))
		}
	})
	// The redactor shortens a secret to [redacted], so a value counts the bytes the redactor read, not the
	// bytes kept: otherwise 511 secrets each under its cut pass the redactor once per span. Redacting all 511
	// attributes took about 270 ms a span, the metadata's 50 keys about 10 ms.
	secrets := func(n int, prefix string, size int) otlp.Attrs {
		a := otlp.Attrs{"service.name": "shop-agent"}
		for i := range n {
			a[fmt.Sprintf("%s%03d", prefix, i)] = "Bearer " + strings.Repeat("A", size)
		}
		return a
	}
	// 3 values of 4 KiB fit in 16 KiB; the 4th ends the attributes.
	costs("511 secret attributes", secrets(8, "app.k", 4601), secrets(511, "app.k", 4601), func(rec core.SpanRecord) {
		if len(rec.Attributes) != 3 || rec.Attributes["resource.app.k000"] != "Bearer [redacted]" {
			t.Errorf("attributes %d: %v", len(rec.Attributes), rec.Attributes)
		}
	})
	costs("511 secret metadata values", secrets(8, "bobr.metadata.k", 1529), secrets(511, "bobr.metadata.k", 1529),
		func(rec core.SpanRecord) {
			if len(rec.TraceMetadata) != 7 || rec.TraceMetadata["k000"] != "Bearer [redacted]" || rec.Attributes != nil {
				t.Errorf("metadata %d keys: %v, attributes %d", len(rec.TraceMetadata), rec.TraceMetadata, len(rec.Attributes))
			}
		})
}

// Security and money rule: no text attribute reaches a field, a tag, the metadata, the attributes or an
// event, and no cost attribute reaches the attributes.
func TestTextNeverInColumns(t *testing.T) {
	const secret = "secret-text-7731"
	own := otlp.Attrs{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "lookup", "gen_ai.usage.cost": "0.5",
		"bobr.cost.usd": "0.5", "llm.cost.total": "0.5", "langfuse.observation.cost_details": `{"total":0.5}`,
		"llm.cost.prompt": "0.2", "llm.cost.completion": "0.3"}
	for _, name := range []string{
		"bobr.input", "bobr.output",
		"gen_ai.system_instructions", "gen_ai.input.messages", "gen_ai.tool.call.arguments", "gen_ai.tool.definitions",
		"gen_ai.retrieval.query.text", "gen_ai.output.messages", "gen_ai.tool.call.result", "gen_ai.retrieval.documents",
		"gen_ai.prompt.0.content", "gen_ai.completion.0.content", "gen_ai.prompt", "gen_ai.completion",
		"traceloop.entity.input", "traceloop.entity.output",
		"langfuse.observation.input", "langfuse.trace.input", "langfuse.observation.output", "langfuse.trace.output",
		"langfuse.observation.status_message",
		"ai.prompt", "ai.prompt.messages", "ai.toolCall.args", "ai.response.text", "ai.response.object",
		"ai.response.toolCalls", "ai.toolCall.result",
		"input.value", "output.value", "llm.input_messages.0.message.content", "llm.output_messages.0.message.content",
		"retrieval.documents.0.document.content", "mlflow.spanInputs", "mlflow.spanOutputs",
		"ai.value", "ai.values", "ai.response.reasoning", "llm.prompt_template.variables",
		"embedding.embeddings.0.embedding.text", "reranker.query", "exception.message", "exception.stacktrace",
		"ai.result.text", "ai.result.object", "ai.result.toolCalls", "llm.prompts", "llm.prompts.0.prompt.text",
		"reranker.input_documents.0.document.content", "reranker.output_documents.0.document.content",
	} {
		own[name] = secret
	}
	raw := rawSpan("work", event("exception", spanStart, attr("exception.type", "Boom"),
		attr("exception.message", secret), attr("exception.stacktrace", secret)))
	rec := otlp.MapSpanForTest(raw, otlp.Attrs{"service.name": "shop-agent", "input.value": secret, "gen_ai.usage.cost": "0.5"}, own)
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), secret) {
		t.Errorf("%q is in the row: %s", secret, b)
	}
	for k := range rec.Attributes {
		if strings.Contains(k, "cost") {
			t.Errorf("cost attribute %s is in attributes", k)
		}
	}
	if rec.Tool != "lookup" || rec.ErrorType != "Boom" || len(rec.Events) != 1 || rec.Events[0].Attributes["exception.type"] != "Boom" {
		t.Errorf("row: %+v", rec)
	}
}

// A secret the redactor masks is stored masked in attributes, metadata, tags and fields.
func TestRedactedAttributes(t *testing.T) {
	const key = "sk-proj-0123456789abcdefXYZ"
	rec := otlp.MapSpanForTest(rawSpan("w", event("key "+key, spanStart)), otlp.Attrs{}, otlp.Attrs{
		"app.note": "key " + key + ", then", "bobr.metadata.note": "Authorization: Bearer abc.def",
		"bobr.tags": `["` + key + `","ok"]`, "bobr.user": key})
	if got := rec.Attributes["app.note"]; got != "key [redacted], then" {
		t.Errorf("attribute %q", got)
	}
	if got := rec.TraceMetadata["note"]; got != "Authorization: Bearer [redacted]" {
		t.Errorf("metadata %q", got)
	}
	if !slices.Equal(rec.Tags, []string{"[redacted]", "ok"}) || rec.UserID != "[redacted]" ||
		len(rec.Events) != 1 || rec.Events[0].Name != "key [redacted]" {
		t.Errorf("tags %q, user %q, events %+v", rec.Tags, rec.UserID, rec.Events)
	}
	// A secret that starts 10 bytes before the 4 KiB cut is still masked: the redactor reads past the cut.
	long := strings.Repeat("y", 4085) + " " + key
	if got := mapOwn("w", otlp.Attrs{"app.long": long}).Attributes["app.long"]; got != long[:4086]+"[redacted]" {
		t.Errorf("a secret across the cut ends %q", got[max(0, len(got)-20):])
	}
	b, _ := json.Marshal(rec)
	if strings.Contains(string(b), "0123456789abcdef") || strings.Contains(string(b), "abc.def") {
		t.Errorf("a secret is in the row: %s", b)
	}
}

// Events keep their name and time and only the allow-listed attributes, at most 128.
func TestEventsAllowList(t *testing.T) {
	var evs []*tracepb.Span_Event
	for i := range 130 {
		evs = append(evs, event(fmt.Sprintf("e%d", i), spanStart.Add(time.Duration(i)*time.Millisecond)))
	}
	if rec := otlp.MapSpanForTest(rawSpan("w", evs...), otlp.Attrs{}, otlp.Attrs{}); len(rec.Events) != 128 ||
		rec.Events[127].Name != "e127" || !rec.Events[127].At.Equal(spanStart.Add(127*time.Millisecond)) {
		t.Fatalf("130 events: %d kept", len(rec.Events))
	}
	at := spanStart.Add(time.Second)
	rec := otlp.MapSpanForTest(rawSpan("w",
		event("exception", at, attr("exception.type", "PermissionDenied"), attr("exception.message", "not allowed"),
			attr("exception.stacktrace", "at main")),
		event("gen_ai.evaluation.result", at, attr("gen_ai.evaluation.name", "helpfulness"),
			&commonpb.KeyValue{Key: "gen_ai.evaluation.score.value", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 0.9}}},
			attr("gen_ai.evaluation.score.label", "good"), attr("gen_ai.evaluation.explanation", "it helped")),
		event("note", at, attr("app.k", "v")),
	), otlp.Attrs{}, otlp.Attrs{})
	want := []core.SpanEvent{
		{Name: "exception", At: at, Attributes: map[string]string{"exception.type": "PermissionDenied"}},
		{Name: "gen_ai.evaluation.result", At: at, Attributes: map[string]string{"gen_ai.evaluation.name": "helpfulness",
			"gen_ai.evaluation.score.value": "0.9", "gen_ai.evaluation.score.label": "good"}},
		{Name: "note", At: at},
	}
	if len(rec.Events) != len(want) {
		t.Fatalf("events %+v", rec.Events)
	}
	for i, w := range want {
		g := rec.Events[i]
		if g.Name != w.Name || !g.At.Equal(w.At) || g.At.Location() != time.UTC || !maps.Equal(g.Attributes, w.Attributes) ||
			(w.Attributes == nil) != (g.Attributes == nil) {
			t.Errorf("event %d: %+v, want %+v", i, g, w)
		}
	}
}

// Postgres refuses NUL in text and jsonb: a NUL in an attribute key or value, a tag, a metadata key or value,
// a field or an event attribute is dropped, and the span is stored.
func TestNULDropped(t *testing.T) {
	srv := slice(t)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	sp := rawSpan("w\x00ork", event("exception", spanStart, attr("exception.type", "Bo\x00om")))
	sp.Attributes = []*commonpb.KeyValue{attr("app.k\x00ey", "v\x00al"), attr("bobr.tags", "t\x00ag"),
		attr("bobr.metadata.pl\x00an", "pr\x00o"), attr("bobr.user", "us\x00er")}
	if out := ingest(in, srv, export(t, sp), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, strings.Repeat("5b", 16))
	if len(spans) != 1 {
		t.Fatalf("%d spans stored, want 1", len(spans))
	}
	s := spans[0]
	if s.Name != "work" || s.UserID != "user" || s.Attributes["app.key"] != "val" || !slices.Equal(s.Tags, []string{"tag"}) ||
		!maps.Equal(s.TraceMetadata, map[string]string{"plan": "pro"}) || len(s.Events) != 1 ||
		s.Events[0].Attributes["exception.type"] != "Boom" {
		t.Errorf("span %+v", s)
	}
}

// spansByID indexes a trace's stored spans by span id.
func spansByID(spans []core.SpanRecord) map[string]core.SpanRecord {
	out := map[string]core.SpanRecord{}
	for _, s := range spans {
		out[s.SpanID] = s
	}
	return out
}

// noText fails when a stored span's attributes or trace metadata hold one of words.
func noText(t *testing.T, spans []core.SpanRecord, words ...string) {
	t.Helper()
	for _, s := range spans {
		b, _ := json.Marshal(map[string]any{"a": s.Attributes, "m": s.TraceMetadata, "t": s.Tags, "e": s.Events})
		for _, w := range words {
			if strings.Contains(string(b), w) {
				t.Errorf("span %s holds %q: %s", s.SpanID, w, b)
			}
		}
	}
}

// Acceptance steps 1 and 2: agent-run.json's spans carry their types and fields, and no text.
func TestMapAgentRun(t *testing.T) {
	srv := gatewaySlice(t)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, agentRun(t), true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, agentTrace)
	if len(spans) != 6 {
		t.Fatalf("%d spans, want 6", len(spans))
	}
	by := spansByID(spans)
	s1, s2, s3, s5, s6 := by["b7ad6b7169203331"], by["00f067aa0ba90201"], by["00f067aa0ba90202"], by["00f067aa0ba90204"], by["00f067aa0ba90205"]
	if s1.Type != "agent" || s1.Agent != "support-bot" || s1.UserID != "user-7" || s1.SessionID != "sess-42" ||
		!slices.Equal(s1.Tags, []string{"beta", "vip"}) || !maps.Equal(s1.TraceMetadata, map[string]string{"plan": "pro"}) ||
		s1.Environment != "staging" || s1.Release != "1.4.0" || s1.Service != "shop-agent" {
		t.Errorf("S1: %+v", s1)
	}
	if len(s1.Events) != 1 || s1.Events[0].Attributes["gen_ai.evaluation.name"] != "helpfulness" ||
		s1.Events[0].Attributes["gen_ai.evaluation.score.value"] != "0.9" {
		t.Errorf("S1 events: %+v", s1.Events)
	}
	if s3.Type != "tool" || s3.Tool != "lookup_order" {
		t.Errorf("S3: %+v", s3)
	}
	if s5.Type != "tool" || s5.Tool != "refund" || s5.ErrorType != "PermissionDenied" || s5.Level != "error" ||
		len(s5.Events) != 1 || !maps.Equal(s5.Events[0].Attributes, map[string]string{"exception.type": "PermissionDenied"}) {
		t.Errorf("S5: %+v", s5)
	}
	if s2.Type != "generation" || s2.Model != "small-1" || s2.CallID == "" || s2.Operation == "" {
		t.Errorf("S2: %+v", s2)
	}
	if s6.Model != "small-1" || !s6.ViaGateway {
		t.Errorf("S6: %+v", s6)
	}
	noText(t, spans, "Where is order 1234?", "order_id", "shipping policy", "refund not allowed", "ships today")
}

// Acceptance step 7 (mapping): the Langfuse SDK's agent run, posted to the route.
func TestMapLangfuseAgent(t *testing.T) {
	srv := slice(t)
	// The server's clock is the real one and the fixture starts on 2026-01-01: keep its spans 3650 days.
	patchSettings(t, srv, `{"observability":{"traces":{"keep_days":3650}}}`)
	body, err := os.ReadFile("../../examples/traces/langfuse-agent.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, answer := srv.Do(t, "POST", "/otlp/v1/traces", string(body), "Content-Type", "application/json"); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, answer)
	}
	spans := traceSpans(t, srv, "5bf92f3577b34da6a3ce929d0e0e4736")
	if len(spans) != 4 {
		t.Fatalf("%d spans, want 4", len(spans))
	}
	var types []string
	for _, s := range spans {
		types = append(types, s.Type)
	}
	if want := []string{"agent", "tool", "span", "generation"}; !slices.Equal(types, want) {
		t.Errorf("types %v, want %v", types, want)
	}
	l1, l2, l3, l4 := spans[0], spans[1], spans[2], spans[3]
	if l1.UserID != "user-8" || l1.SessionID != "sess-50" || l1.Environment != "production" || l1.Release != "2.0.0" ||
		!slices.Equal(l1.Tags, []string{"lf"}) || l1.TraceName != "research-agent" || l1.Agent != "research-agent" ||
		!maps.Equal(l1.TraceMetadata, map[string]string{"team": "docs"}) || l1.Service != "lf-app" {
		t.Errorf("L1: %+v", l1)
	}
	if l2.Tool != "web_lookup" || l2.Environment != "production" {
		t.Errorf("L2: %+v", l2)
	}
	if l3.Level != "warning" || l3.Attributes["langfuse.observation.metadata.step"] != "2" {
		t.Errorf("L3: %+v", l3)
	}
	if _, ok := l3.Attributes["langfuse.observation.status_message"]; ok {
		t.Errorf("L3 keeps its status message: %v", l3.Attributes)
	}
	if l4.Model != "small-1" || l4.Kind != "client" {
		t.Errorf("L4: %+v", l4)
	}
	warnings := 0
	for _, s := range spans {
		if s.Level == "warning" {
			warnings++
		}
	}
	if warnings != 1 {
		t.Errorf("%d spans at level warning, want 1", warnings)
	}
	noText(t, spans, "What changed", "Three things", "release notes", "hits", "slow formatter", "Summarize")
}

// agent-run-2.json: the second run of the same agent, with its session, user, tool and model call.
func TestMapAgentRun2(t *testing.T) {
	srv := slice(t)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	body, err := os.ReadFile("../../examples/traces/agent-run-2.json")
	if err != nil {
		t.Fatal(err)
	}
	if out := ingest(in, srv, body, true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, "1af7651916cd43dd8448eb211c80319c")
	if len(spans) != 3 {
		t.Fatalf("%d spans, want 3", len(spans))
	}
	by := spansByID(spans)
	r1, r2, r3 := by["b7ad6b7169203341"], by["00f067aa0ba90211"], by["00f067aa0ba90212"]
	if r1.Type != "agent" || r1.SessionID != "sess-42" || r1.UserID != "user-7" ||
		!maps.Equal(r1.TraceMetadata, map[string]string{"plan": "pro"}) || r1.Environment != "staging" || r1.Release != "1.4.0" {
		t.Errorf("R1: %+v", r1)
	}
	if r2.Type != "tool" || r2.Tool != "lookup_order" || r2.ParentSpanID != r1.SpanID {
		t.Errorf("R2: %+v", r2)
	}
	rows := otelRows(t, srv)
	if len(rows) != 1 || r3.CallID != rows[0].ID || r3.Model != "small-1" || r3.Type != "generation" {
		t.Errorf("R3: %+v, rows %d", r3, len(rows))
	}
	noText(t, spans, "Has order 1234 shipped?", "shipped today", "order_id")
}
