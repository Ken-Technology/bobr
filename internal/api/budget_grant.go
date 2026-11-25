// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budgets: the grant budget-limits:<budget> lets a key below admin set that one budget's bucket_limits through
// PATCH /admin/v1/objects/budget/<budget>, and nothing else. Two gates keep a write below admin out, and each gets
// one rule here: budgetGrantRoute lets the key reach the PATCH handler (checkRole), budgetGrantWrite lets the
// write through when only bucket_limits changes (checkAdmin). Every other check of the write stays as it is.

// budgetGrantPattern is the one route the grant opens.
const budgetGrantPattern = "PATCH /admin/v1/objects/{kind}/{name}"

// budgetGrantRoute returns rt with its Role lowered to p.Role when the request is
// PATCH /admin/v1/objects/budget/{name} and p holds BudgetLimitsGrant(name). Otherwise it returns rt.
func budgetGrantRoute(r *http.Request, rt Route, p core.Principal) Route {
	if r.Method != http.MethodPatch || rt.Pattern != budgetGrantPattern || r.PathValue("kind") != string(core.KindBudget) ||
		!core.HasGrant(p, core.BudgetLimitsGrant(r.PathValue("name"))) {
		return rt
	}
	rt.Role = p.Role // rt is a copy: the route table is never changed
	return rt
}

// budgetGrantWrite reports whether a write below admin may go through on the grant: a PATCH of an
// existing budget (before is not empty), not a delete, by a principal holding BudgetLimitsGrant(in.Name),
// whose after equals before in every field but bucket_limits.
func budgetGrantWrite(r *http.Request, in core.PutObject, before, after json.RawMessage) bool {
	if r.Method != http.MethodPatch || r.Pattern != budgetGrantPattern || in.Kind != core.KindBudget || in.Delete ||
		len(before) == 0 || !core.HasGrant(principal(r), core.BudgetLimitsGrant(in.Name)) {
		return false
	}
	b, okB := specOutsideBucketLimits(before)
	a, okA := specOutsideBucketLimits(after)
	return okB && okA && reflect.DeepEqual(b, a)
}

// budgetGrantPinned answers 409 conflict and returns false when a write budgetGrantWrite allows expects a version
// other than version, the one checkAdmin compared it with. A PATCH always sends its expected version to the store, so
// without this a key could aim at the next version and undo an admin write that lands between the check and the write.
func (a *API) budgetGrantPinned(w http.ResponseWriter, in core.PutObject, version int64) bool {
	if in.ExpectedVersion == nil || *in.ExpectedVersion == version {
		return true // nil: writeObject pins a write below admin to version itself
	}
	a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrVersionConflict, "%s %s is at version %d; the write expected version %d",
		in.Kind, in.Name, version, *in.ExpectedVersion))
	return false
}

// specOutsideBucketLimits decodes a spec object with its numbers as written, and drops bucket_limits.
// ok is false when spec is not one JSON object.
func specOutsideBucketLimits(spec json.RawMessage) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(spec))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil || dec.More() {
		return nil, false
	}
	delete(m, "bucket_limits")
	return m, true
}
