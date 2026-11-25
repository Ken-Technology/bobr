// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The seven families are registered at the ranks of spec 3.5: bobr 0 to traceloop 6. Test families
// register at rank 90 and above, after them.
func TestFamiliesRegistered(t *testing.T) {
	want := []string{"bobr", "gen_ai", "gen_ai_legacy", "langfuse", "ai", "llm", "traceloop"}
	fs := families()
	if len(fs) < len(want) {
		t.Fatalf("%d families, want at least %d", len(fs), len(want))
	}
	for i, name := range want {
		if fs[i].Name != name || fs[i].Rank != i {
			t.Errorf("family %d is %q at rank %d, want %q at rank %d", i, fs[i].Name, fs[i].Rank, name, i)
		}
	}
	for _, f := range fs[len(want):] {
		if f.Rank < 90 {
			t.Errorf("family %q at rank %d, want only test families after traceloop", f.Name, f.Rank)
		}
	}
}

// Each new family decides the spans it knows: model calls, outer spans and the spans that are not model
// calls; a lower rank decides first.
func TestClassifyNewFamilies(t *testing.T) {
	for _, c := range []struct {
		name     string
		spanName string
		attrs    Attrs
		want     Verdict
		family   string
	}{
		{"ai doStream", "ai.streamText.doStream", Attrs{}, ModelCall, "ai"},
		{"ai doGenerate with the SDK's gen_ai names", "ai.generateText.doGenerate",
			Attrs{"gen_ai.system": "openai.chat", "gen_ai.usage.input_tokens": "900"}, ModelCall, "ai"},
		{"ai embedMany", "ai.embedMany.doEmbed", Attrs{}, ModelCall, "ai"},
		{"ai outer generateText", "ai.generateText", Attrs{}, OuterSpan, "ai"},
		{"ai outer streamObject", "ai.streamObject", Attrs{}, OuterSpan, "ai"},
		{"ai toolCall", "ai.toolCall", Attrs{}, NotModel, "ai"},
		{"openinference EMBEDDING", "embed", Attrs{"openinference.span.kind": "EMBEDDING"}, ModelCall, "llm"},
		{"openinference llm in lowercase", "chat", Attrs{"openinference.span.kind": "llm"}, ModelCall, "llm"},
		{"openinference CHAIN", "chain", Attrs{"openinference.span.kind": "CHAIN"}, NotModel, "llm"},
		{"langfuse generation", "gen", Attrs{"langfuse.observation.type": "generation"}, ModelCall, "langfuse"},
		{"langfuse embedding", "emb", Attrs{"langfuse.observation.type": "embedding"}, ModelCall, "langfuse"},
		{"langfuse agent", "agent", Attrs{"langfuse.observation.type": "agent"}, NotModel, "langfuse"},
		{"openllmetry chat", "openai.chat", Attrs{"llm.request.type": "chat"}, ModelCall, "gen_ai_legacy"},
		{"openllmetry rerank", "rerank", Attrs{"llm.request.type": "rerank"}, NotModel, "gen_ai_legacy"},
		{"traceloop tool alone", "lookup.tool", Attrs{"traceloop.span.kind": "tool"}, NotModel, "gen_ai_legacy"},
		{"gen_ai over the older names", "chat small-1",
			Attrs{"gen_ai.operation.name": "chat", "llm.request.type": "chat"}, ModelCall, "gen_ai"},
		{"gen_ai agent over the older names", "invoke_agent",
			Attrs{"gen_ai.operation.name": "invoke_agent", "llm.request.type": "chat"}, NotModel, "gen_ai"},
		{"a span named ai without the dot", "aisle", Attrs{}, NotModel, ""},
	} {
		s := testSpan(c.attrs)
		s.Name = c.spanName
		v, f := classify(s)
		name := ""
		if f != nil {
			name = f.Name
		}
		if v != c.want || name != c.family {
			t.Errorf("%s: %v by %q, want %v by %q", c.name, v, name, c.want, c.family)
		}
	}
}

