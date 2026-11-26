// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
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
		return evalGateOfSpec(snap, op)
	}
	return cmp.Or(snap.Settings.Defaults.EvalGate, EvalGateOff)
}

// EvalGateLoweredOperations lists, sorted, each operation whose eval_gate is less strict in is than in was. It is
// the half of the lowering rule that NeedsAdmin, which reads one object, cannot see: an unset gate inherits its
// group's or the project defaults', so setting off on an operation, unsetting a group's gate or moving an
// operation to another group can lower it. An operation is holds and was does not counts when its own gate is
// below the one it would inherit, so a delete and a create cannot set off either. An operation is no longer
// holds is left out: deleting one is NeedsAdmin's rule.
func EvalGateLoweredOperations(was, is *Snapshot) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(is.Operations)) {
		before := EvalGateOf(was, name)
		if _, ok := was.Operations[name]; !ok {
			op := is.Operations[name]
			op.Settings.EvalGate = ""
			before = evalGateOfSpec(is, op)
		}
		if evalGateRank(EvalGateOf(is, name)) < evalGateRank(before) {
			out = append(out, name)
		}
	}
	return out
}

// evalGateOfSpec is EvalGateOf for an operation's spec: its own gate, else its group's, else the defaults'.
func evalGateOfSpec(snap *Snapshot, op OperationSpec) string {
	if op.Settings.EvalGate != "" {
		return op.Settings.EvalGate
	}
	if g, ok := snap.Groups[op.Group]; ok && g.Settings.EvalGate != "" {
		return g.Settings.EvalGate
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

// evalGateLowered reports whether a write of an operation or a group leaves its eval_gate less strict than
// before. An object that does not exist on a side, and an unset gate, read as off, so a delete of a gated
// object lowers it. A spec that does not decode answers false: the rules below it in NeedsAdmin decide.
func evalGateLowered(kind Kind, before, after json.RawMessage) bool {
	if kind != KindOperation && kind != KindGroup {
		return false
	}
	b, okB := evalGateIn(before)
	a, okA := evalGateIn(after)
	return okB && okA && evalGateRank(a) < evalGateRank(b)
}

// evalGateIn reads settings.eval_gate from an operation's or a group's spec; "" for an empty or null spec.
func evalGateIn(spec json.RawMessage) (string, bool) {
	var v struct {
		Settings struct {
			EvalGate string `json:"eval_gate"`
		} `json:"settings"`
	}
	if t := bytes.TrimSpace(spec); len(t) > 0 && json.Unmarshal(t, &v) != nil {
		return "", false
	}
	return v.Settings.EvalGate, true
}

// noEvalGate refuses an eval_gate in settings that are not an operation's, a group's or the project defaults'.
func noEvalGate(p *problems, field string, s Settings) {
	if s.EvalGate != "" {
		p.add(field+".eval_gate", "eval_gate is set on an operation, a group or the project defaults")
	}
}
