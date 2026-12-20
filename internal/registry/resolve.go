// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RegisterReason is the reason on the change row of an operation a call registered.
const RegisterReason = "registered by the first call that named it"

// RegisterActor is the actor on that change row, with actor kind "system".
const RegisterActor = "gateway"

// MaxUnsorted is how many unsorted operations a project can hold before calls stop registering new ones.
const MaxUnsorted = 1000

// Resolver is the full resolution order. It registers an operation a call names for the first time.
type Resolver struct {
	store    core.Store
	registry *Memory
	log      *slog.Logger
	warnedAt atomic.Int64 // unix nanoseconds of the last "too many unsorted operations" warning
}

var _ core.Resolver = (*Resolver)(nil)

// NewResolver returns a resolver that registers unknown operations in st and refreshes reg after each one.
func NewResolver(st core.Store, reg *Memory, log *slog.Logger) *Resolver {
	return &Resolver{store: st, registry: reg, log: log}
}

type noRegisterKey struct{}

// WithoutRegistering marks ctx so Resolve registers nothing; GET /admin/v1/resolve uses it.
func WithoutRegistering(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRegisterKey{}, true)
}

// Resolve is ResolveFrom, then registers an unknown operation. Registering never fails the call: a
// call that resolved is served whatever the write does, and a call that did not resolve registers nothing.
func (r *Resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := ResolveFrom(snap, in)
	if err != nil {
		return nil, err
	}
	if _, known := snap.Operations[in.Operation]; in.Operation != "" && !known && ctx.Value(noRegisterKey{}) == nil {
		r.register(ctx, snap, in.Operation, res.Type)
	}
	return res, nil
}

// register writes an operation a call named for the first time under the group unsorted, with no settings,
// so each call keeps its own model until someone sets one. Past MaxUnsorted it writes nothing, nor for a former
// name of a renamed operation: calls to it run as the current one, and it is never registered again.
func (r *Resolver) register(ctx context.Context, snap *core.Snapshot, name string, typ core.OperationType) {
	if _, former := snap.FormerNames.Current(core.KindOperation, name); former {
		return
	}
	unsorted := 0
	for _, op := range snap.Operations {
		if op.Group == core.UnsortedGroup {
			unsorted++
		}
	}
	if unsorted >= MaxUnsorted {
		now, last := time.Now().UnixNano(), r.warnedAt.Load()
		if (last == 0 || now-last >= int64(time.Minute)) && r.warnedAt.CompareAndSwap(last, now) {
			r.log.Warn(fmt.Sprintf("project %s has %d unsorted operations; operation %s is served but not registered",
				snap.Project, unsorted, name), "project", snap.Project, "operation", name)
		}
		return
	}

	// A caller that hangs up does not stop the write.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	spec, err := json.Marshal(core.OperationSpec{Group: core.UnsortedGroup, Type: typ})
	if err != nil {
		r.log.Warn("registry: could not register an operation a call named", "project", snap.Project, "operation", name, "err", err)
		return
	}
	create := int64(0)
	_, _, err = r.store.Put(ctx, core.PutObject{Project: snap.Project, Kind: core.KindOperation, Name: name, Spec: spec,
		Reason: RegisterReason, Actor: RegisterActor, ActorKind: "system", ExpectedVersion: &create})
	switch {
	case err == nil:
		if err := r.registry.Refresh(ctx, snap.Project); err != nil {
			r.log.Warn("registry: refresh after registering an operation", "project", snap.Project, "operation", name, "err", err)
		}
	case errors.Is(err, core.ErrVersionConflict):
		// Another call registered it first.
	default:
		r.log.Warn("registry: could not register an operation a call named", "project", snap.Project, "operation", name, "err", err)
	}
}

