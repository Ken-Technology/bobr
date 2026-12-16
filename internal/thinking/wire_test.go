// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking_test

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"

	// Each adapter that registers from its own package, so ListAdapters knows them all.
	_ "github.com/Ken-Technology/bobr/internal/adapter/bedrock"
	_ "github.com/Ken-Technology/bobr/internal/adapter/deepgram"
	_ "github.com/Ken-Technology/bobr/internal/adapter/elevenlabs"
	_ "github.com/Ken-Technology/bobr/internal/adapter/gemini"
	_ "github.com/Ken-Technology/bobr/internal/adapter/mapped"
	_ "github.com/Ken-Technology/bobr/internal/adapter/mistral"
	_ "github.com/Ken-Technology/bobr/internal/adapter/wire"
)

// TestWireKnowsEveryChatAdapter fails when an adapter that serves chat has no words in WireOf.
func TestWireKnowsEveryChatAdapter(t *testing.T) {
	for _, info := range core.ListAdapters() {
		chat := slices.Contains(info.Types, core.TypeChat) || info.Served != nil
		if chat && !slices.Contains(thinking.WireAdapters, info.Name) {
			t.Errorf("adapter %s serves chat but WireOf has no words for it: add them, and a test in its package", info.Name)
		}
	}
}

func TestWireWords(t *testing.T) {
	budgets := map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingHigh: 8192}
	for _, c := range []struct {
		adapter string
		d       core.Dialect
		budgets map[core.ThinkingLevel]int
		sent    core.ThinkingLevel
		word    string
		wire    string
	}{
		{"openai", core.Dialect{}, nil, core.ThinkingMax, "Xhigh", "reasoning_effort: xhigh"},
		{"openai", core.Dialect{}, nil, core.ThinkingNone, "None", "reasoning_effort: none"},
		{"openai", core.Dialect{Thinking: core.DialectReasoningEffort}, nil, core.ThinkingMedium, "Medium", "reasoning_effort: medium"},
		{"openai", core.Dialect{Thinking: core.DialectReasoning}, nil, core.ThinkingLow, "Low", "reasoning.effort: low"},
		{"openai", core.Dialect{Thinking: core.DialectReasoning}, nil, core.ThinkingMax, "Xhigh", "reasoning.effort: xhigh"},
		{"openai", core.Dialect{Thinking: core.DialectThinkingType}, nil, core.ThinkingNone, "Off", "thinking.type: disabled"},
		{"openai", core.Dialect{Thinking: core.DialectThinkingType}, nil, core.ThinkingMax, "On", "thinking.type: enabled"},
		{"openai", core.Dialect{Thinking: core.DialectEnableThinking}, nil, core.ThinkingHigh, "On", "enable_thinking: true"},
		{"openai", core.Dialect{Thinking: core.DialectEnableThinking}, nil, core.ThinkingNone, "Off", "enable_thinking: false"},
		{"openai", core.Dialect{Thinking: core.DialectChatTemplateKwargs}, nil, core.ThinkingMinimal, "On", "chat_template_kwargs.enable_thinking: true"},
		{"openai", core.Dialect{Thinking: core.DialectNone}, nil, core.ThinkingHigh, "", ""},
		{"anthropic", core.Dialect{}, nil, core.ThinkingMax, "Max", "output_config.effort: max, thinking.type: adaptive"},
		{"anthropic", core.Dialect{}, nil, core.ThinkingMinimal, "Low", "output_config.effort: low, thinking.type: adaptive"},
		{"anthropic", core.Dialect{}, nil, core.ThinkingNone, "Off", "thinking.type: disabled"},
		{"gemini", core.Dialect{}, nil, core.ThinkingMax, "High", "thinkingConfig.thinkingLevel: high"},
		{"gemini", core.Dialect{}, nil, core.ThinkingMinimal, "Minimal", "thinkingConfig.thinkingLevel: minimal"},
		{"gemini", core.Dialect{}, nil, core.ThinkingNone, "Off", "thinkingConfig.thinkingBudget: 0"},
		{"gemini", core.Dialect{}, budgets, core.ThinkingHigh, "8192 tokens", "thinkingConfig.thinkingBudget: 8192"},
		{"gemini", core.Dialect{}, budgets, core.ThinkingNone, "Off", "thinkingConfig.thinkingBudget: 0"},
		{"gemini", core.Dialect{}, budgets, core.ThinkingMedium, "", ""},
		{"bedrock", core.Dialect{}, nil, core.ThinkingMax, "High", "reasoning_effort: high"},
		{"bedrock", core.Dialect{}, nil, core.ThinkingMinimal, "Low", "reasoning_effort: low"},
		{"bedrock", core.Dialect{}, nil, core.ThinkingNone, "", ""},
		{"bedrock", core.Dialect{}, budgets, core.ThinkingLow, "1024 tokens", "thinking.budget_tokens: 1024, thinking.type: enabled"},
		{"bedrock", core.Dialect{}, budgets, core.ThinkingNone, "Off", "thinking.type: disabled"},
		{"bedrock", core.Dialect{}, budgets, core.ThinkingMedium, "", ""},
		{"mapped", core.Dialect{}, nil, core.ThinkingMedium, "Medium", ""},
		{"mapped", core.Dialect{}, nil, core.ThinkingMax, "Max", ""},
		{"wire", core.Dialect{}, nil, core.ThinkingMax, "Max", "thinking: max"},
		{"wire", core.Dialect{}, nil, core.ThinkingNone, "None", "thinking: none"},
		{"mistral", core.Dialect{}, nil, core.ThinkingHigh, "", ""},
		{"openai", core.Dialect{}, nil, core.ThinkingUnset, "", ""},
		{"anthropic", core.Dialect{}, nil, core.ThinkingUnset, "", ""},
	} {
		w := thinking.WireOf(c.adapter, c.d, c.budgets, c.sent)
		if w.Word != c.word || thinking.WireText(w.Fields) != c.wire {
			t.Errorf("%s %+v %v %q: got %q %q, want %q %q", c.adapter, c.d, c.budgets, c.sent, w.Word, thinking.WireText(w.Fields), c.word, c.wire)
		}
	}
}

