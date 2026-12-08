// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// resolveLive resolves in on snap, then runs the tenant key check (checkTenantKeys) on the answer. When the check
// finds a key the answer runs on revoked, it resolves again on the snapshot without it, which the check answers,
// until every tenant key the answer runs on has been read live. It answers the snapshot the answer was resolved on,
// which the call sends with: never one that holds a key the check found revoked. A call, GET /admin/v1/resolve and
// the budget check resolve through it, so the three agree. Only the first resolve may register an operation.
func (a *API) resolveLive(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Snapshot, *core.Resolved, error) {
	res, err := a.p.Resolver.Resolve(ctx, snap, in)
	checked := map[string]bool{} // each tenant key this call has read, and whether it was live
	for err == nil {
		var changed bool
		if snap, changed = a.checkTenantKeys(ctx, snap, res, checked); !changed {
			break
		}
		res, err = a.p.Resolver.Resolve(registry.WithoutRegistering(ctx), snap, in)
	}
	return snap, res, err
}

// checkTenantKeys is the tenant key check. The registry's snapshot learns of a tenant key revoked on another process
// only at its next poll, so before a call runs on a tenant key, the process asks the database whether the key is
// still live: a revoke answered by any process stops the key on every process at once. It reads every tenant key
// res runs on that checked does not hold yet, in one batched lookup on the store's key check connections
// (keyLookups, Store.TenantKeyStates), as the API key check does: a call only takes the answer of a lookup that
// started after it arrived, and the database sees one tenant key query at a time from a process, however many calls
// wait for it. A call on the operator's keys only makes no lookup. It records each key it read in checked, with
// whether it was live.
//
// When no key res runs on was revoked, it answers changed false. When one was, it drops it from the registry's
// memory for good (registry.Memory.ForgetTenantKeys), with the key that replaced it, if any, in its place, and
// answers that snapshot and changed true: the caller resolves again, so the call goes where the route's rules send a
// call of a tenant with no key for that vendor, or on the key that replaced it, as on the process that answered the
// revoke. That includes an entry whose key snap no longer holds, such as a replaced key's slot after a load that read
// the database before the replace: the resolver keeps that entry, which no attempt can open, so the check puts the
// successor in.
//
// When a lookup fails or takes longer than keyCheckTimeout, the call runs on the keys memory holds, so a database
// outage does not stop calls, and a warning is logged at most once every keyCheckWarnEvery. For keyCheckPause after
// that, calls make no lookup and run on what memory holds. A key the process has found revoked is never used again,
// outage or not: memory no longer holds it. A call whose context ends while it waits answers changed false; the
// router then sends nothing.
func (a *API) checkTenantKeys(ctx context.Context, snap *core.Snapshot, res *core.Resolved, checked map[string]bool) (*core.Snapshot, bool) {
	var ids []string
	for _, tier := range res.Model.Route {
		for _, rv := range tier.Vendors {
			if _, done := checked[rv.Credential]; rv.Credential != "" && !done && !slices.Contains(ids, rv.Credential) {
				ids = append(ids, rv.Credential)
			}
		}
	}
	if len(ids) == 0 || a.tenantLookups.paused() {
		return snap, false
	}
	states, err := a.tenantLookups.getAll(ctx, ids)
	if err != nil {
		if ctx.Err() == nil && a.tenantLookups.warn() {
			a.p.Log.Warn("tenant key check: the database did not answer; running the call on the tenant keys this process holds, which may have been revoked on another process",
				"err", err)
		}
		return snap, false
	}
	gone := map[string]*core.TenantKey{}
	for _, id := range ids {
		st := states[id] // an id the database does not have reads as revoked, with no successor
		checked[id] = st.Live
		if st.Live {
			continue
		}
		gone[id] = st.Next
		if st.Next != nil {
			checked[st.Next.ID] = true // read live by the same query
		}
	}
	if len(gone) == 0 {
		return snap, false
	}
	a.p.Log.Info("tenant key check: a tenant key was revoked; this process no longer uses it", "project", snap.Project,
		"key_ids", slices.Sorted(maps.Keys(gone)))
	return a.p.Registry.ForgetTenantKeys(snap, gone), true
}
