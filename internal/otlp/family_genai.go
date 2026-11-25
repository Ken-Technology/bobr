// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "github.com/Ken-Technology/bobr/internal/otel/semconv"

// The gen_ai.* family under its current names: the OpenTelemetry GenAI semantic conventions, as vendored in
// third_party/semantic-conventions-genai. Their input count includes the cache read and write tokens, and
// their output count includes the reasoning tokens.

// Names this family reads that the vendored GenAI registry does not hold.
const (
	// attrUsageCost is a reported cost in USD, as Opik and Langfuse read it; bobr's exporter writes it too.
	attrUsageCost = "gen_ai.usage.cost"
	// attrCacheCreation is the cache write count under the name some instrumentations write; the
	// registry's name is gen_ai.usage.cache_write.input_tokens, read first.
	attrCacheCreation = "gen_ai.usage.cache_creation.input_tokens"
	// General names, not GenAI names, that spec 3.5 reads under this family.
	attrErrorType = "error.type"
	attrUserID    = "user.id"
	attrSessionID = "session.id"
)

func init() {
	always := func(*Span) bool { return true }
	Register(Family{
		Name: "gen_ai",
		Rank: 1,
		Classify: func(s *Span) Verdict {
			switch s.Attrs[semconv.GenAIOperationName] {
			case "":
				return NotMine
			case semconv.GenAIOperationNameChat, semconv.GenAIOperationNameTextCompletion,
				semconv.GenAIOperationNameGenerateContent, semconv.GenAIOperationNameEmbeddings:
				return ModelCall
			}
			return NotModel // invoke_agent, create_agent, execute_tool, retrieval, ...
		},
		OpWord: func(s *Span) string { return s.Attrs[semconv.GenAIOperationName] },
		Fields: map[Field][]string{
			FieldModel:         {semconv.GenAIResponseModel, semconv.GenAIRequestModel},
			FieldProvider:      {semconv.GenAIProviderName},
			FieldInput:         {semconv.GenAIUsageInputTokens},
			FieldCacheRead:     {semconv.GenAIUsageCacheReadInputTokens},
			FieldCacheWrite:    {semconv.GenAIUsageCacheWriteInputTokens, attrCacheCreation},
			FieldReasoning:     {semconv.GenAIUsageReasoningOutputTokens},
			FieldOutput:        {semconv.GenAIUsageOutputTokens},
			FieldCost:          {attrUsageCost},
			FieldFinishReason:  {semconv.GenAIResponseFinishReasons},
			FieldErrorType:     {attrErrorType},
			FieldUnit:          {attrUserID},
			FieldSession:       {semconv.GenAIConversationID, attrSessionID},
			FieldPromptName:    {semconv.GenAIPromptName},
			FieldPromptVersion: {semconv.GenAIPromptVersion},
		},
		InputHasCache:      always, // the registry: cache reads and writes SHOULD be included in input_tokens
		OutputHasReasoning: always, // the registry: reasoning tokens SHOULD be included in output_tokens
		Text: []TextSource{
			{Attr: semconv.GenAISystemInstructions, Side: "system", Shape: TextJSON},
			{Attr: semconv.GenAIInputMessages, Side: "input", Shape: TextJSON},
			{Attr: semconv.GenAIOutputMessages, Side: "output", Shape: TextJSON},
		},
	})
}
