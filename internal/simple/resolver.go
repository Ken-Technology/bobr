// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package simple holds the first version of each call-path part: the
// simplest thing that serves a call. Later work replaces a part behind its
// core interface and changes its one line in internal/server/wire.go.
package simple

import (
	"context"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Resolver merges project defaults, group, operation and first-variant settings.
type Resolver struct{}

var _ core.Resolver = Resolver{}

// Resolve returns the config the call runs with, with the effective route in
// Model.Route. An empty operation, an operation of another type than the
// route's, and a vendor order that names a vendor outside the model's route
// wrap core.ErrInvalid; an unknown operation or model wraps core.ErrNotFound.
func (Resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	if in.Operation == "" {
		return nil, core.Errorf(core.ErrInvalid, "name the operation in the X-Bobr-Operation header")
	}
	op, ok := snap.Operations[in.Operation]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "operation %s is not registered", in.Operation)
	}
	if op.Type != "" && in.Type != "" && op.Type != in.Type {
		article := "a"
		if strings.ContainsRune("aeio", rune(op.Type[0])) {
			article = "an"
		}
		return nil, core.Errorf(core.ErrInvalid, "operation %s is %s %s operation, not %s", in.Operation, article, op.Type, in.Type)
	}
	s := Merge(snap.Settings.Defaults, snap.Groups[op.Group].Settings)
	s = Merge(s, op.Settings)
	variant := core.DefaultVariant
	if len(op.Variants) > 0 {
		variant = op.Variants[0].Name
		s = Merge(s, op.Variants[0].Settings)
	}
	if s.Model == "" {
		s.Model = in.RequestedModel
	}
	if s.Model == "" {
		return nil, core.Errorf(core.ErrNotFound, "operation %s names no model, and the request names none", in.Operation)
	}
	m, ok := snap.Models[s.Model]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "model %s is not registered", s.Model)
	}
	typ := op.Type
	if typ == "" {
		typ = in.Type
	}
	route, err := core.EffectiveRoute(s.Model, m.Route, s.Vendors)
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "operation %s: %v", in.Operation, err)
	}
	m.Route = route
	r := &core.Resolved{
		Operation: in.Operation, Group: op.Group, Variant: variant, Type: typ, Sensitive: op.Sensitive,
		Settings: s, ModelName: s.Model, ModelVersion: snap.ModelVersion[s.Model], Model: m,
	}
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			v, ok := snap.Vendors[rv.Vendor]
			if !ok {
				continue // the router refuses it
			}
			if r.Vendors == nil {
				r.Vendors = map[string]core.VendorEndpoint{}
			}
			r.Vendors[rv.Vendor] = core.VendorEndpoint{Adapter: v.Adapter, BaseURL: v.BaseURL, KeyHeader: v.KeyHeader, MaxTokensField: v.MaxTokensField}
		}
	}
	return r, nil
}

// Merge returns base with each field that over sets replacing it (a non-empty string or list, a MaxTokens above 0,
// a non-nil pointer). When over sets a different Model and no Vendors, the Vendors of base are dropped: a vendor
// order belongs to the model it was written for.
func Merge(base, over core.Settings) core.Settings {
	if over.Model != "" {
		if over.Model != base.Model {
			base.Vendors = nil
		}
		base.Model = over.Model
	}
	if len(over.Vendors) > 0 {
		base.Vendors = over.Vendors
	}
	if over.Thinking != core.ThinkingUnset {
		base.Thinking = over.Thinking
	}
	if over.MaxTokens > 0 {
		base.MaxTokens = over.MaxTokens
	}
	if over.Temperature != nil {
		base.Temperature = over.Temperature
	}
	if over.Prompt != nil {
		base.Prompt = over.Prompt
	}
	if over.Cache != nil {
		base.Cache = over.Cache
	}
	if over.Capture != nil {
		base.Capture = over.Capture
	}
	return base
}
