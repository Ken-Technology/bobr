// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import "github.com/Ken-Technology/bobr/internal/core"

// privacy drops each route entry that does not meet the call's privacy requirement. Task 02 of the tenancy
// workstream fills it. Until then it fails closed: a call with any requirement, from the registry
// (Settings.Privacy) or its own (ResolveInput.Privacy), is refused, so nothing goes to a vendor unchecked.
func (st *state) privacy() error {
	if requires(st.res.Settings.Privacy) || requires(st.in.Privacy) {
		return &core.VendorError{Kind: core.ErrPrivacy, Message: "privacy routing is not built yet"}
	}
	return nil
}

// requires reports whether n asks for anything.
func requires(n *core.PrivacyNeed) bool {
	return n != nil && (n.ZDR || n.NoTraining || len(n.Regions) > 0)
}
