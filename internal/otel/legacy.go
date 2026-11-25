// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/otel/semconv"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The older names some backends still read. The pinned conventions no longer list them, so semconv has no
// constant for them.
const (
	attrLegacySystem           = "gen_ai.system"                  // now gen_ai.provider.name
	attrLegacyPromptTokens     = "gen_ai.usage.prompt_tokens"     // now gen_ai.usage.input_tokens
	attrLegacyCompletionTokens = "gen_ai.usage.completion_tokens" // now gen_ai.usage.output_tokens
)

// applyLegacy adds, on each attempt span (spans[1:]), gen_ai.system beside gen_ai.provider.name and the older
// usage names beside gen_ai.usage.input_tokens and gen_ai.usage.output_tokens, each with the current one's
// value and only when the current one is there. The call span gets nothing: usage stays on attempt spans.
func applyLegacy(spans []*tracepb.Span) {
	if len(spans) < 2 {
		return
	}
	older := map[string]string{
		semconv.GenAIProviderName:      attrLegacySystem,
		semconv.GenAIUsageInputTokens:  attrLegacyPromptTokens,
		semconv.GenAIUsageOutputTokens: attrLegacyCompletionTokens,
	}
	for _, s := range spans[1:] {
		a := attrs(s.Attributes)
		for _, kv := range s.Attributes {
			if name, ok := older[kv.Key]; ok {
				a.add(name, proto.Clone(kv.Value).(*commonpb.AnyValue))
			}
		}
		s.Attributes = a
	}
}