// A model call's operation word comes from the family that knows the span, never from another family's.
func TestNewFamiliesOperationWords(t *testing.T) {
	for _, c := range []struct {
		spanName string
		attrs    Attrs
		want     string
	}{
		{"ai.streamText.doStream", Attrs{}, "app-1.stream-text"},
		{"ai.generateObject.doGenerate", Attrs{}, "app-1.generate-object"},
		{"ai.embedMany.doEmbed", Attrs{}, "app-1.embed"},
		{"ai.generateText.doGenerate", Attrs{"ai.telemetry.functionId": "Pick Gifts"}, "pick-gifts"},
		{"x", Attrs{"openinference.span.kind": "LLM"}, "app-1.chat"},
		{"x", Attrs{"openinference.span.kind": "EMBEDDING"}, "app-1.embeddings"},
		{"x", Attrs{"langfuse.observation.type": "generation"}, "app-1.generation"},
		{"x", Attrs{"langfuse.observation.type": "embedding"}, "app-1.embedding"},
		{"x", Attrs{"llm.request.type": "embedding"}, "app-1.embedding"},
	} {
		c.attrs[attrServiceName] = "app-1"
		s := testSpan(c.attrs)
		s.Name = c.spanName
		v, f := classify(s)
		if v != ModelCall {
			t.Fatalf("%s %v: %v", c.spanName, c.attrs, v)
		}
		if got := operationName(mapSpan(s, f), nil); got != c.want {
			t.Errorf("%s %v: operation %q, want %q", c.spanName, c.attrs, got, c.want)
		}
	}
}

