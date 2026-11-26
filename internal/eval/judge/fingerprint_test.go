// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"bytes"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// plainBox is a SecretBox that seals nothing: the fingerprint uses only the master key.
type plainBox struct{}

func (plainBox) Seal(p, _ []byte) ([]byte, error) { return p, nil }
func (plainBox) Open(s, _ []byte) ([]byte, error) { return s, nil }

func reply(text string) *core.Response {
	return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}}
}

func TestVerdictMAC(t *testing.T) {
	k := core.NewEvalKeys(plainBox{}, bytes.Repeat([]byte{0x42}, 32))
	other := core.NewEvalKeys(plainBox{}, bytes.Repeat([]byte{0x43}, 32))
	c := core.Case{ID: "c01", Input: core.Request{Messages: []core.Message{
		{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: "[q01] question 01"}}}}},
		Expected: json.RawMessage(`"an answer"`)}
	base := VerdictMAC(k, "demo", 3, c, reply("GOOD reply"))
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(base) {
		t.Fatalf("the MAC %q is not 64 lowercase hex characters", base)
	}
	if again := VerdictMAC(k, "demo", 3, c, reply("GOOD reply")); again != base {
		t.Fatalf("the same parts gave %q and %q", base, again)
	}
	withIDs := reply("GOOD reply")
	withIDs.ToolCalls = []core.ToolCall{{ID: "call-1", Name: "lookup", Arguments: json.RawMessage(`{}`)}}
	otherID := reply("GOOD reply")
	otherID.ToolCalls = []core.ToolCall{{ID: "call-2", Name: "lookup", Arguments: json.RawMessage(`{}`)}}
	if VerdictMAC(k, "demo", 3, c, withIDs) != VerdictMAC(k, "demo", 3, c, otherID) {
		t.Fatal("two outputs that differ only in their tool call ids have different MACs")
	}

	changedExpected := c
	changedExpected.Expected = json.RawMessage(`"another answer"`)
	changedInput := c
	changedInput.Input = core.Request{Messages: []core.Message{{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: "[q02]"}}}}}
	for name, mac := range map[string]string{
		"another output":          VerdictMAC(k, "demo", 3, c, reply("BAD reply")),
		"another expected answer": VerdictMAC(k, "demo", 3, changedExpected, reply("GOOD reply")),
		"another input":           VerdictMAC(k, "demo", 3, changedInput, reply("GOOD reply")),
		"another rubric version":  VerdictMAC(k, "demo", 4, c, reply("GOOD reply")),
		"another project":         VerdictMAC(k, "other", 3, c, reply("GOOD reply")),
		"another master key":      VerdictMAC(other, "demo", 3, c, reply("GOOD reply")),
		"the output fingerprint":  k.OutputMAC("demo", reply("GOOD reply")),
	} {
		if mac == base || mac == "" {
			t.Errorf("%s gave the MAC %q, want another", name, mac)
		}
	}
	if got := VerdictMAC(k, "demo", 3, c, nil); got != "" {
		t.Fatalf("a nil output gave %q, want none", got)
	}
}
