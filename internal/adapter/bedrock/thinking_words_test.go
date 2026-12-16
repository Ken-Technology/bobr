// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// TestThinkingWordsMatchTheEncoder: thinking.WireOf's fields are what encodeThinking writes, for every level, with and
// without budgets; a level the encoder refuses or sends nothing for has none.
func TestThinkingWordsMatchTheEncoder(t *testing.T) {
	for _, budgets := range []map[core.ThinkingLevel]int{nil, {core.ThinkingLow: 1024, core.ThinkingHigh: 8192}} {
		for _, l := range append([]core.ThinkingLevel{core.ThinkingUnset}, core.ThinkingLadder...) {
			fields := thinking.WireOf("bedrock", core.Dialect{}, budgets, l).Fields
			out, err := encodeThinking(l, budgets)
			if err != nil || out == nil {
				if fields != nil {
					t.Errorf("budgets %v level %q: the encoder sends nothing (%v), WireOf has %v", budgets, l, err, fields)
				}
				continue
			}
			want, _ := json.Marshal(out)
			got, _ := json.Marshal(fields)
			if string(got) != string(want) {
				t.Errorf("budgets %v level %q: WireOf %s, encodeThinking %s", budgets, l, got, want)
			}
		}
	}
}
