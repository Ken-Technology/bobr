// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package simple holds the first version of each call-path part: the
// simplest thing that serves a call. Later work replaces a part behind its
// core interface and changes its one line in internal/server/wire.go.
package simple

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Resolver merges project defaults, group, operation and first-variant settings.
type Resolver struct{}

var _ core.Resolver = Resolver{}

// Resolve returns the config the call runs with. An empty operation wraps
// core.ErrInvalid; an unknown operation or model wraps core.ErrNotFound.
func (Resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	if in.Operation == "" {
		return nil, wrapf(core.ErrInvalid, "name the operation in the X-Bobr-Operation header")
	}
	op, ok := snap.Operations[in.Operation]
	if !ok {
		return nil, wrapf(core.ErrNotFound, "operation %s is not registered", in.Operation)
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
		return nil, wrapf(core.ErrNotFound, "operation %s names no model, and the request names none", in.Operation)
	}
	m, ok := snap.Models[s.Model]
	if !ok {
		return nil, wrapf(core.ErrNotFound, "model %s is not registered", s.Model)
	}
	typ := op.Type
	if typ == "" {
		typ = in.Type
	}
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

// Merge returns base with each field that over sets replacing it (a non-empty string, a MaxTokens above 0, a non-nil pointer).
func Merge(base, over core.Settings) core.Settings {
	if over.Model != "" {
		base.Model = over.Model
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

// kindError reads as a plain sentence and wraps a core error, so errors.Is finds it.
type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string { return e.msg }
func (e *kindError) Unwrap() error { return e.kind }

func wrapf(kind error, format string, args ...any) error {
	return &kindError{kind: kind, msg: fmt.Sprintf(format, args...)}
}
