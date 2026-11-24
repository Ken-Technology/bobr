// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import "github.com/Ken-Technology/bobr/internal/core"

// keys puts a copy of each route entry whose vendor the tenant has a live key for on that key. Task 09 of the
// tenancy workstream fills it. Until then it fails closed: a call of a tenant with a live key for a vendor of the
// route is refused, so it never runs on the operator's key unasked.
func (st *state) keys() error {
	if st.tenantHasKey(st.res.Model.Route) {
		return core.Errorf(core.ErrInvalid, "tenant keys are not built yet")
	}
	return nil
}
