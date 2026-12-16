// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// TestThinkingWordsMatchTheEncoder: thinking.WireOf's fields are what writeThinking writes, for every form and level.
func TestThinkingWordsMatchTheEncoder(t *testing.T) {
	forms := []string{"", core.DialectReasoningEffort, core.DialectReasoning, core.DialectThinkingType, core.DialectEnableThinking,
		core.DialectChatTemplateKwargs, core.DialectNone}
	for _, form := range forms {
		for _, l := range append([]core.ThinkingLevel{core.ThinkingUnset}, core.ThinkingLadder...) {
			out := map[string]any{}
			writeThinking(out, l, form)
			want, _ := json.Marshal(out)
			fields := thinking.WireOf("openai", core.Dialect{Thinking: form}, nil, l).Fields
			if fields == nil {
				fields = map[string]any{}
			}
			got, _ := json.Marshal(fields)
			if string(got) != string(want) {
				t.Errorf("form %q level %q: WireOf %s, writeThinking %s", form, l, got, want)
			}
		}
	}
}