// ResolveFrom resolves without writing anything: project defaults, then group, then operation, then variant,
// then the matching scope overrides from the widest to the narrowest. It never writes to snap.
// For a new operation, or one still in group unsorted, the model the caller asked for comes right after the
// group: it beats the project defaults and the unsorted group, and loses to a model set on the operation, a
// variant or an override. It fails closed on the objects the snapshot skipped (snap.SkippedNames): a call to a
// skipped operation is ErrUnreadable, while a group, override or settings object is skipped every call is
// sensitive, and the privacy requirement such an object sets still narrows the calls it reaches (SkippedPrivacy).
func ResolveFrom(snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	t := in.Type
	if t == "" {
		t = core.TypeChat
	}
	if in.Operation != "" && !core.ValidName(in.Operation) {
		// The operation comes in the header, the native body or a route's query: the message names none of them.
		return nil, core.Errorf(core.ErrInvalid,
			"operation must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
	}
	if in.Operation == "" && in.RequestedModel == "" {
		return nil, core.Errorf(core.ErrInvalid, "name the operation in the %s header, or a model in the request", core.HeaderOperation)
	}
	switch {
	case in.Variant != "" && in.Fallback:
		return nil, core.Errorf(core.ErrInvalid, "fallback does not go with a named variant")
	case in.Variant != "" && in.Operation == "":
		return nil, core.Errorf(core.ErrInvalid, "name the operation to name a variant")
	}
	if in.Override != nil {
		if err := core.ValidateSettings(*in.Override); err != nil {
			return nil, err
		}
	}

	// An operation this binary cannot decode may be sensitive: refuse the call rather than serve it as a new one.
	if in.Operation != "" && slices.Contains(snap.SkippedNames[core.KindOperation], in.Operation) {
		return nil, core.Errorf(core.ErrUnreadable, "operation %s is stored in a form this server cannot read", in.Operation)
	}

	res := &core.Resolved{Operation: in.Operation, Group: core.UnsortedGroup, Variant: core.DefaultVariant, Type: t}
	// A group, override or settings object this binary cannot decode may turn capture off for this call.
	res.Sensitive = len(snap.SkippedNames[core.KindGroup]) > 0 || len(snap.SkippedNames[core.KindOverride]) > 0 ||
		len(snap.SkippedNames[core.KindSettings]) > 0
	op, known := snap.Operations[in.Operation]
	known = known && in.Operation != ""
	if known {
		res.Group, res.Sensitive = op.Group, res.Sensitive || op.Sensitive
		if op.Type != "" {
			if op.Type != t {
				article := "a"
				if strings.ContainsRune("aeio", rune(op.Type[0])) {
					article = "an"
				}
				return nil, core.Errorf(core.ErrInvalid, "operation %s is %s %s operation, not %s", in.Operation, article, op.Type, t)
			}
			res.Type = op.Type
		}
	}

	s := snap.Settings.Defaults
	if g, ok := snap.Groups[res.Group]; ok {
		s = core.MergeSettings(s, g.Settings)
	}
	// A new operation, or one still in group unsorted, runs the model the caller asked for: it beats the
	// project defaults and the unsorted group, and loses to a model set on the operation, a variant or an
	// override. MergeSettings drops the vendor order of the model it replaces. When neither level sets a
	// model, there is none to replace: a vendor order set there with no model stays, and the caller's model
	// is taken below, as for any operation that sets no model.
	if (!known || res.Group == core.UnsortedGroup) && in.RequestedModel != "" && s.Model != "" {
		s = core.MergeSettings(s, core.Settings{Model: in.RequestedModel})
	}
	if known {
		s = core.MergeSettings(s, op.Settings)
		var v core.Variant
		switch {
		case in.Variant != "":
			var ok bool
			if v, ok = namedVariant(op.Variants, in.Variant); !ok {
				return nil, core.Errorf(core.ErrNotFound, "operation %s has no variant %s", in.Operation, in.Variant)
			}
		case in.Fallback:
			v = StableVariant(op.Variants)
		default:
			v = PickVariant(in.Operation, op.Variants, in.UnitKey)
		}
		res.Variant = v.Name
		s = core.MergeSettings(s, v.Settings)
	} else if in.Variant != "" {
		// A variant exists only on a registered operation: a typo in an eval config must not run the default.
		return nil, core.Errorf(core.ErrNotFound, "operation %s has no variant %s", in.Operation, in.Variant)
	}
	for _, o := range MatchingOverrides(snap, in.Operation, res.Group, in.Tenant, in.Entity) {
		s = core.MergeSettings(s, o.Settings)
	}
	// A skipped group, override or settings object still narrows the requirement of every call it reaches.
	if need, _ := SkippedPrivacy(snap, in.Operation, res.Group, in.Tenant, in.Entity); need != nil {
		s.Privacy = core.Narrow(s.Privacy, need)
	}
	if in.Override != nil {
		s = core.MergeSettings(s, *in.Override)
	}

	model := s.Model
	if model == "" {
		model = in.RequestedModel
	}
	if model == "" {
		return nil, core.Errorf(core.ErrNoModel, "operation %s sets no model and the request names none", in.Operation)
	}
	spec, ok := snap.Models[model]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "model %s is not registered", model)
	}
	if !slices.Contains(spec.Types, res.Type) {
		return nil, core.Errorf(core.ErrInvalid, "model %s does not serve %s calls", model, res.Type)
	}
	route, err := core.EffectiveRoute(model, spec.Route, s.Vendors)
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "operation %s: %v", in.Operation, err)
	}

	s.Model = model
	spec.Route = route // spec is a copy: the snapshot's model keeps its own route
	res.Settings, res.ModelName, res.ModelVersion, res.Model = s, model, snap.ModelVersion[model], spec
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			v, ok := snap.Vendors[rv.Vendor]
			if !ok {
				continue // the router refuses it
			}
			if res.Vendors == nil {
				res.Vendors = map[string]core.VendorEndpoint{}
			}
			res.Vendors[rv.Vendor] = core.VendorEndpoint{Adapter: v.Adapter, BaseURL: v.BaseURL, KeyHeader: v.KeyHeader, MaxTokensField: v.MaxTokensField}
		}
	}
	res.ConfigHash = ConfigHash(res)
	return res, nil
}

