// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"cmp"
	"encoding/json"
)

// The eval_gate setting says how much the evals gate counts before a production move it guards: off, the
// answer is not asked; advisory, it is shown and never refuses; required, anything but pass refuses. It
// belongs to the operation, not to one call: it is set on an operation, a group or the project defaults,
// never on a variant, an override or a call's override; MergeSettings leaves it out, and the config hash
// never covers it. Unset is off: the product sets no gate by itself.
const (
	EvalGateRequired = "required"
	EvalGateAdvisory = "advisory"
	EvalGateOff      = "off"
)

// EvalGateOf answers the eval_gate of an operation: its own, else its group's, else the project
// defaults', else off. An operation the snapshot does not hold reads the project defaults'.
func EvalGateOf(snap *Snapshot, operation string) string {
	if snap == nil {
		return EvalGateOff
	}
	if op, ok := snap.Operations[operation]; ok {
		if op.Settings.EvalGate != "" {
			return op.Settings.EvalGate
		}
		if g, ok := snap.Groups[op.Group]; ok && g.Settings.EvalGate != "" {
			return g.Settings.EvalGate
		}
	}
	return cmp.Or(snap.Settings.Defaults.EvalGate, EvalGateOff)
}

// EvalGateStrictest answers the strictest of gates: required over advisory over off; off for none.
func EvalGateStrictest(gates ...string) string {
	out := EvalGateOff
	for _, g := range gates {
		if evalGateRank(g) > evalGateRank(out) {
			out = g
		}
	}
	return out
}

// evalGateRank orders the values: required 2, advisory 1, off and anything else 0.
func evalGateRank(gate string) int {
	switch gate {
	case EvalGateRequired:
		return 2
	case EvalGateAdvisory:
		return 1
	}
	return 0
}

// evalGateLowered reports whether a write of an operation or a group may leave the gate an operation reads
// less strict than before. An unset gate inherits a value this rule cannot see (the group's, the project
// defaults'), and so does an object that does not exist yet; so setting off or advisory where none was set,
// creating an object with off or advisory, and moving an operation with no gate of its own to another group
// count as lowering it. A delete lowers it when the object set advisory or required. A spec that does not
// decode answers false: the rules below it in NeedsAdmin decide.
func evalGateLowered(kind Kind, before, after json.RawMessage) bool {
	if kind != KindOperation && kind != KindGroup {
		return false
	}
	b, okB := evalGateIn(before)
	a, okA := evalGateIn(after)
	switch {
	case !okB || !okA:
		return false
	case !a.exists:
		return evalGateRank(b.gate) > 0
	case b.gate == "" && a.gate != "":
		return a.gate != EvalGateRequired
	case b.gate == "" && a.gate == "":
		return kind == KindOperation && b.exists && a.group != b.group
	}
	return evalGateRank(a.gate) < evalGateRank(b.gate)
}

// evalGateView is the part of an operation's or a group's spec the gate rule reads.
type evalGateView struct {
	exists      bool
	gate, group string
}

// evalGateIn reads settings.eval_gate and an operation's group from a spec; exists is false for an empty or
// null spec.
func evalGateIn(spec json.RawMessage) (evalGateView, bool) {
	var v struct {
		Group    string `json:"group"`
		Settings struct {
			EvalGate string `json:"eval_gate"`
		} `json:"settings"`
	}
	t := bytes.TrimSpace(spec)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return evalGateView{}, true
	}
	if json.Unmarshal(t, &v) != nil {
		return evalGateView{}, false
	}
	return evalGateView{exists: true, gate: v.Settings.EvalGate, group: v.Group}, true
}

// noEvalGate refuses an eval_gate in settings that are not an operation's, a group's or the project defaults'.
func noEvalGate(p *problems, field string, s Settings) {
	if s.EvalGate != "" {
		p.add(field+".eval_gate", "eval_gate is set on an operation, a group or the project defaults")
	}
}
