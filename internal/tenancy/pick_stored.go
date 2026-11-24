// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

// pickStored applies the narrowest stored pick for the call's tenant and entity. Task 06 of the tenancy workstream
// fills it. Until then it does nothing: no pick can be stored yet, and a stale stored pick never fails a call.
func (st *state) pickStored() error {
	return nil
}
