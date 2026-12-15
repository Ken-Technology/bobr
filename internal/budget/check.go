// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// hardBudgetCanMatch reports whether some enforced hard budget of snap can match a call resolved to
// res: some call of the operation, made for some tenant by some caller, could add to it on some entry of
// res's route. The scope is the snapshot's project and res's group, operation, variant and model; each
// entry gives its vendor and, through core.PayerOf, its payer. It reads nothing but its two arguments, so
// a later wrapper step can ask it about a config it changed.
func hardBudgetCanMatch(snap *core.Snapshot, res *core.Resolved) bool {
	scope := core.CallScope{Project: snap.Project, Group: res.Group, Operation: res.Operation, Variant: res.Variant, Model: res.ModelName}
	for _, spec := range snap.Budgets {
		if !spec.Hard || !enforced(spec) {
			continue
		}
		for _, tr := range res.Model.Route {
			for _, rv := range tr.Vendors {
				payer, _ := core.PayerOf(rv)
				if canMatch(spec, scope, rv.Vendor, payer) {
					return true
				}
			}
		}
	}
	return false
}

// canMatch is MatchesCall with the call's tenant and caller unknown: true when some tenant and some caller make
// MatchesCall true for an attempt of scope c on entry vendor paid by payer. c.Tenant and c.Caller are ignored.
// Neither rules a budget out by itself: a budget whose match names tenants (callers) matches one of them, and
// exclude excludes only the values it names. Every other dimension is decided by MatchesCall.
func canMatch(spec core.BudgetSpec, c core.CallScope, vendor, payer string) bool {
	for _, tenant := range unknownValues(spec.Match.Tenant, spec.Exclude.Tenant) {
		for _, caller := range unknownValues(spec.Match.Caller, spec.Exclude.Caller) {
			c.Tenant, c.Caller = tenant, caller
			if spec.MatchesCall(c, vendor, payer) {
				return true
			}
		}
	}
	return false
}

// unknownValues are the values worth trying for a field whose value is not known: match's values, else one
// value exclude does not name.
func unknownValues(match, exclude []string) []string {
	if len(match) > 0 {
		return match
	}
	v := ""
	for slices.Contains(exclude, v) {
		v += "x"
	}
	return []string{v}
}