// SkippedPrivacy is what the skipped group, override and settings objects that reach a call of operation in group
// for tenant and entity require (snap.SkippedPrivacy): need, narrowed from each one whose requirement was read, and
// unreadable, "<kind> <name>" of the first one whose requirement could not be read ("" when none). A skipped
// settings object reaches every call, a group the calls of its operations, and an override the calls its match
// matches: every call when its match could not be read either.
func SkippedPrivacy(snap *core.Snapshot, operation, group, tenant, entity string) (need *core.PrivacyNeed, unreadable string) {
	for _, sp := range snap.SkippedPrivacy {
		switch {
		case sp.Kind == core.KindGroup && sp.Name != group,
			sp.Kind == core.KindOverride && !overrideMatches(sp.Match, operation, group, tenant, entity):
			continue
		case sp.Unreadable:
			if unreadable == "" {
				unreadable = string(sp.Kind) + " " + sp.Name
			}
		default:
			need = core.Narrow(need, sp.Need)
		}
	}
	return need, unreadable
}

// MatchingOverrides is the snapshot's overrides that apply to a call of operation in group for tenant and entity,
// from the widest to the narrowest: the order ResolveFrom merges their settings in.
func MatchingOverrides(snap *core.Snapshot, operation, group, tenant, entity string) []core.OverrideSpec {
	var matched []core.OverrideSpec
	for _, o := range snap.Overrides {
		if overrideMatches(o, operation, group, tenant, entity) {
			matched = append(matched, o)
		}
	}
	slices.SortStableFunc(matched, func(a, b core.OverrideSpec) int { return cmp.Compare(overrideRank(a), overrideRank(b)) })
	return matched
}

// overrideRank orders overrides from the widest to the narrowest: who*3 + target, where who is 1 for a
// tenant, 2 for an entity and 3 for both, and target is 0 for none (the override applies across the project),
// 1 for a group and 2 for an operation. A project-wide override ranks below a group or operation override of
// the same tenant and entity, and above every override of a narrower who.
func overrideRank(o core.OverrideSpec) int {
	who := 0
	if o.Tenant != "" {
		who++
	}
	if o.Entity != "" {
		who += 2
	}
	target := 0
	switch {
	case o.Operation != "":
		target = 2
	case o.Group != "":
		target = 1
	}
	return who*3 + target
}

