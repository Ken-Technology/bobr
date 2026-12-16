// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Wire is what a route entry is sent for a level: the vendor's word for it and the request fields that carry it.
type Wire struct {
	Word   string         // "Xhigh", "Off", "On", "1024 tokens"; "" when nothing is sent
	Fields map[string]any // the request fields, as the adapter writes them; nil when none
}

// WireAdapters are the chat adapters WireOf has words for. Each one's package tests that WireOf's fields are what
// its encoder writes; TestWireKnowsEveryChatAdapter fails when a chat adapter is missing here.
var WireAdapters = []string{"anthropic", "bedrock", "gemini", "mapped", "openai", "wire"}

// WireOf is what an entry of adapter, with dialect d (the vendor's merged with the entry's) and the thinking
// budgets of the capabilities it runs by, is sent for sent, the level after rounding (SentAt). The words are the
// vendor's, first letter upper-cased: OpenAI's max is Xhigh, a toggle is Off or On, a budget is "1024 tokens".
// mapped has the level's own word and no fields: the vendor's mapping decides them. wire sends bobr's own request,
// so the level goes as it is, in its own word. An adapter with no thinking control, and a level that sends nothing,
// is the zero Wire.
func WireOf(adapter string, d core.Dialect, budgets map[core.ThinkingLevel]int, sent core.ThinkingLevel) Wire {
	if sent == core.ThinkingUnset {
		return Wire{}
	}
	switch adapter {
	case "openai":
		return openaiWire(d.Thinking, sent)
	case "anthropic":
		return anthropicWire(sent)
	case "gemini":
		return geminiWire(budgets, sent)
	case "bedrock":
		return bedrockWire(budgets, sent)
	case "mapped":
		return Wire{Word: title(string(sent))}
	case "wire":
		return Wire{Word: title(string(sent)), Fields: map[string]any{"thinking": string(sent)}}
	}
	return Wire{}
}

// openaiWire is internal/adapter/openai's writeThinking: the effort word (max is xhigh) at reasoning_effort or
// reasoning.effort, or a toggle, Off for none and On for any other level, in the dialect's field.
func openaiWire(form string, sent core.ThinkingLevel) Wire {
	effort := string(sent)
	if sent == core.ThinkingMax {
		effort = "xhigh"
	}
	on := sent != core.ThinkingNone
	toggle := func(fields map[string]any) Wire {
		if on {
			return Wire{Word: "On", Fields: fields}
		}
		return Wire{Word: "Off", Fields: fields}
	}
	switch form {
	case core.DialectNone:
		return Wire{}
	case core.DialectReasoning:
		return Wire{Word: title(effort), Fields: map[string]any{"reasoning": map[string]any{"effort": effort}}}
	case core.DialectThinkingType:
		kind := "disabled"
		if on {
			kind = "enabled"
		}
		return toggle(map[string]any{"thinking": map[string]any{"type": kind}})
	case core.DialectEnableThinking:
		return toggle(map[string]any{"enable_thinking": on})
	case core.DialectChatTemplateKwargs:
		return toggle(map[string]any{"chat_template_kwargs": map[string]any{"enable_thinking": on}})
	}
	return Wire{Word: title(effort), Fields: map[string]any{"reasoning_effort": effort}}
}

// anthropicWire is internal/adapter/anthropic's encoder: none disables thinking; any other level is adaptive
// thinking at an effort, minimal sent as low.
func anthropicWire(sent core.ThinkingLevel) Wire {
	if sent == core.ThinkingNone {
		return Wire{Word: "Off", Fields: map[string]any{"thinking": map[string]any{"type": "disabled"}}}
	}
	effort := string(sent)
	if sent == core.ThinkingMinimal {
		effort = string(core.ThinkingLow)
	}
	return Wire{Word: title(effort), Fields: map[string]any{
		"thinking": map[string]any{"type": "adaptive"}, "output_config": map[string]any{"effort": effort}}}
}

// geminiWire is internal/adapter/gemini's thinkingConfig: with budgets the level's budget (none with no budget is
// 0, which turns thinking off); without, thinkingLevel, max sent as high, and none a budget of 0.
func geminiWire(budgets map[core.ThinkingLevel]int, sent core.ThinkingLevel) Wire {
	config := func(k string, v any) map[string]any { return map[string]any{"thinkingConfig": map[string]any{k: v}} }
	if len(budgets) > 0 {
		b, ok := budgets[sent]
		if !ok && sent != core.ThinkingNone {
			return Wire{} // the adapter refuses the call: the model declares no budget for this level
		}
		word := fmt.Sprintf("%d tokens", b)
		if b == 0 {
			word = "Off"
		}
		return Wire{Word: word, Fields: config("thinkingBudget", b)}
	}
	switch sent {
	case core.ThinkingNone:
		return Wire{Word: "Off", Fields: config("thinkingBudget", 0)}
	case core.ThinkingMax:
		return Wire{Word: "High", Fields: config("thinkingLevel", string(core.ThinkingHigh))}
	}
	return Wire{Word: title(string(sent)), Fields: config("thinkingLevel", string(sent))}
}

// bedrockWire is internal/adapter/bedrock's encodeThinking: with budgets, thinking enabled at the level's budget,
// or disabled for none; without, a reasoning_effort of low, medium or high, and nothing for none.
func bedrockWire(budgets map[core.ThinkingLevel]int, sent core.ThinkingLevel) Wire {
	if len(budgets) > 0 {
		if sent == core.ThinkingNone {
			return Wire{Word: "Off", Fields: map[string]any{"thinking": map[string]any{"type": "disabled"}}}
		}
		b, ok := budgets[sent]
		if !ok {
			return Wire{} // the adapter refuses the call: the model declares no budget for this level
		}
		return Wire{Word: fmt.Sprintf("%d tokens", b), Fields: map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": b}}}
	}
	var effort core.ThinkingLevel
	switch sent {
	case core.ThinkingMinimal, core.ThinkingLow:
		effort = core.ThinkingLow
	case core.ThinkingMedium:
		effort = core.ThinkingMedium
	case core.ThinkingHigh, core.ThinkingMax:
		effort = core.ThinkingHigh
	default:
		return Wire{} // none: nothing is sent
	}
	return Wire{Word: title(string(effort)), Fields: map[string]any{"reasoning_effort": string(effort)}}
}

// WireText is fields as "path: value" pairs, sorted by path and joined by ", ": "output_config.effort: low,
// thinking.type: adaptive". "" for no fields.
func WireText(fields map[string]any) string {
	leaves := map[string]any{}
	var walk func(prefix string, m map[string]any)
	walk = func(prefix string, m map[string]any) {
		for k, v := range m {
			if sub, ok := v.(map[string]any); ok {
				walk(prefix+k+".", sub)
				continue
			}
			leaves[prefix+k] = v
		}
	}
	walk("", fields)
	pairs := make([]string, 0, len(leaves))
	for _, path := range slices.Sorted(maps.Keys(leaves)) {
		pairs = append(pairs, fmt.Sprintf("%s: %v", path, leaves[path]))
	}
	return strings.Join(pairs, ", ")
}

// title is s with its first letter upper-cased: "xhigh" is "Xhigh".
func title(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
