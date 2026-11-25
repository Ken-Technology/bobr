// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package tenancy is the resolver wrapper that applies picks, tenant keys and privacy routing to a call, between
// the registry's resolve and the router. It works from the snapshot only: no database read and no network call.
package tenancy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Resolver wraps a core.Resolver with picks, tenant keys and privacy routing.
type Resolver struct{ inner core.Resolver }

var _ core.Resolver = (*Resolver)(nil)

// New wraps inner.
func New(inner core.Resolver) *Resolver { return &Resolver{inner: inner} }

// state is what the steps share. res is a copy of the inner answer whose route the steps may change.
type state struct {
	in       core.ResolveInput
	snap     *core.Snapshot
	res      *core.Resolved
	dropped  []core.RouteDrop
	ForceKey bool // an own_key pick: the key step treats the tenant_keys setting as required
}

// steps run in order after the inner resolve. A test may replace it.
var steps = []func(*state) error{(*state).pick, (*state).keys, (*state).privacy, (*state).failClosed, (*state).finish}

// pickCallStep and pickStoredStep are the two steps pick chooses between. A test may replace them.
var pickCallStep, pickStoredStep = (*state).pickCall, (*state).pickStored

// errChecks is the error of a call whose checks panicked. It never holds the panic value.
var errChecks = errors.New("bobr: the tenancy checks failed; nothing was sent")

// Resolve calls the inner resolver, then runs steps in order on a copy of its answer, and stops at the first
// error. An inner error comes back as it is. A panic in a step answers errChecks, which the pipeline answers 500
// with nothing sent: a call that cannot be checked is not sent.
func (r *Resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (res *core.Resolved, err error) {
	inner, err := r.inner.Resolve(ctx, snap, in)
	if err != nil {
		return nil, err
	}
	defer func() {
		if recover() != nil {
			// The stack names the step that panicked. The panic value is never logged: it may hold a prompt or a key.
			slog.Default().Error("tenancy: a check panicked; nothing was sent", "stack", string(debug.Stack()))
			res, err = nil, errChecks
		}
	}()
	cp := *inner
	cp.Model.Route = cloneRoute(inner.Model.Route)
	cp.Vendors = maps.Clone(inner.Vendors)
	st := &state{in: in, snap: snap, res: &cp}
	for _, step := range steps {
		if err := step(st); err != nil {
			return nil, err
		}
	}
	return st.res, nil
}

// pick applies a pick: nil when st.in.Override names a model (the caller chose it: budgets' cheaper model, an eval
// run, and a pick must not undo that); else the per-call pick when st.in.Pick is set, else the narrowest stored
// pick. The key step and the privacy filter still run on the route either way.
func (st *state) pick() error {
	if st.in.Override != nil && st.in.Override.Model != "" {
		return nil
	}
	if st.in.Pick != "" {
		return pickCallStep(st)
	}
	return pickStoredStep(st)
}

// failClosed refuses a call with no route entry left: nothing is sent.
func (st *state) failClosed() error {
	for _, tier := range st.res.Model.Route {
		if len(tier.Vendors) > 0 {
			return nil
		}
	}
	if st.res.Privacy != nil {
		return privacyUnmet(st.res.Privacy, fmt.Sprintf("no vendor of model %s meets %s", st.res.ModelName, st.res.Privacy))
	}
	return core.Errorf(core.ErrInvalid, "no vendor is left in the route of model %s", st.res.ModelName)
}

// finish sets the flags, rebuilds the vendor list and recomputes the config hash. Sensitive is set for a call that
// requires zdr, and NoDirectFallback for a call with a requirement or an entry on a tenant key; neither is ever
// cleared, since the operation or another wrapper may have set it. The hash is taken on a copy with every
// credential blank and no Dropped, so a tenant key, or its rotation, never splits a config.
func (st *state) finish() error {
	res := st.res
	if res.Privacy != nil && res.Privacy.ZDR {
		res.Sensitive = true
	}
	res.Vendors = nil
	for _, tier := range res.Model.Route {
		for _, rv := range tier.Vendors {
			if rv.Credential != "" {
				res.NoDirectFallback = true
			}
			v, ok := st.snap.Vendors[rv.Vendor]
			if !ok {
				continue // the router refuses it, as for the registry's own answer
			}
			if res.Vendors == nil {
				res.Vendors = map[string]core.VendorEndpoint{}
			}
			res.Vendors[rv.Vendor] = core.VendorEndpoint{Adapter: v.Adapter, BaseURL: v.BaseURL, KeyHeader: v.KeyHeader, MaxTokensField: v.MaxTokensField}
		}
	}
	if res.Privacy != nil {
		res.NoDirectFallback = true
	}
	res.Dropped = nil
	if len(st.dropped) > 0 {
		res.Dropped = st.dropped
	}
	hashed := *res
	hashed.Model.Route = cloneRoute(res.Model.Route)
	for _, tier := range hashed.Model.Route {
		for i := range tier.Vendors {
			tier.Vendors[i].Credential = ""
		}
	}
	hashed.Dropped = nil
	res.ConfigHash = registry.ConfigHash(&hashed)
	return nil
}

// cloneRoute copies the tiers and their entry slices; entry values are copied, nested maps and a tier's pool shared
// and never written. A nil route or entry slice stays nil, so the copy marshals as the original does.
func cloneRoute(route []core.Tier) []core.Tier {
	if route == nil {
		return nil
	}
	out := make([]core.Tier, len(route))
	for i, tier := range route {
		out[i] = core.Tier{Vendors: slices.Clone(tier.Vendors), Pool: tier.Pool}
	}
	return out
}

// usePick switches st.res to model: the model's spec with the route EffectiveRoute(model, spec.Route, nil),
// ModelName, ModelVersion, Settings.Model, Settings.Vendors nil, and Picked = model. An unknown model or one
// that does not serve st.res.Type is an error wrapping ErrInvalid. Tasks 05 and 06 call it.
func (st *state) usePick(model string) error {
	spec, ok := st.snap.Models[model]
	if !ok {
		return core.Errorf(core.ErrInvalid, "model %s is not registered", model)
	}
	if !slices.Contains(spec.Types, st.res.Type) {
		return core.Errorf(core.ErrInvalid, "model %s does not serve %s calls", model, st.res.Type)
	}
	route, err := core.EffectiveRoute(model, spec.Route, nil)
	if err != nil {
		return err
	}
	spec.Route = cloneRoute(route) // EffectiveRoute may hand back the snapshot's own slices
	st.res.Model, st.res.ModelName, st.res.ModelVersion = spec, model, st.snap.ModelVersion[model]
	st.res.Settings.Model, st.res.Settings.Vendors, st.res.Picked = model, nil, model
	return nil
}

// tenantHasKey reports whether the tenant has a live key for a vendor of route.
func (st *state) tenantHasKey(route []core.Tier) bool {
	if st.in.Tenant == "" {
		return false
	}
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if _, ok := st.snap.TenantKeyIDs[st.in.Tenant+"\x00"+rv.Vendor]; ok {
				return true
			}
		}
	}
	return false
}
