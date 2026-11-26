// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkEvalGateWrite refuses with ErrForbidden a registry write by a caller below admin that leaves an operation
// reading a less strict eval_gate (core.EvalGateLoweredOperations). NeedsAdmin reads one object, so it cannot see
// an operation lose its group's or the project defaults' gate by setting off over it, by its group unsetting the
// gate, or by moving to another group. before and after are the project's live objects without and with the
// write; changed are its puts. A write bobr makes itself has no role and is not refused.
func checkEvalGateWrite(before, after map[objKey]json.RawMessage, changed []core.PutObject) error {
	if !slices.ContainsFunc(changed, func(p core.PutObject) bool {
		return (p.Kind == core.KindOperation || p.Kind == core.KindGroup) && p.ActorRole != "" && p.ActorRole != core.RoleAdmin
	}) {
		return nil
	}
	was, _ := privacySnapshot(before)
	is, _ := privacySnapshot(after)
	if ops := core.EvalGateLoweredOperations(was, is); len(ops) > 0 {
		return core.Errorf(core.ErrForbidden, "this change to operation %s needs the admin role", ops[0])
	}
	return nil
}
