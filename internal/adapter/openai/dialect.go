// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// A host that speaks Chat Completions differs from OpenAI in the ways its vendor's dialect (Target.Dialect)
// declares: how the thinking level is sent, how a stream gets its usage, and whether the host reports a cost.
// The empty dialect is OpenAI's own, and sends exactly what the adapter sent before dialects.

// effortWord is the level as OpenAI writes it: max is xhigh.
func effortWord(l core.ThinkingLevel) string {
	if l == core.ThinkingMax {
		return "xhigh"
	}
	return string(l)
}

// writeThinking writes the level in the vendor's form, one key at most. An unset level writes nothing: the
// pipeline leaves it unset for a model that declares no levels, and such a model never gets a thinking field.
// The toggle forms send off for none and on for any other level.
func writeThinking(out map[string]any, l core.ThinkingLevel, form string) {
	if l == core.ThinkingUnset {
		return
	}
	on := l != core.ThinkingNone
	switch form {
	case core.DialectNone:
	case core.DialectReasoning:
		out["reasoning"] = map[string]any{"effort": effortWord(l)}
	case core.DialectThinkingType:
		kind := "disabled"
		if on {
			kind = "enabled"
		}
		out["thinking"] = map[string]any{"type": kind}
	case core.DialectEnableThinking:
		out["enable_thinking"] = on
	case core.DialectChatTemplateKwargs:
		out["chat_template_kwargs"] = map[string]any{"enable_thinking": on}
	default: // "" and reasoning_effort; the registry refuses any other value
		out["reasoning_effort"] = effortWord(l)
	}
}

// writeCostField asks the host for its cost when the dialect reads one: OpenRouter's usage: {include: true}.
func writeCostField(out map[string]any, d core.Dialect) {
	if d.CostField == core.DialectOpenRouter {
		out["usage"] = map[string]any{"include": true}
	}
}

// setStreamOptions asks for the stream's usage the way the host wants: stream_options.include_usage by default,
// and no stream_options at all for a host that sends usage unasked (always) or refuses the key (none). It
// replaces or removes a stream_options the caller sent in Extra.
func setStreamOptions(m map[string]json.RawMessage, d core.Dialect) {
	switch d.StreamUsage {
	case core.DialectAlways, core.DialectNone:
		delete(m, "stream_options")
	default:
		m["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	}
}

// reasoningText is the first of content and alt that is a non-empty JSON string: a host sends its reasoning in
// reasoning_content or in reasoning. A value that is not a string, such as an object, gives "".
func reasoningText(content, alt json.RawMessage) string {
	for _, raw := range []json.RawMessage{content, alt} {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// maxVendorCost bounds the cost a host may report: the ledger's numeric(18,9) holds less than 1e9 USD, and a
// row must never fail on what a vendor sent.
const maxVendorCost = 1e9

// vendorCost reads usage.cost, the cost an OpenRouter-style host reports, from an answer or a chunk. A missing
// or negative cost, one of maxVendorCost or more, or one that is not a number, is nil: the price table prices
// the call instead. So is the cost of a call the host served on the caller's own provider key (usage.is_byok):
// that is the host's fee, not what the call cost, which the provider bills directly.
func vendorCost(body []byte) *float64 {
	var v struct {
		Usage struct {
			Cost *float64 `json:"cost"`
			BYOK bool     `json:"is_byok"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &v) != nil || v.Usage.BYOK || v.Usage.Cost == nil || !(*v.Usage.Cost >= 0 && *v.Usage.Cost < maxVendorCost) {
		return nil
	}
	return v.Usage.Cost
}

// servedSpeed is the speed an answer, or one chunk of a streamed one, says it ran at, "" when it says none. An
// AI-SDK gateway says it in provider_metadata (metadataSpeeds), which it puts inside the choice: in
// choices[].message of an answer, and in choices[].delta of a stream's chunk, the last one with the finish reason
// and the usage. It is read at the answer's top level too, where an earlier form of the answer had it. Where the
// answer says more than one speed, any other than fast wins: a call bills the fast rate only when all it says is
// fast.
func servedSpeed(body []byte) string {
	if !bytes.Contains(body, []byte(`"provider_metadata"`)) { // most chunks of a stream: no second parse
		return ""
	}
	var v struct {
		ProviderMetadata json.RawMessage `json:"provider_metadata"`
		Choices          []struct {
			Message struct {
				ProviderMetadata json.RawMessage `json:"provider_metadata"`
			} `json:"message"`
			Delta struct {
				ProviderMetadata json.RawMessage `json:"provider_metadata"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	said := metadataSpeeds(nil, v.ProviderMetadata)
	for _, c := range v.Choices {
		said = metadataSpeeds(said, c.Message.ProviderMetadata)
		said = metadataSpeeds(said, c.Delta.ProviderMetadata)
	}
	speed := ""
	for _, s := range said {
		if s != core.SpeedFast {
			return s
		}
		speed = s
	}
	return speed
}

// metadataSpeeds appends to said each speed one provider_metadata object states: the gateway's own
// gateway.routing.speed first, then each key's usage.speed, where a model maker states its own, in key order. A
// value that is not an object, or a speed that is not a string, states none.
func metadataSpeeds(said []string, md json.RawMessage) []string {
	var byKey map[string]json.RawMessage
	if len(md) == 0 || json.Unmarshal(md, &byKey) != nil {
		return said
	}
	var gw struct {
		Routing struct {
			Speed string `json:"speed"`
		} `json:"routing"`
	}
	if json.Unmarshal(byKey["gateway"], &gw) == nil && gw.Routing.Speed != "" {
		said = append(said, gw.Routing.Speed)
	}
	for _, k := range slices.Sorted(maps.Keys(byKey)) {
		var m struct {
			Usage struct {
				Speed string `json:"speed"`
			} `json:"usage"`
		}
		if json.Unmarshal(byKey[k], &m) == nil && m.Usage.Speed != "" {
			said = append(said, m.Usage.Speed)
		}
	}
	return said
}

// servedFast reports whether an answer that said it ran at speed (servedSpeed, "" for none) was served fast: only
// when it says so. An answer that says nothing bills the standard rate, and its row says speed standard, so a host
// that stops saying it underbills where the ledger shows it, never overbills where it does not.
func servedFast(speed string) bool {
	return speed == core.SpeedFast
}

// countedUsage is the usage bobr counts for a stream whose host reports none: each class is its bytes over 4,
// rounded up, and UnitsCounted says bobr counted it.
func countedUsage(inBytes, outBytes, reasoningBytes int) *core.Usage {
	return &core.Usage{InputTokens: base.TokensFromBytes(inBytes), OutputTokens: base.TokensFromBytes(outBytes),
		ReasoningTokens: base.TokensFromBytes(reasoningBytes), UnitsCounted: true}
}

// inputBytes is the bytes of the text parts of the system prompt and every message: what the pipeline counts
// as a request's input.
func inputBytes(req *core.Request) int {
	n := 0
	count := func(parts []core.ContentPart) {
		for _, p := range parts {
			if p.Type == core.PartText {
				n += len(p.Text)
			}
		}
	}
	count(req.System)
	for _, m := range req.Messages {
		count(m.Content)
	}
	return n
}