// overrideMatches reports whether every field the override sets equals the call's. An override that names
// an operation never matches a call that named none.
func overrideMatches(o core.OverrideSpec, operation, group, tenant, entity string) bool {
	return (o.Operation == "" || o.Operation == operation) &&
		(o.Group == "" || o.Group == group) &&
		(o.Tenant == "" || o.Tenant == tenant) &&
		(o.Entity == "" || o.Entity == entity)
}

// ConfigHash is the first 16 lowercase hex characters of the SHA-256 of res as JSON, with ConfigHash,
// Experiment, NoDirectFallback and BudgetSwitch empty: a label or an SDK rule never changes what a call sends.
// encoding/json writes struct fields in order and map keys sorted, so one config has one hash. A
// resolver wrapper that changes a Resolved after ResolveFrom sets ConfigHash from it again.
func ConfigHash(res *core.Resolved) string {
	c := *res
	c.ConfigHash, c.Experiment, c.NoDirectFallback = "", "", false
	c.BudgetSwitch = nil
	c.Settings.EvalGate = "" // the gate belongs to the operation: it never stops reuse
	b, err := json.Marshal(c)
	if err != nil {
		return "" // a spec read from JSON always marshals
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// CallConfigHash is ConfigHash of a copy of res with Dropped nil and its route as it runs on the operator's keys,
// so a tenant key, or its rotation, never splits a config. An entry on a tenant key (Credential set) is left out
// when the route also holds the operator entry it was copied from (a fallback key), and else stands as that entry:
// no credential, and the claims (Privacy) of the matching entry of model, the route of res's model in the snapshot
// (none when model has no such entry). The tenancy resolver wrapper and the batch lane resolver set ConfigHash with
// it. It never writes into res.
func CallConfigHash(res *core.Resolved, model []core.Tier) string {
	c := *res
	c.Dropped = nil
	c.Model.Route = operatorRoute(res.Model.Route, model)
	return ConfigHash(&c)
}

// operatorRoute is route as CallConfigHash hashes it: route itself when no entry runs on a tenant key; else new
// tiers, each tenant-key entry left out or standing as its operator entry, and a tier left with no entry dropped.
func operatorRoute(route, model []core.Tier) []core.Tier {
	keyed := slices.ContainsFunc(route, func(t core.Tier) bool {
		return slices.ContainsFunc(t.Vendors, func(rv core.RouteVendor) bool { return rv.Credential != "" })
	})
	if !keyed {
		return route
	}
	var out []core.Tier
	for _, tier := range route {
		var kept []core.RouteVendor
		for _, rv := range tier.Vendors {
			if rv.Credential != "" {
				if _, ok := operatorEntry(route, rv, false); ok {
					continue // a fallback key: the operator's own entry is in the route too
				}
				rv.Credential, rv.Privacy = "", nil
				if op, ok := operatorEntry(model, rv, true); ok {
					rv.Privacy = op.Privacy
				}
			}
			kept = append(kept, rv)
		}
		if len(kept) > 0 {
			out = append(out, core.Tier{Vendors: kept, Pool: tier.Pool})
		}
	}
	return out
}

// operatorEntry is the first entry of route on the operator's key that is rv but for its credential and claims,
// and but for Send when anySend is set (a snapshot's entries have none; the privacy filter sets it on a call's).
func operatorEntry(route []core.Tier, rv core.RouteVendor, anySend bool) (core.RouteVendor, bool) {
	bare := func(e core.RouteVendor) core.RouteVendor {
		e.Credential, e.Privacy = "", nil
		if anySend {
			e.Send = nil
		}
		return e
	}
	want := bare(rv)
	for _, tier := range route {
		for _, e := range tier.Vendors {
			if e.Credential == "" && reflect.DeepEqual(bare(e), want) {
				return e, true
			}
		}
	}
	return core.RouteVendor{}, false
}
