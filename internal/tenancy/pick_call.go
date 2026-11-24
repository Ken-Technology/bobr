// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import "github.com/Ken-Technology/bobr/internal/core"

// pickCall applies the call's own pick (ResolveInput.Pick, from X-Bobr-Pick). Task 05 of the tenancy workstream
// fills it. Until then it fails closed: every per-call pick is refused, never ignored.
func (st *state) pickCall() error {
	return core.Errorf(core.ErrInvalid, "picks are not built yet")
}
