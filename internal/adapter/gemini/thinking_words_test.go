// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	levels "github.com/Ken-Technology/bobr/internal/thinking"
)

// TestThinkingWordsMatchTheEncoder: thinking.WireOf's fields are the thinkingConfig thinking writes, for every level,
// with and without budgets; a level the encoder refuses has none.
func TestThinkingWordsMatchTheEncoder(t *testing.T) {
	for _, budgets := range []map[core.ThinkingLevel]int{nil, {core.ThinkingLow: 1024, core.ThinkingHigh: 8192}} {
		for _, l := range core.ThinkingLadder {
			fields := levels.WireOf("gemini", core.Dialect{}, budgets, l).Fields
			tc, err := thinking(l, budgets)
			if err != nil {
				if fields != nil {
					t.Errorf("budgets %v level %q: the encoder refuses it, WireOf has %v", budgets, l, fields)
				}
				continue
			}
			want, _ := json.Marshal(tc)
			got, _ := json.Marshal(fields["thinkingConfig"])
			if len(fields) != 1 || string(got) != string(want) {
				t.Errorf("budgets %v level %q: WireOf %v, thinking %s", budgets, l, fields, want)
			}
		}
	}
}
