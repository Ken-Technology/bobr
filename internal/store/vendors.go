// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkVendors refuses a write whose settings name a vendor order
// (Settings.Vendors) the model does not route to. The model a block's vendors
// apply to is the nearest one set, from the block itself outwards: a variant,
// its operation, the group, the project defaults; for an override, its own,
// then those of the operation or group it names. A block whose model is set
// nowhere (the call's own model decides) or names a model that does not exist
// is not checked here: the resolver checks every call.
//
// Objects are read as the write will leave them: from batch, the other writes
// of the same PutMany, before the table.
func (s *PG) checkVendors(ctx context.Context, tx pgx.Tx, in core.PutObject, batch []core.PutObject) error {
	if in.Delete {
		return nil
	}
	decoded, err := core.DecodeSpec(in.Kind, in.Spec)
	if err != nil {
		return nil // check already refused it
	}
	// read decodes a live object's spec into dst, and leaves dst alone when the object does not exist.
	read := func(kind core.Kind, name string, dst any) error {
		if name == "" {
			return nil
		}
		spec, err := s.specAfter(ctx, tx, in.Project, kind, name, batch)
		if err != nil || spec == nil {
			return err
		}
		v, err := core.DecodeSpec(kind, spec)
		if err != nil {
			return nil
		}
		switch v := v.(type) {
		case *core.SettingsSpec:
			*dst.(*core.Settings) = v.Defaults
		case *core.GroupSpec:
			*dst.(*core.Settings) = v.Settings
		case *core.OperationSpec:
			*dst.(*core.OperationSpec) = *v
		case *core.ModelSpec:
			*dst.(*core.ModelSpec) = *v
		}
		return nil
	}
	// chains holds, for each settings block of the object, the block and then every wider level, nearest first.
	var chains [][]core.Settings
	var defaults, group core.Settings
	wider := func(groupName string) ([]core.Settings, error) {
		if err := errors.Join(read(core.KindSettings, "project", &defaults), read(core.KindGroup, groupName, &group)); err != nil {
			return nil, err
		}
		return []core.Settings{group, defaults}, nil
	}
	switch v := decoded.(type) {
	case *core.SettingsSpec:
		chains = [][]core.Settings{{v.Defaults}}
	case *core.GroupSpec:
		if err := read(core.KindSettings, "project", &defaults); err != nil {
			return err
		}
		chains = [][]core.Settings{{v.Settings, defaults}}
	case *core.OperationSpec:
		w, err := wider(v.Group)
		if err != nil {
			return err
		}
		chains = [][]core.Settings{append([]core.Settings{v.Settings}, w...)}
		for _, vr := range v.Variants {
			chains = append(chains, append([]core.Settings{vr.Settings, v.Settings}, w...))
		}
	case *core.OverrideSpec:
		var op core.OperationSpec
		if err := read(core.KindOperation, v.Operation, &op); err != nil {
			return err
		}
		w, err := wider(v.Group + op.Group) // an override names an operation or a group, never both
		if err != nil {
			return err
		}
		chains = [][]core.Settings{append([]core.Settings{v.Settings, op.Settings}, w...)}
	}
	for _, chain := range chains {
		if len(chain[0].Vendors) == 0 {
			continue
		}
		model := ""
		for _, level := range chain {
			if model = level.Model; model != "" {
				break
			}
		}
		var m core.ModelSpec
		if err := read(core.KindModel, model, &m); err != nil {
			return err
		}
		if len(m.Route) == 0 {
			continue // no model set at any level, or one that is not registered
		}
		if _, err := core.EffectiveRoute(model, m.Route, chain[0].Vendors); err != nil {
			return err
		}
	}
	return nil
}

// specAfter returns the spec an object will have once the batch is written: nil when it will not exist.
func (s *PG) specAfter(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, name string, batch []core.PutObject) ([]byte, error) {
	for _, p := range batch {
		if p.Project == project && p.Kind == kind && p.Name == name {
			if p.Delete {
				return nil, nil
			}
			return p.Spec, nil
		}
	}
	var spec []byte
	err := tx.QueryRow(ctx, `SELECT spec FROM registry_objects WHERE project = $1 AND kind = $2 AND name = $3 AND NOT deleted`,
		project, string(kind), name).Scan(&spec)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return spec, err
}
