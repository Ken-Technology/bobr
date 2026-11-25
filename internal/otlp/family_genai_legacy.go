// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "strings"

// The gen_ai.* family under its older names, as OpenLLMetry (traceloop/openllmetry) wrote them before its
// move to the current GenAI names: gen_ai.usage.prompt_tokens and gen_ai.usage.completion_tokens, read up to
// v0.47.5 (v0.48.0 writes gen_ai.usage.input_tokens), and the llm.* names of its early releases (v0.15.0
// still writes llm.vendor and llm.usage.prompt_tokens). Its spans say what they are in llm.request.type, and
// its workflow, task, agent and tool spans in traceloop.span.kind.

// legacyRequestTypes are the llm.request.type values of a model call.
var legacyRequestTypes = map[string]bool{"chat": true, "completion": true, "embedding": true}

func init() {
	Register(Family{
		Name: "gen_ai_legacy",
		Rank: 2,
		Classify: func(s *Span) Verdict {
			if t := s.Attrs["llm.request.type"]; t != "" {
				if legacyRequestTypes[t] {
					return ModelCall
				}
				return NotModel // rerank, unknown
			}
			if s.Attrs["traceloop.span.kind"] != "" {
				return NotModel // workflow, task, agent, tool
			}
			return NotMine
		},
		OpWord: func(s *Span) string { return s.Attrs["llm.request.type"] },
		Fields: map[Field][]string{
			FieldModel:        {"gen_ai.response.model", "gen_ai.request.model", "llm.response.model", "llm.request.model"},
			FieldProvider:     {"gen_ai.system", "llm.vendor"},
			FieldInput:        {"gen_ai.usage.prompt_tokens", "llm.usage.prompt_tokens"},
			FieldCacheRead:    {"gen_ai.usage.cache_read_input_tokens"},
			FieldCacheWrite:   {"gen_ai.usage.cache_creation_input_tokens"},
			FieldReasoning:    {"gen_ai.usage.reasoning_tokens", "llm.usage.reasoning_tokens"},
			FieldOutput:       {"gen_ai.usage.completion_tokens", "llm.usage.completion_tokens"},
			FieldFinishReason: {"gen_ai.completion.0.finish_reason", "llm.response.finish_reason"},
			FieldErrorType:    {attrErrorType},
		},
		// The prompt count includes the cache read and write tokens. Read in OpenLLMetry v0.47.5:
		// opentelemetry-instrumentation-anthropic/__init__.py writes gen_ai.usage.prompt_tokens as
		// input_tokens + cache_read_input_tokens + cache_creation_input_tokens, and
		// opentelemetry-instrumentation-openai/shared/__init__.py writes OpenAI's prompt_tokens as it comes,
		// which counts the cached tokens (prompt_tokens_details.cached_tokens) too.
		InputHasCache: func(*Span) bool { return true },
		// The completion count includes the reasoning tokens for OpenAI only. Read in OpenLLMetry v0.47.5:
		// opentelemetry-instrumentation-openai/shared/chat_wrappers.py writes OpenAI's completion_tokens as
		// they come, which count completion_tokens_details.reasoning_tokens too, and the reasoning count in
		// gen_ai.usage.reasoning_tokens; the Anthropic instrumentation writes no reasoning count. The
		// provider is read as the provider field is: gen_ai.system, else the early llm.vendor.
		OutputHasReasoning: func(s *Span) bool {
			provider := s.Attrs["gen_ai.system"]
			if provider == "" {
				provider = s.Attrs["llm.vendor"]
			}
			return strings.HasPrefix(strings.ToLower(provider), "openai")
		},
		Text: []TextSource{
			{Attr: "gen_ai.prompt", Side: "input", Shape: TextIndexed, RoleKey: "role", ContentKey: "content"},
			{Attr: "gen_ai.completion", Side: "output", Shape: TextIndexed, RoleKey: "role", ContentKey: "content"},
		},
	})

	// traceloop.* only fills fields: the association properties OpenLLMetry copies onto every span.
	Register(Family{
		Name: "traceloop",
		Rank: 6,
		Fields: map[Field][]string{
			FieldTenant: {"traceloop.association.properties.customer_id"},
		},
	})
}
