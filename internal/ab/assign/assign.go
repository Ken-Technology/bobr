// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package assign draws a running experiment's arm for each call. It reads the in-memory snapshot only: it never
// touches the database and never fails a call.
package assign

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Wrap returns a resolver that draws a running experiment's arm before calling next (spec section 4).
//
// In order: a call that names a variant or brings run settings passes through; so does a call on an operation
// with no running experiment. A fallback call (what an SDK caches for a gateway outage) runs the experiment's
// control when the control is live, and never enters the test. Every other call draws its arm with
// registry.PickVariant salted by the experiment's name, keyed on the experiment's unit, and its answer names
// the experiment. Every error comes from next.
func Wrap(next core.Resolver) core.Resolver { return resolver{next: next} }

type resolver struct{ next core.Resolver }

func (r resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	// Named: the caller picked the variant, or runs its own settings.
	if in.Variant != "" || in.Override != nil || in.Operation == "" || snap == nil {
		return r.next.Resolve(ctx, snap, in)
	}
	name, exp := snap.RunningExperiment(in.Operation)
	op, known := snap.Operations[in.Operation]
	if exp == nil || !known {
		return r.next.Resolve(ctx, snap, in)
	}
	spec := exp.WithDefaults()

	// Fallback: the control when it is live, else the registry's stable variant. A direct call never enters a test.
	if in.Fallback {
		if live(op.Variants, spec.Control) {
			in.Fallback, in.Variant = false, spec.Control
		}
		return r.next.Resolve(ctx, snap, in)
	}

	// The draw. An empty unit draws anew on each call.
	in.Variant = registry.PickVariant(name, op.Variants, unitOf(spec.Unit, in)).Name
	res, err := r.next.Resolve(ctx, snap, in)
	if err != nil {
		return nil, err
	}
	res.Experiment = name
	return res, nil
}

// unitOf is the call field the experiment randomizes on; "" for unit call.
func unitOf(k core.UnitKind, in core.ResolveInput) string {
	switch k {
	case core.UnitTenant:
		return in.Tenant
	case core.UnitEntity:
		return in.Entity
	case core.UnitCall:
		return ""
	}
	return in.UnitKey
}

// live reports whether vs has a variant called name with weight above 0. No variants means default at 100.
func live(vs []core.Variant, name string) bool {
	if len(vs) == 0 {
		return name == core.DefaultVariant
	}
	for _, v := range vs {
		if v.Name == name {
			return v.Weight > 0
		}
	}
	return false
}
