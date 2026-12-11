// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import (
	"context"
	"maps"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Router sends to the first vendor of the first tier of the effective route
// (res.Model.Route) only: no fallback, no retries. It ignores RouteHints.
type Router struct{ Gate core.Gate }

var _ core.Router = Router{}

// Do asks the gate, then sends once, in the order the core.Router contract gives.
func (r Router) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	if len(res.Model.Route) == 0 || len(res.Model.Route[0].Vendors) == 0 {
		return core.Errorf(core.ErrInvalid, "model %s has no route", res.ModelName)
	}
	t, err := TargetFor(snap, res.ModelName, 0, res.Model.Route[0].Vendors[0])
	if err != nil {
		return err
	}
	done, refused := r.Gate.Allow(t)
	if refused != nil {
		onAttempt(core.Attempt{Target: t, Err: refused})
		return refused
	}
	att := send(ctx, t)
	done(att.Usage, att.Err)
	onAttempt(att)
	if att.Err != nil {
		return att.Err
	}
	return nil
}

// TargetFor builds the target for one route vendor, with no API key (the pipeline fills it in).
// Project is snap.Project and Model is modelName. Adapter, BaseURL, KeyHeader, Headers and
// MaxTokensField come from the vendor's spec. VendorModel is rv.VendorModel, or modelName when that is empty.
func TargetFor(snap *core.Snapshot, modelName string, tier int, rv core.RouteVendor) (core.Target, error) {
	v, ok := snap.Vendors[rv.Vendor]
	if !ok {
		return core.Target{}, core.Errorf(core.ErrInvalid, "model %s routes to vendor %s, which is not registered", modelName, rv.Vendor)
	}
	vm := rv.VendorModel
	if vm == "" {
		vm = modelName
	}
	// adapters: the capabilities are the route vendor's whole object when set, else the model's. VendorSpec's
	// maps and slices are shared with the snapshot: an adapter never writes into them.
	model := snap.Models[modelName].Capabilities
	caps := model
	if rv.Capabilities != nil {
		caps = *rv.Capabilities
	}
	return core.Target{
		Project: snap.Project, Model: modelName, Vendor: rv.Vendor, Adapter: v.Adapter, BaseURL: v.BaseURL,
		KeyHeader: v.KeyHeader, Headers: maps.Clone(v.Headers), MaxTokensField: v.MaxTokensField,
		VendorModel: vm, ServiceTier: rv.ServiceTier, Route: rv, Tier: tier,
		VendorSpec: v, Dialect: core.MergeDialect(v.Dialect, rv.Dialect), Via: rv.Via, ThinkingBudgets: caps.ThinkingBudgets,
		NoTemperature: rv.DropsTemperature(model),
	}, nil
}
