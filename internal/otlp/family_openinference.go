// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "strings"

// The llm.* family: OpenInference's semantic conventions (Arize-ai/openinference), which Phoenix and Arize
// read. Every span says what it is in openinference.span.kind. Names read in
// openinference-semantic-conventions v0.1.47 (semconv/trace/__init__.py).

const attrOpenInferenceKind = "openinference.span.kind"

// openInferenceOpWords are the span kinds of a model call and their operation words. Every other kind
// (CHAIN, TOOL, AGENT, RETRIEVER, RERANKER, GUARDRAIL, EVALUATOR, PROMPT, DECISION, HUMAN, UNKNOWN) is not a
// model call.
var openInferenceOpWords = map[string]string{"LLM": "chat", "EMBEDDING": "embeddings"}

func init() {
	Register(Family{
		Name: "llm",
		Rank: 5,
		Classify: func(s *Span) Verdict {
			kind := strings.ToUpper(s.Attrs[attrOpenInferenceKind])
			switch {
			case kind == "":
				return NotMine
			case openInferenceOpWords[kind] != "":
				return ModelCall
			}
			return NotModel
		},
		OpWord: func(s *Span) string { return openInferenceOpWords[strings.ToUpper(s.Attrs[attrOpenInferenceKind])] },
		Fields: map[Field][]string{
			FieldModel:        {"llm.model_name", "embedding.model_name"},
			FieldProvider:     {"llm.provider", "llm.system"},
			FieldInput:        {"llm.token_count.prompt"},
			FieldCacheRead:    {"llm.token_count.prompt_details.cache_read"},
			FieldCacheWrite:   {"llm.token_count.prompt_details.cache_write"},
			FieldReasoning:    {"llm.token_count.completion_details.reasoning"},
			FieldOutput:       {"llm.token_count.completion"},
			FieldCost:         {"llm.cost.total"},
			FieldFinishReason: {"llm.finish_reason"},
			// user.id and session.id are in the gen_ai family too, at a lower rank; listed here to keep
			// this table whole.
			FieldUnit:    {attrUserID},
			FieldSession: {attrSessionID},
			// The conventions name no prompt template attribute but its version; an app may set the name.
			FieldPromptName:    {"llm.prompt_template.name"},
			FieldPromptVersion: {"llm.prompt_template.version"},
		},
		// The prompt count includes the cache read and write tokens. Read in
		// openinference-instrumentation-anthropic v3.3.9 _utils.py _get_token_counts (llm.token_count.prompt
		// is input_tokens + cache_creation_input_tokens + cache_read_input_tokens) and in
		// openinference-instrumentation-openai v0.1.77 _response_attributes_extractor.py (OpenAI's
		// prompt_tokens as it comes, which counts the cached tokens, with cached_tokens as cache_read).
		InputHasCache: func(*Span) bool { return true },
		// The completion count includes the reasoning tokens: the OpenAI instrumentation writes
		// completion_tokens as it comes, with completion_tokens_details.reasoning_tokens as
		// llm.token_count.completion_details.reasoning.
		OutputHasReasoning: func(*Span) bool { return true },
		Text: []TextSource{
			{Attr: "llm.input_messages", Side: "input", Shape: TextIndexed, RoleKey: "message.role", ContentKey: "message.content"},
			{Attr: "llm.output_messages", Side: "output", Shape: TextIndexed, RoleKey: "message.role", ContentKey: "message.content"},
		},
	})
}
