// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"encoding/hex"
	"maps"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// MapSpanForTest maps one span built by hand: raw is its OTLP span (name, ids, times, kind, status, events),
// resource and own its attributes. span_map_test.go, in package otlp_test beside the ingest tests, builds its
// unit rows as spanIn through it.
func MapSpanForTest(raw *tracepb.Span, resource, own Attrs) core.SpanRecord {
	s := &spanIn{raw: raw, resource: resource, own: own, span: &Span{
		Name: raw.GetName(), TraceID: hex.EncodeToString(raw.GetTraceId()), SpanID: hex.EncodeToString(raw.GetSpanId()),
		Start: unixNano(raw.GetStartTimeUnixNano()), End: unixNano(raw.GetEndTimeUnixNano()),
	}}
	return mapSpanRecord(s)
}

// Every registered family has span rules and every span rule names a registered family, so a family renamed
// fails here and not in production. Test families register at rank 90 and above.
func TestSpanFamiliesRegistered(t *testing.T) {
	var names []string
	for _, f := range families() {
		if f.Rank < 90 {
			names = append(names, f.Name)
		}
	}
	slices.Sort(names)
	if keys := slices.Sorted(maps.Keys(spanFamilies)); !slices.Equal(keys, names) {
		t.Fatalf("span rules for %v, registered families %v", keys, names)
	}
}

// Each family's type rule answers requirement 3's type for each value; an absent attribute names no type.
func TestSpanTypeRules(t *testing.T) {
	for _, c := range []struct {
		family, name, attr, value, want string
	}{
		{"gen_ai", "x", "gen_ai.operation.name", "chat", "generation"},
		{"gen_ai", "x", "gen_ai.operation.name", "text_completion", "generation"},
		{"gen_ai", "x", "gen_ai.operation.name", "generate_content", "generation"},
		{"gen_ai", "x", "gen_ai.operation.name", "embeddings", "embedding"},
		{"gen_ai", "x", "gen_ai.operation.name", "invoke_agent", "agent"},
		{"gen_ai", "x", "gen_ai.operation.name", "create_agent", "agent"},
		{"gen_ai", "x", "gen_ai.operation.name", "invoke_runner", "agent"},
		{"gen_ai", "x", "gen_ai.operation.name", "invoke_workflow", "chain"},
		{"gen_ai", "x", "gen_ai.operation.name", "plan", "chain"},
		{"gen_ai", "x", "gen_ai.operation.name", "execute_tool", "tool"},
		{"gen_ai", "x", "gen_ai.operation.name", "retrieval", "retriever"},
		{"gen_ai", "x", "gen_ai.operation.name", "search_memory", "retriever"},
		{"gen_ai", "x", "gen_ai.operation.name", "update_memory", "tool"},
		{"gen_ai", "x", "gen_ai.operation.name", "mystery", "span"},
		{"gen_ai", "x", "", "", ""},
		{"llm", "x", "openinference.span.kind", "LLM", "generation"},
		{"llm", "x", "openinference.span.kind", "EMBEDDING", "embedding"},
		{"llm", "x", "openinference.span.kind", "TOOL", "tool"},
		{"llm", "x", "openinference.span.kind", "RETRIEVER", "retriever"},
		{"llm", "x", "openinference.span.kind", "RERANKER", "retriever"},
		{"llm", "x", "openinference.span.kind", "AGENT", "agent"},
		{"llm", "x", "openinference.span.kind", "CHAIN", "chain"},
		{"llm", "x", "openinference.span.kind", "GUARDRAIL", "guardrail"},
		{"llm", "x", "openinference.span.kind", "EVALUATOR", "evaluator"},
		{"llm", "x", "openinference.span.kind", "OTHER", "span"},
		{"llm", "x", "", "", ""},
		{"ai", "ai.toolCall", "", "", "tool"},
		{"ai", "ai.embed", "", "", "embedding"},
		{"ai", "ai.embedMany", "", "", "embedding"},
		{"ai", "ai.embed.doEmbed", "", "", "embedding"},
		{"ai", "ai.embedMany.doEmbed", "", "", "embedding"},
		{"ai", "ai.generateText.doGenerate", "", "", "generation"},
		{"ai", "ai.streamText.doStream", "", "", "generation"},
		{"ai", "ai.generateObject.doGenerate", "", "", "generation"},
		{"ai", "ai.streamObject.doStream", "", "", "generation"},
		{"ai", "ai.generateText", "", "", "chain"},
		{"ai", "ai.streamText", "", "", "chain"},
		{"ai", "ai.generateObject", "", "", "chain"},
		{"ai", "ai.streamObject", "", "", "chain"},
		{"ai", "lookup", "ai.operationId", "ai.toolCall", "tool"}, // ai.operationId over the span name
		{"ai", "ai.somethingElse", "", "", ""},
		{"traceloop", "x", "traceloop.span.kind", "workflow", "chain"},
		{"traceloop", "x", "traceloop.span.kind", "task", "span"},
		{"traceloop", "x", "traceloop.span.kind", "agent", "agent"},
		{"traceloop", "x", "traceloop.span.kind", "tool", "tool"},
		{"traceloop", "x", "traceloop.span.kind", "other", ""},
	} {
		own := Attrs{}
		if c.attr != "" {
			own[c.attr] = c.value
		}
		s := &spanIn{span: &Span{Name: c.name}, own: own, resource: Attrs{}}
		if got := spanFamilies[c.family].Type(s); got != c.want {
			t.Errorf("%s %s %s=%q: type %q, want %q", c.family, c.name, c.attr, c.value, got, c.want)
		}
	}
	for _, name := range []string{"bobr", "langfuse", "gen_ai_legacy"} {
		if spanFamilies[name].Type != nil {
			t.Errorf("%s has a type rule, want none", name)
		}
	}
}
