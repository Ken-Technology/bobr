// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// pickStored applies the narrowest stored pick for the call's tenant and entity, from the snapshot only: tenant and
// entity over entity over tenant, an operation over a group at each (core.PickRank, narrowest first).
//
// A pick the call may still run switches the call to it; an own_key pick also sets ForceKey, so the key step runs the
// call only on the tenant's key. A stale pick (no longer in the list, not registered, not serving the call's type,
// or an own_key model and the tenant has no key for it) leaves the model and route as the inner resolve chose them
// and sets only Picked, so the row shows it. A stale pick never fails a call, and never falls through to a wider
// pick: the narrowest pick is the tenant's choice.
func (st *state) pickStored() error {
	tenant, entity := st.in.Tenant, st.in.Entity
	if (tenant == "" && entity == "") || len(st.snap.Picks) == 0 {
		return nil
	}
	found, ok := st.narrowestPick()
	if !ok {
		return nil
	}
	model, own := found.Model, st.res.ModelName
	if model == own {
		st.res.Picked = own
		return nil
	}
	pm, ok := core.AllowedPick(st.res.Settings.Picks, own, model)
	if !ok {
		st.res.Picked = model
		return nil
	}
	// Every check comes before usePick, so a stale pick never leaves st.res half switched.
	spec, ok := st.snap.Models[model]
	if !ok || !slices.Contains(spec.Types, st.res.Type) || (pm.OwnKey && !st.tenantHasKey(spec.Route)) {
		st.res.Picked = model
		return nil
	}
	if err := st.usePick(model); err != nil {
		st.res.Picked = model
		return nil
	}
	if pm.OwnKey {
		st.ForceKey = true
	}
	return nil
}

// narrowestPick answers the narrowest stored pick for the call, trying the keys from PickRank's narrowest down and
// skipping one that needs an operation, a tenant or an entity the call has not got.
func (st *state) narrowestPick() (core.Pick, bool) {
	op, grp, tenant, entity := st.res.Operation, st.res.Group, st.in.Tenant, st.in.Entity
	for _, k := range [...]struct{ byOp, byTenant, byEntity bool }{
		{true, true, true},   // the operation, for the tenant and the entity
		{false, true, true},  // the group, for the tenant and the entity
		{true, false, true},  // the operation, for the entity
		{false, false, true}, // the group, for the entity
		{true, true, false},  // the operation, for the tenant
		{false, true, false}, // the group, for the tenant
	} {
		if (k.byOp && op == "") || (!k.byOp && grp == "") || (k.byTenant && tenant == "") || (k.byEntity && entity == "") {
			continue
		}
		var o, g, t, e string
		if k.byOp {
			o = op
		} else {
			g = grp
		}
		if k.byTenant {
			t = tenant
		}
		if k.byEntity {
			e = entity
		}
		if p, ok := st.snap.Picks[core.PickKey(o, g, t, e)]; ok {
			return p, true
		}
	}
	return core.Pick{}, false
}
