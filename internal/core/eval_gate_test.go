// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestEvalGateOf(t *testing.T) {
	snap := &Snapshot{
		Settings: SettingsSpec{Defaults: Settings{EvalGate: EvalGateAdvisory}},
		Groups: map[string]GroupSpec{
			"support": {Settings: Settings{EvalGate: EvalGateRequired}},
			"billing": {},
		},
		Operations: map[string]OperationSpec{
			"support.reply": {Group: "support", Type: TypeChat,
				Variants: []Variant{{Name: "default", Weight: 1}, {Name: "concise", Settings: Settings{EvalGate: EvalGateOff}}}},
			"support.other":  {Group: "support", Type: TypeChat, Settings: Settings{EvalGate: EvalGateOff}},
			"billing.answer": {Group: "billing", Type: TypeChat},
		},
	}
	for op, want := range map[string]string{
		"support.reply":  EvalGateRequired, // its group's; a variant's value is never read
		"support.other":  EvalGateOff,      // its own
		"billing.answer": EvalGateAdvisory, // the project defaults'
		"missing.op":     EvalGateAdvisory, // not in the snapshot: the project defaults'
	} {
		if got := EvalGateOf(snap, op); got != want {
			t.Errorf("EvalGateOf(%s) = %q, want %q", op, got, want)
		}
	}
	snap.Settings.Defaults.EvalGate = ""
	if got := EvalGateOf(snap, "billing.answer"); got != EvalGateOff {
		t.Errorf("no gate anywhere: %q, want off", got)
	}
	if got := EvalGateOf(nil, "support.reply"); got != EvalGateOff {
		t.Errorf("no snapshot: %q, want off", got)
	}
}

func TestEvalGateStrictest(t *testing.T) {
	for _, tc := range []struct {
		gates []string
		want  string
	}{
		{nil, EvalGateOff},
		{[]string{EvalGateOff, EvalGateAdvisory}, EvalGateAdvisory},
		{[]string{EvalGateAdvisory, EvalGateRequired, EvalGateOff}, EvalGateRequired},
		{[]string{"", EvalGateOff}, EvalGateOff},
	} {
		if got := EvalGateStrictest(tc.gates...); got != tc.want {
			t.Errorf("EvalGateStrictest(%q) = %q, want %q", tc.gates, got, tc.want)
		}
	}
}

func TestEvalGateLowerNeedsAdmin(t *testing.T) {
	op := func(gate string) json.RawMessage {
		if gate == "" {
			return json.RawMessage(`{"group":"support","type":"chat"}`)
		}
		return json.RawMessage(`{"group":"support","type":"chat","settings":{"eval_gate":"` + gate + `"}}`)
	}
	group := func(gate string) json.RawMessage {
		if gate == "" {
			return json.RawMessage(`{}`)
		}
		return json.RawMessage(`{"settings":{"eval_gate":"` + gate + `"}}`)
	}
	moved := func(gate string) json.RawMessage { // op(gate) in the group billing
		return json.RawMessage(strings.Replace(string(op(gate)), `"support"`, `"billing"`, 1))
	}
	for _, tc := range []struct {
		name          string
		kind          Kind
		before, after json.RawMessage
		want          bool
	}{
		{"required to advisory", KindOperation, op("required"), op("advisory"), true},
		{"a group's required to off", KindGroup, group("required"), group("off"), true},
		{"required to unset", KindOperation, op("required"), op(""), true},
		{"advisory to off", KindOperation, op("advisory"), op("off"), true},
		{"delete at required", KindOperation, op("required"), nil, true},
		{"delete a group at required", KindGroup, group("required"), nil, true},
		{"off to required", KindOperation, op("off"), op("required"), false},
		{"unset to required", KindOperation, op(""), op("required"), false},
		{"create at required", KindOperation, nil, op("required"), false},
		{"required to required", KindOperation, op("required"), op("required"), false},
		{"delete at off", KindOperation, op("off"), nil, false},
		// An unset gate reads the group's or the project defaults', which may be required.
		{"unset to off", KindOperation, op(""), op("off"), true},
		{"unset to advisory", KindOperation, op(""), op("advisory"), true},
		{"a group's unset to off", KindGroup, group(""), group("off"), true},
		{"a group's unset to advisory", KindGroup, group(""), group("advisory"), true},
		{"moved to another group with no gate of its own", KindOperation, op(""), moved(""), true},
		{"moved to another group at required", KindOperation, op("required"), moved("required"), false},
		{"create at off", KindOperation, nil, op("off"), true},
		{"create a group at advisory", KindGroup, nil, group("advisory"), true},
		{"create with no gate", KindOperation, nil, op(""), false},
		{"off to unset", KindOperation, op("off"), op(""), false},
		{"delete with no gate", KindOperation, op(""), nil, false},
	} {
		if got := NeedsAdmin(tc.kind, tc.before, tc.after); got != tc.want {
			t.Errorf("%s: NeedsAdmin = %v, want %v", tc.name, got, tc.want)
		}
	}
	// A spec that does not decode is left to the rule below: it needs admin there.
	if evalGateLowered(KindOperation, json.RawMessage(`{`), op("off")) {
		t.Error("evalGateLowered answered true for a spec that does not decode")
	}
	if evalGateLowered(KindOverride, op("required"), op("off")) {
		t.Error("evalGateLowered answered true for an override")
	}
}

func TestEvalGateValidate(t *testing.T) {
	refused := func(name string, kind Kind, spec, want string) {
		t.Helper()
		// DecodeSpec's refusals name the problem; the routes answer them 400 invalid.
		_, err := DecodeSpec(kind, json.RawMessage(spec))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want a refusal naming %q", name, err, want)
		}
	}
	accepted := func(name string, kind Kind, spec string) {
		t.Helper()
		if _, err := DecodeSpec(kind, json.RawMessage(spec)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	const where = "eval_gate is set on an operation, a group or the project defaults"
	refused("an unknown value", KindOperation, `{"group":"support","type":"chat","settings":{"eval_gate":"maybe"}}`,
		"settings.eval_gate: must be required, advisory or off")
	accepted("an operation", KindOperation, `{"group":"support","type":"chat","settings":{"eval_gate":"required"}}`)
	refused("a variant", KindOperation,
		`{"group":"support","type":"chat","variants":[{"name":"default","weight":1,"settings":{"eval_gate":"required"}}]}`, where)
	refused("an override", KindOverride, `{"tenant":"t1","settings":{"eval_gate":"off"}}`, where)
	accepted("a group", KindGroup, `{"settings":{"eval_gate":"advisory"}}`)
	accepted("the project defaults", KindSettings, `{"defaults":{"eval_gate":"advisory"}}`)
	refused("the project defaults' unknown value", KindSettings, `{"defaults":{"eval_gate":"maybe"}}`, "defaults.eval_gate")

	if err := ValidateSettings(Settings{EvalGate: EvalGateRequired}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), where) {
		t.Errorf("a call's override: %v, want invalid with %q", err, where)
	}
	if _, err := ParseCandidate(`settings:{"eval_gate":"off"}`); err == nil || !strings.Contains(err.Error(), where) {
		t.Errorf("a settings candidate: %v, want refused with %q", err, where)
	}
}

// MergeSettings never carries the gate: a narrower level cannot change it for one call.
func TestEvalGateNotMerged(t *testing.T) {
	got := MergeSettings(Settings{Model: "m1"}, Settings{EvalGate: EvalGateRequired})
	if got.EvalGate != "" {
		t.Errorf("MergeSettings carried eval_gate %q", got.EvalGate)
	}
}