// TestModelsThinking: two vendors with their own words, a vendor's own levels, a family, and a model with none.
func TestModelsThinking(t *testing.T) {
	low, medium, high := core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh
	reg := thinking.Registry{
		Models: map[string]core.ModelSpec{
			"large-1": {Types: []core.OperationType{core.TypeChat}, Capabilities: core.Capabilities{ThinkingLevels: []core.ThinkingLevel{low, medium, high}},
				Route: []core.Tier{
					{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a-large"}, {Vendor: "fake-b", VendorModel: "b-large"}}},
					{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "c-large", Capabilities: &core.Capabilities{ThinkingLevels: []core.ThinkingLevel{low, high}}}}},
				}},
			"plain-1": {Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a-plain"}}}}},
			"embed-1": {Types: []core.OperationType{core.TypeEmbedding}, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a-embed"}}}}},
		},
		Families: map[string]core.FamilySpec{"large": {Current: "large-1"}, "embed": {Current: "embed-1"}},
	}
	vendors := map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}, "fake-b": {Adapter: "anthropic"}, "fake-c": {Adapter: "gemini"}}
	got := thinking.ModelsThinking(reg, vendors)
	var names []string
	for _, m := range got {
		names = append(names, m.Name+"="+m.Model)
	}
	if !slices.Equal(names, []string{"large=large-1", "large-1=large-1", "plain-1=plain-1"}) {
		t.Fatalf("models %v", names)
	}
	large := got[1]
	if !slices.Equal(large.Levels, []core.ThinkingLevel{low, medium, high}) || len(large.Vendors) != 3 {
		t.Fatalf("large-1: %+v", large)
	}
	maxAt := func(v thinking.VendorThinking) thinking.LevelSend { return v.Sends[5] }
	if s := maxAt(large.Vendors[0]); s.Level != core.ThinkingMax || s.Sent != high || s.Word != "High" || s.Wire != "reasoning_effort: high" {
		t.Errorf("fake-a max: %+v", s)
	}
	if v := large.Vendors[0]; v.Vendor != "fake-a" || v.VendorModel != "a-large" || v.Tier != 0 || v.Lane != core.LaneSync {
		t.Errorf("fake-a: %+v", v)
	}
	if s := maxAt(large.Vendors[1]); s.Sent != high || s.Word != "High" || s.Wire != "output_config.effort: high, thinking.type: adaptive" {
		t.Errorf("fake-b max: %+v", s)
	}
	if v := large.Vendors[2]; v.Tier != 1 || v.Sends[3].Level != medium || v.Sends[3].Sent != high || v.Sends[3].Word != "High" {
		t.Errorf("fake-c medium (its own levels are low and high): %+v", v)
	}
	if !slices.Equal(got[0].Vendors[2].Sends, large.Vendors[2].Sends) {
		t.Errorf("family large: %+v, want large-1's", got[0])
	}
	plain := got[2]
	if len(plain.Levels) != 0 || plain.Levels == nil || plain.Vendors[0].Sends[4].Sent != "" || plain.Vendors[0].Sends[4].Word != "" {
		t.Errorf("plain-1: %+v", plain)
	}
	for _, m := range got {
		for _, v := range m.Vendors {
			if len(v.Sends) != 6 {
				t.Errorf("%s %s sends: %d, want six", m.Name, v.Vendor, len(v.Sends))
			}
			for i, s := range v.Sends {
				if s.Level != core.ThinkingLadder[i] {
					t.Errorf("%s %s send %d: level %q, want %q", m.Name, v.Vendor, i, s.Level, core.ThinkingLadder[i])
				}
			}
		}
	}
}

