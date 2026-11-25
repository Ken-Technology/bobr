// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "strings"

// The ai.* family: the Vercel AI SDK's telemetry (vercel/ai). Each call makes an outer span named after the
// function (ai.generateText) and one inner span per model call (ai.generateText.doGenerate); only the inner
// span becomes a row. The SDK also writes some gen_ai.* names on the inner span (gen_ai.system,
// gen_ai.request.model, gen_ai.usage.input_tokens) but no gen_ai.operation.name, so this family decides the
// span while the gen_ai families' lower ranks still win the fields they share.

// aiModelSpans are the names of the inner spans, one per model call.
var aiModelSpans = map[string]bool{
	"ai.generateText.doGenerate":   true,
	"ai.streamText.doStream":       true,
	"ai.generateObject.doGenerate": true,
	"ai.streamObject.doStream":     true,
	"ai.embed.doEmbed":             true,
	"ai.embedMany.doEmbed":         true,
}

// aiOuterSpans are the names of the spans around them.
var aiOuterSpans = map[string]bool{
	"ai.generateText":   true,
	"ai.streamText":     true,
	"ai.generateObject": true,
	"ai.streamObject":   true,
	"ai.embed":          true,
	"ai.embedMany":      true,
}

// aiOpWords is the operation word of each function, the middle part of a model call span's name.
var aiOpWords = map[string]string{
	"generateText":   "generate-text",
	"streamText":     "stream-text",
	"generateObject": "generate-object",
	"streamObject":   "stream-object",
	"embed":          "embed",
	"embedMany":      "embed",
}

// aiV6 reports whether the span holds the input details the SDK writes from v6 on.
func aiV6(s *Span) bool {
	for _, k := range []string{"noCacheTokens", "cacheReadTokens", "cacheWriteTokens"} {
		if s.Attrs["ai.usage.inputTokenDetails."+k] != "" {
			return true
		}
	}
	return false
}

func init() {
	Register(Family{
		Name: "ai",
		Rank: 4,
		Classify: func(s *Span) Verdict {
			switch {
			case aiModelSpans[s.Name]:
				return ModelCall
			case aiOuterSpans[s.Name]:
				return OuterSpan
			case strings.HasPrefix(s.Name, "ai."):
				return NotModel // ai.toolCall
			}
			return NotMine
		},
		OpWord: func(s *Span) string {
			if !aiModelSpans[s.Name] {
				return ""
			}
			return aiOpWords[strings.Split(s.Name, ".")[1]]
		},
		// ai.embed.doEmbed and ai.embedMany.doEmbed write their token count only as ai.usage.tokens (ai@5.0.0
		// embed/embed.ts and embed-many.ts), with no cache count, so the cache rule leaves it as it is.
		Fields: map[Field][]string{
			FieldOperation:    {"ai.telemetry.functionId"},
			FieldModel:        {"ai.response.model", "ai.model.id"},
			FieldProvider:     {"ai.model.provider"},
			FieldInput:        {"ai.usage.inputTokens", "ai.usage.promptTokens", "ai.usage.tokens"},
			FieldCacheRead:    {"ai.usage.cachedInputTokens"},
			FieldCacheWrite:   {"ai.usage.inputTokenDetails.cacheWriteTokens"},
			FieldReasoning:    {"ai.usage.reasoningTokens"},
			FieldOutput:       {"ai.usage.outputTokens", "ai.usage.completionTokens"},
			FieldFinishReason: {"ai.response.finishReason"},
			FieldUnit:         {"ai.telemetry.metadata.userId"},
			FieldSession:      {"ai.telemetry.metadata.sessionId"},
		},
		// Checked per version. v4 (ai@4.3.19) writes ai.usage.promptTokens and no cache count, so the rule
		// does not change its rows. v5 (ai@5.0.292, stream-text.ts) writes ai.usage.inputTokens as the
		// provider gives it: @ai-sdk/openai@2.0.143 sets it to OpenAI's prompt_tokens, which counts the
		// cached tokens, but @ai-sdk/anthropic@2.0.115 sets it to Anthropic's input_tokens, which leaves
		// cache_read_input_tokens (ai.usage.cachedInputTokens) out. v6 (ai@6.0.336, generate-text.ts)
		// writes ai.usage.inputTokens as the total, with ai.usage.inputTokenDetails.* beside it;
		// @ai-sdk/anthropic@3.0.143 makes that total input + cache read + cache write.
		// The Anthropic exception applies only to a span without gen_ai.usage.input_tokens. The SDK writes
		// that name on every v5 and v6 model call span, and its lower rank wins the input, so the gen_ai
		// rule (cache included) applies there and a v5 Anthropic row undercounts its input until the engine
		// reads the token fields of the family that decided the span first.
		InputHasCache: func(s *Span) bool {
			return aiV6(s) || !strings.Contains(strings.ToLower(s.Attrs["ai.model.provider"]), "anthropic")
		},
		// v5's ai.usage.outputTokens counts the reasoning tokens for OpenAI (completion_tokens) but not for
		// Google (@ai-sdk/google@2.0.113: candidatesTokenCount, with thoughtsTokenCount apart); v6's is the
		// total, text and reasoning. v4 writes no reasoning count. As with the input, the Google exception
		// applies only to a span without gen_ai.usage.output_tokens, which the SDK writes on every v5 and v6
		// model call span.
		OutputHasReasoning: func(s *Span) bool {
			if s.Attrs["ai.usage.reasoningTokens"] == "" {
				return false
			}
			return aiV6(s) || !strings.HasPrefix(strings.ToLower(s.Attrs["ai.model.provider"]), "google")
		},
		Text: []TextSource{
			{Attr: "ai.prompt.messages", Side: "input", Shape: TextJSON},
			{Attr: "ai.response.text", Side: "output", Shape: TextPlain},
		},
	})
}
