// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// FamilyResolver resolves a family name to the family's current model. It wraps the resolver inner, which must
// be the foundation's resolver or a wrapper around it.
//
// It is the innermost resolver wrapper, and it reads only the snapshot: no store, no network. The inner resolver
// gets a view of the snapshot in which each family name is also a model, the family's current model with Family
// set to the family's name, under that model's version; the view is built once per snapshot. When the call's
// settings named a family, the answer names the current model, so the call runs it and its row carries the
// family. A model and a family never share a name in a store that runs this wrapper; where an older registry has
// both, the model wins. An embedding operation never runs through a family: vectors from two models do not compare.
type FamilyResolver struct {
	inner core.Resolver
	mu    sync.Mutex
	views map[string]familyView // by project: the last snapshot seen and its view
}

// familyView is a snapshot and the view of it the inner resolver gets.
type familyView struct{ snap, view *core.Snapshot }

var _ core.Resolver = (*FamilyResolver)(nil)

// NewFamilyResolver wraps inner. It panics when inner is nil.
func NewFamilyResolver(inner core.Resolver) *FamilyResolver {
	if inner == nil {
		panic("modelcat.NewFamilyResolver: inner is nil")
	}
	return &FamilyResolver{inner: inner, views: map[string]familyView{}}
}

// Resolve resolves in on the view of snap, then turns a family the settings named into its current model. A
// snapshot with no families goes straight to the inner resolver.
func (r *FamilyResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	if len(snap.Families) == 0 {
		return r.inner.Resolve(ctx, snap, in)
	}
	res, err := r.inner.Resolve(ctx, r.view(snap), in)
	if err != nil {
		return nil, r.familyError(ctx, snap, in, err)
	}
	fam, isFamily := snap.Families[res.ModelName]
	if _, isModel := snap.Models[res.ModelName]; !isFamily || isModel {
		return res, nil
	}
	if res.Type == core.TypeEmbedding {
		return nil, core.Errorf(core.ErrInvalid, "embedding operations name a model, not a family")
	}
	// The view already set ModelVersion, Model.Family (the family's name) and Model.Catalog (the current model's).
	res.ModelName, res.Settings.Model, res.Model.Types = fam.Current, fam.Current, snap.Models[fam.Current].Types
	res.ConfigHash = registry.ConfigHash(res)
	return res, nil
}

// familyError is err as the store says it when the call's model is a family. The inner resolver names the family
// alone ("model swift does not serve rerank calls"); when the family's current model does not serve the call's type,
// or its route lacks a vendor of the call's vendor order, this names the model and the family, as the store's write
// check does: "model swift-2 (family swift) does not serve rerank calls". To read the call's model and vendor order,
// it resolves the call once more through the inner resolver, registering nothing, on a copy of the view in which
// each family serves the call's type on a route of every vendor; that runs only for a call refused as invalid. Any
// other error, and one about anything else, is err as it is.
func (r *FamilyResolver) familyError(ctx context.Context, snap *core.Snapshot, in core.ResolveInput, err error) error {
	if !errors.Is(err, core.ErrInvalid) {
		return err
	}
	var every core.Tier
	for _, v := range slices.Sorted(maps.Keys(snap.Vendors)) {
		every.Vendors = append(every.Vendors, core.RouteVendor{Vendor: v})
	}
	if in.Override != nil {
		for _, v := range in.Override.Vendors {
			every.Vendors = append(every.Vendors, core.RouteVendor{Vendor: v})
		}
	}
	loose := *r.view(snap)
	loose.Models = maps.Clone(loose.Models)
	for f := range snap.Families {
		spec, ok := loose.Models[f]
		if _, isModel := snap.Models[f]; isModel || !ok {
			continue
		}
		spec.Types = append(slices.Clone(spec.Types), cmp.Or(in.Type, core.TypeChat))
		spec.Route = []core.Tier{every}
		loose.Models[f] = spec
	}
	res, lerr := r.inner.Resolve(registry.WithoutRegistering(ctx), &loose, in)
	if lerr != nil {
		return err
	}
	fam, isFamily := snap.Families[res.ModelName]
	if _, isModel := snap.Models[res.ModelName]; !isFamily || isModel {
		return err
	}
	if res.Type == core.TypeEmbedding {
		return core.Errorf(core.ErrInvalid, "embedding operations name a model, not a family")
	}
	cur, label := snap.Models[fam.Current], fam.Current+" (family "+res.ModelName+")"
	if !slices.Contains(cur.Types, res.Type) {
		return core.Errorf(core.ErrInvalid, "model %s does not serve %s calls", label, res.Type)
	}
	if _, rerr := core.EffectiveRoute(label, cur.Route, res.Settings.Vendors); rerr != nil {
		return core.Errorf(core.ErrInvalid, "operation %s: %v", in.Operation, rerr)
	}
	return err
}

// ResolveFrom is registry.ResolveFrom with family names resolved as FamilyResolver resolves them. A part that
// reads an operation's config without the resolver chain (cache plans, the flex plan, picks, batch files) calls
// it instead of registry.ResolveFrom, so an operation that names a family resolves there to the family's current
// model, as its calls do. Like registry.ResolveFrom it writes nothing and registers nothing.
func ResolveFrom(snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	return direct.Resolve(context.Background(), snap, in)
}

// direct is the family resolver ResolveFrom uses. It keeps the last view per project, as the server's does.
var direct = NewFamilyResolver(resolveFrom{})

// resolveFrom is registry.ResolveFrom as a core.Resolver.
type resolveFrom struct{}

func (resolveFrom) Resolve(_ context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	return registry.ResolveFrom(snap, in)
}

// view returns the view of snap: the one built for this same snapshot, else a new one, kept for the next call.
// The registry hands out one snapshot per project until it reloads, so a view is built once per snapshot.
func (r *FamilyResolver) view(snap *core.Snapshot) *core.Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.views[snap.Project]; ok && v.snap == snap {
		return v.view
	}
	view := buildView(snap)
	r.views[snap.Project] = familyView{snap: snap, view: view}
	return view
}

// buildView copies snap with each family name added to its models, as the family's current model. The snapshot
// is shared, so it is never written: the view has its own Models and ModelVersion. A family is left out when a
// model has its name (the model wins) or its current model is not in the snapshot. A family's model serves
// embedding too, so the inner resolver never refuses an embedding call on a family for its type, and Resolve
// refuses it with its own text.
func buildView(snap *core.Snapshot) *core.Snapshot {
	view := *snap
	view.Models = make(map[string]core.ModelSpec, len(snap.Models)+len(snap.Families))
	view.ModelVersion = make(map[string]int64, len(snap.ModelVersion)+len(snap.Families))
	maps.Copy(view.Models, snap.Models)
	maps.Copy(view.ModelVersion, snap.ModelVersion)
	for f, fs := range snap.Families {
		cur, ok := snap.Models[fs.Current]
		if _, clash := snap.Models[f]; clash || !ok {
			continue
		}
		spec := cur
		spec.Family = f
		spec.Types = slices.Clone(cur.Types)
		if !slices.Contains(spec.Types, core.TypeEmbedding) {
			spec.Types = append(spec.Types, core.TypeEmbedding)
		}
		view.Models[f] = spec
		view.ModelVersion[f] = snap.ModelVersion[fs.Current]
	}
	return &view
}
