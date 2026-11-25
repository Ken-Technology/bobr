// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "encoding/json"

// The langfuse.* family: the attributes the Langfuse SDKs (v3 for Python, v4 for JS) write on each
// observation, and that apps exporting to Langfuse set themselves. The usage and the cost are JSON objects
// in one attribute each; "attr#key" reads one key of them.

const (
	attrLangfuseType  = "langfuse.observation.type"
	attrLangfuseUsage = "langfuse.observation.usage_details"
	attrLangfuseCost  = "langfuse.observation.cost_details"
)

// langfuseModelTypes are the observation types of a model call: the SDKs' "generation-like" types
// (ObservationTypeGenerationLike in langfuse-python v3.15.0 _client/constants.py). Every other type (span,
// event, agent, tool, chain, retriever, evaluator, guardrail) is not a model call.
var langfuseModelTypes = map[string]bool{"generation": true, "embedding": true}

// langfuseRawKey reports whether the usage details hold a provider's raw key (prompt_tokens) and not
// Langfuse's own (input). It decodes the details once per call, where reading each key would decode them
// once per key.
func langfuseRawKey(s *Span, own, raw string) bool {
	var usage map[string]any
	if json.Unmarshal([]byte(s.Attrs[attrLangfuseUsage]), &usage) != nil {
		return false
	}
	set := func(v any) bool { return v != nil && v != "" } // read's rule: null and "" are absent
	return !set(usage[own]) && set(usage[raw])
}

func init() {
	Register(Family{
		Name: "langfuse",
		Rank: 3,
		Classify: func(s *Span) Verdict {
			switch t := s.Attrs[attrLangfuseType]; {
			case t == "":
				return NotMine
			case langfuseModelTypes[t]:
				return ModelCall
			}
			return NotModel
		},
		OpWord: func(s *Span) string {
			if t := s.Attrs[attrLangfuseType]; langfuseModelTypes[t] {
				return t
			}
			return ""
		},
		Fields: map[Field][]string{
			FieldModel: {"langfuse.observation.model.name"},
			FieldInput: {attrLangfuseUsage + "#input", attrLangfuseUsage + "#prompt_tokens"},
			FieldCacheRead: {attrLangfuseUsage + "#input_cached_tokens", attrLangfuseUsage + "#cache_read_input_tokens",
				attrLangfuseUsage + "#input_cache_read"},
			FieldCacheWrite: {attrLangfuseUsage + "#cache_creation_input_tokens", attrLangfuseUsage + "#input_cache_creation"},
			FieldReasoning: {attrLangfuseUsage + "#output_reasoning_tokens", attrLangfuseUsage + "#reasoning_tokens",
				attrLangfuseUsage + "#output_reasoning"},
			FieldOutput: {attrLangfuseUsage + "#output", attrLangfuseUsage + "#completion_tokens"},
			FieldCost:   {attrLangfuseCost + "#total"},
			// The SDKs write user.id and session.id, which the gen_ai family reads; Langfuse's server also
			// takes these names (TRACE_COMPAT_USER_ID and TRACE_COMPAT_SESSION_ID).
			FieldUnit:          {"langfuse.user.id"},
			FieldSession:       {"langfuse.session.id"},
			FieldPromptName:    {"langfuse.observation.prompt.name"},
			FieldPromptVersion: {"langfuse.observation.prompt.version"},
		},
		// Langfuse's own keys are disjoint: the SDKs take each detail count out of "input" and "output".
		// Read in langfuse-js v4.6.1 packages/openai/src/parseOpenAI.ts (input is prompt_tokens minus every
		// prompt_tokens_details count, written as input_<key>, so cached_tokens becomes input_cached_tokens;
		// the same for output and output_reasoning_tokens) and in langfuse-python v3.15.0
		// langchain/CallbackHandler.py _parse_usage_model (input_cache_read, output_reasoning, each taken out
		// of input or output). But langfuse-python v3.15.0 openai.py _parse_usage keeps OpenAI's raw usage
		// (prompt_tokens, completion_tokens) for Langfuse's server to split, and a provider's raw
		// prompt_tokens counts the cached tokens. So the input includes the cache when it was read from
		// prompt_tokens, that is when there is no "input" key.
		InputHasCache: func(s *Span) bool { return langfuseRawKey(s, "input", "prompt_tokens") },
		// The same for the output: a raw completion_tokens counts the reasoning tokens, "output" does not.
		OutputHasReasoning: func(s *Span) bool { return langfuseRawKey(s, "output", "completion_tokens") },
		Text: []TextSource{
			{Attr: "langfuse.observation.input", Side: "input", Shape: TextJSON},
			{Attr: "langfuse.observation.output", Side: "output", Shape: TextJSON},
		},
	})
}
