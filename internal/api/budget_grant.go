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

// budgets, rate limits: the grant budget-limits:<budget> lets a key below admin set that one budget's bucket_limits
// through PATCH /admin/v1/objects/budget/<budget>, and the grant rate-limits:<name> that one rate limit's through
// PATCH /admin/v1/objects/rate_limit/<name>, and nothing else. Two gates keep a write below admin out, and each gets
// one rule here: budgetGrantRoute lets the key reach the PATCH handler (checkRole), budgetGrantWrite lets the
// write through when only bucket_limits changes (checkAdmin). Every other check of the write stays as it is.

// budgetGrantPattern is the one route the grants open.
const budgetGrantPattern = "PATCH /admin/v1/objects/{kind}/{name}"

// limitGrants maps each kind whose bucket_limits a key below admin may set to the grant that lets it, by object name.
var limitGrants = map[core.Kind]func(name string) string{
	core.KindBudget: core.BudgetLimitsGrant,

	// rate limits: rate-limits:<name>
	core.KindRateLimit: core.RateLimitsGrant,
}

// budgetGrantRoute returns rt with its Role lowered to p.Role when the request is
// PATCH /admin/v1/objects/{kind}/{name} for a kind of limitGrants and p holds that kind's grant for name.
// Otherwise it returns rt.
func budgetGrantRoute(r *http.Request, rt Route, p core.Principal) Route {
	grant, ok := limitGrants[core.Kind(r.PathValue("kind"))]
	if r.Method != http.MethodPatch || rt.Pattern != budgetGrantPattern || !ok || !core.HasGrant(p, grant(r.PathValue("name"))) {
		return rt
	}
	rt.Role = p.Role // rt is a copy: the route table is never changed
	return rt
}

// budgetGrantWrite reports whether a write below admin may go through on a grant: a PATCH of an existing
// object of a kind of limitGrants (before is not empty), not a delete, by a principal holding that kind's grant for
// in.Name, whose after equals before in every field but bucket_limits.
func budgetGrantWrite(r *http.Request, in core.PutObject, before, after json.RawMessage) bool {
	grant, ok := limitGrants[in.Kind]
	if r.Method != http.MethodPatch || r.Pattern != budgetGrantPattern || !ok || in.Delete ||
		len(before) == 0 || !core.HasGrant(principal(r), grant(in.Name)) {
		return false
	}
	b, okB := specOutsideBucketLimits(before)
	a, okA := specOutsideBucketLimits(after)
	return okB && okA && reflect.DeepEqual(b, a)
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
