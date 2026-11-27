// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import "github.com/Ken-Technology/bobr/internal/core"

// The other ledger metrics, each a ratio of two unit columns. The latency percentiles are not here: the report
// computes them from a sample of units, with a bootstrap.
//
//   - cost_per_ok_call: every attempt's cost over the calls that got an answer. A cheap arm that fails often
//     costs more per good answer.
//   - error_rate: the calls with no ok attempt after every fallback, as the caller saw them.
//   - fallback_rate: the calls that took more than one attempt.
//   - latency_ms: a call's time from its first attempt's start to its last attempt's end.
//   - ttft_ms: the time to first token of streamed ok calls, over those calls.
//   - input_tokens, output_tokens, reasoning_tokens: per call, summed over its attempts.
//   - cache_read_share: the share of the prompt's tokens the vendor's prompt cache served: cache read tokens over
//     input, cache read and cache write tokens (core.Usage counts input tokens without the cache).
//   - response_cache_hit_rate: the calls bobr's response cache answered. The cache keys per operation and
//     variant, so an arm never serves another arm's answer.
//   - calls_per_unit: descriptive, never decides.
func init() {
	for _, m := range []struct {
		name, better string
		num, den     core.UnitColumn
	}{
		{"cost_per_ok_call", core.BetterLower, core.UnitColCost, core.UnitColOKCalls},
		{"error_rate", core.BetterLower, core.UnitColErrorCalls, core.UnitColCalls},
		{"fallback_rate", core.BetterLower, core.UnitColFallbackCalls, core.UnitColCalls},
		{"latency_ms", core.BetterLower, core.UnitColLatencyMS, core.UnitColCalls},
		{"ttft_ms", core.BetterLower, core.UnitColTTFTMS, core.UnitColTTFTCalls},
		{"input_tokens", core.BetterLower, core.UnitColInputTokens, core.UnitColCalls},
		{"output_tokens", core.BetterLower, core.UnitColOutputTokens, core.UnitColCalls},
		{"reasoning_tokens", core.BetterLower, core.UnitColReasoningTokens, core.UnitColCalls},
		{"cache_read_share", core.BetterHigher, core.UnitColCacheReadTokens, core.UnitColPromptTokens},
		{"response_cache_hit_rate", core.BetterHigher, core.UnitColCacheHits, core.UnitColCalls},
	} {
		Default.Register(Call(m.name, m.better, m.num, m.den))
	}
	Default.Register(DescriptiveCall("calls_per_unit", core.UnitColCalls, core.UnitColOne))
}