// Each family's "includes cache" and "includes reasoning" rules, as read in its project's source, make the
// counts disjoint; with the rule the other way the same numbers give another input. The Langfuse rule is
// false for its own disjoint keys and true for a provider's raw prompt_tokens with a detail key.
func TestIncludesCacheRules(t *testing.T) {
	const usage = "langfuse.observation.usage_details"
	for _, c := range []struct {
		name         string
		spanName     string
		attrs        Attrs
		family       string // the family that gives the input and the output
		hasCache     bool
		input        int64
		hasReasoning bool
		output       int64
	}{
		{"openllmetry anthropic", "anthropic.chat", Attrs{"llm.request.type": "chat", "gen_ai.system": "Anthropic",
			"gen_ai.usage.prompt_tokens": "1500", "gen_ai.usage.cache_read_input_tokens": "1000",
			"gen_ai.usage.cache_creation_input_tokens": "200", "gen_ai.usage.completion_tokens": "40"},
			"gen_ai_legacy", true, 300, false, 40},
		{"openllmetry openai", "openai.chat", Attrs{"llm.request.type": "chat", "gen_ai.system": "openai",
			"gen_ai.usage.prompt_tokens": "1200", "gen_ai.usage.cache_read_input_tokens": "1000",
			"gen_ai.usage.completion_tokens": "80", "gen_ai.usage.reasoning_tokens": "30"},
			"gen_ai_legacy", true, 200, true, 50},
		{"langfuse disjoint keys", "gen", Attrs{"langfuse.observation.type": "generation",
			usage: `{"input":400,"output":90,"total":790,"input_cached_tokens":300,"output_reasoning_tokens":20}`},
			"langfuse", false, 400, false, 90},
		{"langfuse langchain keys", "gen", Attrs{"langfuse.observation.type": "generation",
			usage: `{"input":400,"output":90,"total":790,"input_cache_read":300,"output_reasoning":20}`},
			"langfuse", false, 400, false, 90},
		{"langfuse raw prompt_tokens", "gen", Attrs{"langfuse.observation.type": "generation",
			usage: `{"prompt_tokens":700,"completion_tokens":90,"total_tokens":790,"cache_read_input_tokens":300,"reasoning_tokens":20}`},
			"langfuse", true, 400, true, 70},
		{"ai v5 openai", "ai.streamText.doStream", Attrs{"ai.model.provider": "openai.chat",
			"ai.usage.inputTokens": "900", "ai.usage.cachedInputTokens": "600",
			"ai.usage.outputTokens": "120", "ai.usage.reasoningTokens": "20"},
			"ai", true, 300, true, 100},
		{"ai v5 anthropic", "ai.streamText.doStream", Attrs{"ai.model.provider": "anthropic.messages",
			"ai.usage.inputTokens": "300", "ai.usage.cachedInputTokens": "600", "ai.usage.outputTokens": "120"},
			"ai", false, 300, false, 120},
		{"ai v5 google", "ai.streamText.doStream", Attrs{"ai.model.provider": "google.generative-ai",
			"ai.usage.inputTokens": "900", "ai.usage.cachedInputTokens": "600",
			"ai.usage.outputTokens": "120", "ai.usage.reasoningTokens": "20"},
			"ai", true, 300, false, 120},
		{"ai v6 anthropic", "ai.generateText.doGenerate", Attrs{"ai.model.provider": "anthropic.messages",
			"ai.usage.inputTokens": "1000", "ai.usage.inputTokenDetails.noCacheTokens": "300",
			"ai.usage.inputTokenDetails.cacheReadTokens": "600", "ai.usage.inputTokenDetails.cacheWriteTokens": "100",
			"ai.usage.cachedInputTokens": "600", "ai.usage.outputTokens": "120"},
			"ai", true, 300, false, 120},
		{"ai v4", "ai.generateText.doGenerate", Attrs{"ai.model.provider": "openai.chat",
			"ai.usage.promptTokens": "900", "ai.usage.completionTokens": "120"},
			"ai", true, 900, false, 120},
		{"openinference", "ChatCompletion", Attrs{"openinference.span.kind": "LLM",
			"llm.token_count.prompt": "2000", "llm.token_count.prompt_details.cache_read": "1500",
			"llm.token_count.completion": "80", "llm.token_count.completion_details.reasoning": "30"},
			"llm", true, 500, true, 50},
	} {
		s := testSpan(c.attrs)
		s.Name = c.spanName
		v, f := classify(s)
		if v != ModelCall || f.Name != c.family {
			t.Fatalf("%s: %v, want a model call", c.name, v)
		}
		m := mapSpan(s, f)
		in, out := m.from[FieldInput], m.from[FieldOutput]
		if in == nil || in.Name != c.family || out == nil || out.Name != c.family {
			t.Fatalf("%s: input from %v, output from %v, want %s", c.name, in, out, c.family)
		}
		if got := in.InputHasCache(s); got != c.hasCache {
			t.Errorf("%s: input has cache %v, want %v", c.name, got, c.hasCache)
		}
		if got := out.OutputHasReasoning(s); got != c.hasReasoning {
			t.Errorf("%s: output has reasoning %v, want %v", c.name, got, c.hasReasoning)
		}
		u := buildRow("demo", m).Usage
		if u.InputTokens != c.input || u.OutputTokens != c.output {
			t.Errorf("%s: input %d output %d, want %d and %d", c.name, u.InputTokens, u.OutputTokens, c.input, c.output)
		}
		// The rule the other way: the input as it came, or less the cache. Where the span has a cache
		// count, the numbers must tell the two apart.
		raw, cache := m.int(FieldInput), m.int(FieldCacheRead)+m.int(FieldCacheWrite)
		other := max(0, raw-cache)
		if c.hasCache {
			other = raw
		}
		if cache > 0 && other == c.input {
			t.Errorf("%s: the other rule gives the same input %d", c.name, other)
		}
	}
}

// No fixture holds a key or an Authorization header (constraint 3).
func TestFixturesHoldNoSecrets(t *testing.T) {
	files, err := filepath.Glob("../../examples/otel/fixtures/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 7 { // genai-chat, the five families' and expected.json
		t.Fatalf("%d fixture files: %v", len(files), files)
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"Authorization", "Bearer", "sk-", "bobr_"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s holds %q", file, bad)
			}
		}
	}
}
