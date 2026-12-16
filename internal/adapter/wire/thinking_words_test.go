// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// TestThinkingWordsMatchTheEncoder: thinking.WireOf's fields are the thinking field of the chat body the adapter
// sends, for every level.
func TestThinkingWordsMatchTheEncoder(t *testing.T) {
	for _, l := range append([]core.ThinkingLevel{core.ThinkingUnset}, core.ThinkingLadder...) {
		req := core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}, Thinking: l}
		body, err := json.Marshal(chatBody{Model: "m-1", Request: wireRequest(&req, core.Target{VendorModel: "m-1"}, false)})
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]json.RawMessage
		if err := json.Unmarshal(body, &all); err != nil {
			t.Fatal(err)
		}
		sent := map[string]json.RawMessage{}
		if v, ok := all["thinking"]; ok {
			sent["thinking"] = v
		}
		want, _ := json.Marshal(sent)
		fields := thinking.WireOf("wire", core.Dialect{}, nil, l).Fields
		if fields == nil {
			fields = map[string]any{}
		}
		got, _ := json.Marshal(fields)
		if string(got) != string(want) {
			t.Errorf("level %q: WireOf %s, the chat body %s", l, got, want)
		}
	}
}
