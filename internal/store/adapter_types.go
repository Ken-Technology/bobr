// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkAdapterTypes refuses a model or vendor write that leaves a route vendor unable to serve its model, or a fast
// entry on a vendor that cannot send its speed.
// A model write checks each of its route vendors; a vendor write checks the route vendors that name it on
// every model of the project. Objects are read as the write will leave them (the batch, then the table).
// A vendor or model that will not exist is skipped: checkRefs reports it. decoded is in.Spec decoded.
func (s *PG) checkAdapterTypes(ctx context.Context, tx pgx.Tx, in core.PutObject, decoded any, batch []core.PutObject) error {
	var problem string
	switch spec := decoded.(type) {
	case *core.ModelSpec:
		vendors := map[string]*core.VendorSpec{} // by name; nil for one that will not exist or does not decode
		for _, tier := range spec.Route {
			for _, rv := range tier.Vendors {
				v, seen := vendors[rv.Vendor]
				if !seen {
					var err error
					if v, err = s.vendorAfter(ctx, tx, in.Project, rv.Vendor, batch); err != nil {
						return err
					}
					vendors[rv.Vendor] = v
				}
				if v != nil && problem == "" {
					problem = routeProblem(in.Name, spec, rv, v)
				}
			}
		}
	case *core.VendorSpec:
		models, err := s.modelsAfter(ctx, tx, in.Project, batch)
		if err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(models)) {
			m := models[name]
			for _, tier := range m.Route {
				for _, rv := range tier.Vendors {
					if rv.Vendor == in.Name && problem == "" {
						problem = routeProblem(name, m, rv, spec)
					}
				}
			}
		}
	}
	if problem != "" {
		return core.Errorf(core.ErrInvalid, "%s", problem)
	}
	return nil
}

// vendorAfter is the named vendor's spec as the write will leave it: nil when it will not exist or does not decode.
func (s *PG) vendorAfter(ctx context.Context, tx pgx.Tx, project, name string, batch []core.PutObject) (*core.VendorSpec, error) {
	raw, err := s.specAfter(ctx, tx, project, core.KindVendor, name, batch)
	if err != nil || raw == nil {
		return nil, err
	}
	v, err := core.DecodeSpec(core.KindVendor, raw)
	if err != nil {
		return nil, nil
	}
	spec, _ := v.(*core.VendorSpec)
	return spec, nil
}

// modelsAfter is every model of the project as the write will leave it, by name: the live models in the table,
// with the batch's model puts and deletes of the same project applied over them. A model that does not decode is
// left out.
func (s *PG) modelsAfter(ctx context.Context, tx pgx.Tx, project string, batch []core.PutObject) (map[string]*core.ModelSpec, error) {
	rows, err := tx.Query(ctx, `SELECT name, spec FROM registry_objects WHERE project = $1 AND kind = $2 AND NOT deleted`,
		project, string(core.KindModel))
	if err != nil {
		return nil, err
	}
	raws := map[string][]byte{}
	for rows.Next() {
		var name string
		var spec []byte
		if err := rows.Scan(&name, &spec); err != nil {
			rows.Close()
			return nil, err
		}
		raws[name] = spec
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, p := range batch {
		if p.Project != project || p.Kind != core.KindModel {
			continue
		}
		if p.Delete {
			delete(raws, p.Name)
		} else {
			raws[p.Name] = p.Spec
		}
	}
	models := make(map[string]*core.ModelSpec, len(raws))
	for name, raw := range raws {
		v, err := core.DecodeSpec(core.KindModel, raw)
		if err != nil {
			continue
		}
		if m, ok := v.(*core.ModelSpec); ok {
			models[name] = m
		}
	}
	return models, nil
}

// viaChatTypes are the types a via chat route vendor serves through the bridge.
var viaChatTypes = []core.OperationType{core.TypeChat, core.TypeEvaluation, core.TypeOCR}

// routeProblem is the first rule rv, a route vendor of model on vendor v, breaks, or "".
func routeProblem(model string, m *core.ModelSpec, rv core.RouteVendor, v *core.VendorSpec) string {
	info, ok := core.LookupAdapter(v.Adapter)
	if !ok {
		return "" // the vendor's own check refuses an unknown adapter
	}
	caps := m.Capabilities
	if rv.Capabilities != nil {
		caps = *rv.Capabilities
	}
	served := core.ServedTypes(*v)
	if rv.Dialect != nil && !info.Dialects {
		return fmt.Sprintf("model %s: vendor %s (adapter %s) takes no dialect", model, rv.Vendor, v.Adapter)
	}
	if len(rv.Body) > 0 && !info.BodyFields {
		return fmt.Sprintf("model %s: vendor %s (adapter %s) sends no body fields of a route entry", model, rv.Vendor, v.Adapter)
	}
	if rv.Speed != "" {
		cannot := fmt.Sprintf("model %s: vendor %s (adapter %s) cannot send speed %s", model, rv.Vendor, v.Adapter, rv.Speed)
		if info.FastMode == nil {
			return cannot
		}
		if why := info.FastMode(*v, core.MergeDialect(v.Dialect, rv.Dialect)); why != "" {
			return cannot + "; " + why
		}
	}
	if rv.Via == core.TypeChat {
		if !slices.Contains(served, core.TypeChat) {
			return fmt.Sprintf("model %s: vendor %s (adapter %s) does not serve chat, which via chat needs", model, rv.Vendor, v.Adapter)
		}
		for _, t := range m.Types {
			if !slices.Contains(viaChatTypes, t) {
				return fmt.Sprintf("model %s: vendor %s cannot serve %s through chat; via chat serves chat, evaluation and ocr", model, rv.Vendor, t)
			}
		}
		if !caps.JSONSchema {
			return fmt.Sprintf("model %s: vendor %s: via chat needs json_schema in the capabilities", model, rv.Vendor)
		}
	} else {
		for _, t := range m.Types {
			if !slices.Contains(served, t) {
				return fmt.Sprintf("model %s: vendor %s (adapter %s) does not serve %s", model, rv.Vendor, v.Adapter, t)
			}
		}
	}
	if d := core.MergeDialect(v.Dialect, rv.Dialect); d.ThinkingToggle() {
		var levels []core.ThinkingLevel // the distinct levels other than none
		for _, l := range caps.ThinkingLevels {
			if l != core.ThinkingNone && !slices.Contains(levels, l) {
				levels = append(levels, l)
			}
		}
		if len(levels) > 1 {
			return fmt.Sprintf("model %s: vendor %s sends thinking as an on and off toggle (%s), so the model declares at most none and one other level",
				model, rv.Vendor, d.Thinking)
		}
	}
	return ""
}
