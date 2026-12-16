// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// TestThinkingWordsMatchTheEncoder: thinking.WireOf's fields are the thinking and output_config EncodeRequest writes,
// for every level.
func TestThinkingWordsMatchTheEncoder(t *testing.T) {
	for _, l := range append([]core.ThinkingLevel{core.ThinkingUnset}, core.ThinkingLadder...) {
		req := core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}, Thinking: l}
		body, err := EncodeRequest(&req, core.Target{VendorModel: "m-1"})
		if err != nil {
			t.Fatalf("level %q: %v", l, err)
		}
		var all map[string]json.RawMessage
		if err := json.Unmarshal(body, &all); err != nil {
			t.Fatal(err)
		}
		sent := map[string]json.RawMessage{}
		for _, k := range []string{"thinking", "output_config"} {
			if v, ok := all[k]; ok {
				sent[k] = v
			}
		}
		want, _ := json.Marshal(sent)
		fields := thinking.WireOf("anthropic", core.Dialect{}, nil, l).Fields
		if fields == nil {
			fields = map[string]any{}
		}
		got, _ := json.Marshal(fields)
		if string(got) != string(want) {
			t.Errorf("level %q: WireOf %s, EncodeRequest %s", l, got, want)
		}
	}
}
