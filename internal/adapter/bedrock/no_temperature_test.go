// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

func TestEncodeNoTemperature(t *testing.T) {
	temp := 0.3
	req := &core.Request{Temperature: &temp,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	for _, c := range []struct {
		noTemp bool
		want   bool
	}{{false, true}, {true, false}} {
		b, _, err := encodeRequest(req, core.Target{NoTemperature: c.noTemp})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(b), `"temperature"`); got != c.want {
			t.Errorf("NoTemperature %v: body %s", c.noTemp, b)
		}
	}
}

// A route entry capped below the thinking budget of the call's level sends a level whose budget fits under the cap:
// Claude refuses a budget at or above max tokens, and its bad_request would stop the route.
func TestEncodeEntryCapBelowThinkingBudget(t *testing.T) {
	model := core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh},
		ThinkingBudgets: map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingHigh: 4096}}
	req := &core.Request{MaxTokens: 6000, Thinking: core.ThinkingHigh,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	core.RouteVendor{MaxTokens: 2000}.Shape(req, core.ThinkingHigh, model, thinking.Ladder{})
	b, _, err := encodeRequest(req, core.Target{ThinkingBudgets: model.ThinkingBudgets})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		InferenceConfig struct {
			MaxTokens int `json:"maxTokens"`
		} `json:"inferenceConfig"`
		Additional struct {
			Thinking struct {
				Budget int `json:"budget_tokens"`
			} `json:"thinking"`
		} `json:"additionalModelRequestFields"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatal(err)
	}
	if mt, budget := body.InferenceConfig.MaxTokens, body.Additional.Thinking.Budget; mt != 2000 || budget != 1024 {
		t.Fatalf("sent maxTokens %d, budget_tokens %d; want 2000 and 1024: %s", mt, budget, b)
	}
}