// TestModelsThinkingDialectAndBudgets: the entry's dialect replaces the vendor's, and the budgets come from the
// capabilities the entry runs by.
func TestModelsThinkingDialectAndBudgets(t *testing.T) {
	levels := []core.ThinkingLevel{core.ThinkingNone, core.ThinkingLow, core.ThinkingHigh}
	reg := thinking.Registry{Models: map[string]core.ModelSpec{
		"small-1": {Types: []core.OperationType{core.TypeChat},
			Capabilities: core.Capabilities{ThinkingLevels: levels, ThinkingBudgets: map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingHigh: 4096}},
			Route: []core.Tier{{Vendors: []core.RouteVendor{
				{Vendor: "fake-a", VendorModel: "a-small", Dialect: &core.Dialect{Thinking: core.DialectEnableThinking}},
				{Vendor: "fake-b", VendorModel: "b-small"},
				{Vendor: "fake-c", VendorModel: "c-small", Capabilities: &core.Capabilities{ThinkingLevels: levels}},
			}}}},
	}}
	vendors := map[string]core.VendorSpec{
		"fake-a": {Adapter: "openai", Dialect: &core.Dialect{Thinking: core.DialectReasoning}},
		"fake-b": {Adapter: "bedrock"},
		"fake-c": {Adapter: "bedrock"},
	}
	got := thinking.ModelsThinking(reg, vendors)
	if len(got) != 1 || len(got[0].Vendors) != 3 {
		t.Fatalf("%+v", got)
	}
	a, b, c := got[0].Vendors[0], got[0].Vendors[1], got[0].Vendors[2]
	if s := a.Sends[0]; s.Sent != core.ThinkingNone || s.Word != "Off" || s.Wire != "enable_thinking: false" {
		t.Errorf("fake-a none: %+v", s)
	}
	if s := b.Sends[5]; s.Sent != core.ThinkingHigh || s.Word != "4096 tokens" || s.Wire != "thinking.budget_tokens: 4096, thinking.type: enabled" {
		t.Errorf("fake-b max: %+v", s)
	}
	if s := c.Sends[5]; s.Sent != core.ThinkingHigh || s.Word != "High" || s.Wire != "reasoning_effort: high" {
		t.Errorf("fake-c max (its own capabilities have no budgets): %+v", s)
	}
	if s := c.Sends[0]; s.Sent != core.ThinkingNone || s.Word != "" || s.Wire != "" {
		t.Errorf("fake-c none (bedrock sends nothing): %+v", s)
	}
}

// TestModelsThinkingEntryMaxTokens: an entry's own max_tokens bounds every call there, so a level whose thinking
// budget is at or above it is shown stepped down, as a call there is sent it; the entry with no bound keeps it.
func TestModelsThinkingEntryMaxTokens(t *testing.T) {
	levels := []core.ThinkingLevel{core.ThinkingNone, core.ThinkingLow, core.ThinkingHigh}
	budgets := map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingHigh: 8192}
	reg := thinking.Registry{Models: map[string]core.ModelSpec{
		"large-1": {Types: []core.OperationType{core.TypeChat}, Capabilities: core.Capabilities{ThinkingLevels: levels, ThinkingBudgets: budgets},
			Route: []core.Tier{{Vendors: []core.RouteVendor{
				{Vendor: "fake-a", VendorModel: "a-large", MaxTokens: 4096},
				{Vendor: "fake-b", VendorModel: "b-large"},
			}}}},
	}}
	vendors := map[string]core.VendorSpec{"fake-a": {Adapter: "bedrock"}, "fake-b": {Adapter: "bedrock"}}
	got := thinking.ModelsThinking(reg, vendors)
	if len(got) != 1 || len(got[0].Vendors) != 2 {
		t.Fatalf("%+v", got)
	}
	if s := got[0].Vendors[0].Sends[4]; s.Sent != core.ThinkingLow || s.Word != "1024 tokens" {
		t.Errorf("fake-a high, max_tokens 4096 under the 8192 budget: %+v, want sent low", s)
	}
	if s := got[0].Vendors[1].Sends[4]; s.Sent != core.ThinkingHigh || s.Word != "8192 tokens" {
		t.Errorf("fake-b high, no bound: %+v", s)
	}
}
