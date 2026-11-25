// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "strings"

// The bobr.* family: the attributes bobr's SDK helpers write on a span. Its counts have the ledger's own
// meaning: input without cache, output without reasoning.

func init() {
	Register(Family{
		Name: "bobr",
		Rank: 0,
		Classify: func(s *Span) Verdict {
			if s.Attrs["bobr.operation"] == "" {
				return NotMine
			}
			for k := range s.Attrs {
				if strings.HasPrefix(k, "bobr.usage.") {
					return ModelCall
				}
			}
			return NotModel
		},
		Fields: map[Field][]string{
			FieldOperation:     {"bobr.operation"},
			FieldGroup:         {"bobr.group"},
			FieldModel:         {"bobr.model"},
			FieldProvider:      {"bobr.vendor"},
			FieldInput:         {"bobr.usage.input_tokens"},
			FieldCacheRead:     {"bobr.usage.cache_read_tokens"},
			FieldCacheWrite:    {"bobr.usage.cache_write_tokens"},
			FieldReasoning:     {"bobr.usage.reasoning_tokens"},
			FieldOutput:        {"bobr.usage.output_tokens"},
			FieldCost:          {"bobr.cost.usd"},
			FieldFinishReason:  {"bobr.finish_reason"},
			FieldErrorType:     {"bobr.error_kind"},
			FieldTenant:        {"bobr.tenant"},
			FieldEntity:        {"bobr.entity"},
			FieldUnit:          {"bobr.unit"},
			FieldSession:       {"bobr.session"},
			FieldPromptName:    {"bobr.prompt.name"},
			FieldPromptVersion: {"bobr.prompt.version"},
		},
	})
}
