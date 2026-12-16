// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkVendors refuses a write whose settings name a vendor order
// (Settings.Vendors) the model does not route to, a write that puts an
// operation on a model that does not serve the operation's type, and a model
// write whose route vendor sets a timeout out of bounds or changes
// retry_ms to one out of bounds (checkTimeouts), and a vendor write that sets
// a catalog.list no lister has (checkCatalogList). The model a
// block applies to is the nearest one set, from the block itself outwards: a
// variant, its operation, the group, the project defaults; for an override,
// its own, then those of the operation or group it names. A block whose model
// is set nowhere (the call's own model decides) is not checked here. A model
// that does not exist is refused by checkRefs; checkVendors skips such a block
// only because checkRefs reports it.
//
// An operation still in group unsorted, or an override that names one, runs
// the model a call names over the group's and the project defaults'
// (registry.ResolveFrom), and its vendor order then applies to that model. So
// a block whose model is set only on those two levels is checked against
// neither the operation's type nor the vendor order: the resolver checks each
// call's own model.
//
// The type is checked on each block of an operation (its own settings, or each
// variant's when it has variants, since every call runs one) and of an
// override that names an operation, whether or not the block sets vendors. A group, the settings object and an override on a group
// have no type. A model write that drops a type some operation uses is not
// refused: those calls answer 400 when they resolve. Nor is a block on a model
// with no sync route entry that sets no vendor order: a live call on it fails
// when it resolves, and the model's batch or flex lane may serve it.
//
// A family name stands for the family's current model. An embedding operation
// may not name a family. As for types, a group or settings write is not checked
// against the operations that inherit it: the family resolver refuses such a call.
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
	if _, ok := decoded.(*core.ModelSpec); ok {
		name := in.Name
		if in.RenameFrom != "" {
			name = in.RenameFrom // a rename keeps the model's own timeouts: compare with it under its old name
		}
		stored, err := s.storedModel(ctx, tx, in.Project, name)
		if err != nil {
			return err
		}
		if err := checkTimeouts(decoded, stored); err != nil {
			return err
		}
	}
	if err := s.checkAdapterTypes(ctx, tx, in, decoded, batch); err != nil {
		return err
	}
	if v, ok := decoded.(*core.VendorSpec); ok && v.Catalog != nil {
		if err := s.checkCatalogList(ctx, tx, in, v.Catalog.List); err != nil {
			return err
		}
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
		case *core.FamilySpec:
			*dst.(*core.FamilySpec) = *v
		}
		return nil
	}
	// chains holds, for each settings block of the object, the block and then every wider level, nearest first.
	var chains [][]core.Settings
	// opName and opType are the operation the chains belong to; "" for an object with no type. untypedFirst
	// skips the type check on the first chain when its nearest model is not the one a call runs: an
	// operation's own block when it has variants (every call runs a variant, and each variant's chain holds
	// the operation's block), and an override with no model of its own on such an operation.
	var opName string
	var opType core.OperationType
	untypedFirst, unsorted := false, false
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
		opName, opType, untypedFirst, unsorted = in.Name, v.Type, len(v.Variants) > 0, v.Group == core.UnsortedGroup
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
		if v.Operation != "" {
			// op.Type is "" when the operation does not exist. On an operation with variants, an override
			// that sets no model runs the variant's model, which the operation's own write checked.
			opName, opType, untypedFirst = v.Operation, op.Type, len(op.Variants) > 0 && v.Settings.Model == ""
			unsorted = op.Group == core.UnsortedGroup
		}
	}
	for i, chain := range chains {
		model, at := "", len(chain)
		for j, level := range chain {
			if level.Model != "" {
				model, at = level.Model, j
				break
			}
		}
		// The group and the project defaults are always the last two levels of an operation's chain.
		if unsorted && at >= len(chain)-2 {
			continue
		}
		typed := opType != "" && !(i == 0 && untypedFirst)
		if len(chain[0].Vendors) == 0 && !typed {
			continue
		}
		var m core.ModelSpec
		if err := read(core.KindModel, model, &m); err != nil {
			return err
		}
		label := model // the model as the errors name it
		if len(m.Route) == 0 && model != "" {
			// catalog: a family name stands for the family's current model.
			var f core.FamilySpec
			if err := read(core.KindFamily, model, &f); err != nil {
				return err
			}
			if f.Current != "" {
				if typed && opType == core.TypeEmbedding {
					return core.Errorf(core.ErrInvalid, "operation %s: embedding operations name a model, not a family", opName)
				}
				if err := read(core.KindModel, f.Current, &m); err != nil {
					return err
				}
				label = f.Current + " (family " + model + ")"
			}
		}
		if len(m.Route) == 0 {
			continue // no model set at any level, or one that does not exist, which checkRefs refuses
		}
		if typed && !slices.Contains(m.Types, opType) {
			return core.Errorf(core.ErrInvalid, "operation %s: model %s does not serve %s calls", opName, label, opType)
		}
		if len(chain[0].Vendors) == 0 {
			continue
		}
		if _, err := core.EffectiveRoute(label, m.Route, chain[0].Vendors); err != nil {
			return err
		}
	}
	return nil
}

// checkTimeouts refuses a model whose route vendor sets timeout_ms, first_token_ms, first_answer_ms or idle_ms above
// core.MaxTimeoutMS, a pair of waitOrder out of order the write changes, or a retry_ms the write changes to one out of
// bounds: from 1 to core.MinRetryLeftMS, which makes no retry, or above core.MaxRetryMS. The write changes an entry's
// retry_ms, or a pair of its waitOrder, unless stored, the model as it is before the write (nil for a new one), has
// an entry of the same vendor, vendor model, lane, service tier and speed with the same values, so a write that
// carries values stored out of a bound, a catalog pass's or a person's, goes through. It is a write check, not part
// of core.DecodeSpec, so a model stored out of a bound still loads: the shorter of a pair then ends the wait alone.
func checkTimeouts(decoded any, stored *core.ModelSpec) error {
	m, ok := decoded.(*core.ModelSpec)
	if !ok {
		return nil
	}
	keptRetry, keptWait := map[routeEntry]bool{}, map[waitKey]bool{}
	if stored != nil {
		for _, tier := range stored.Route {
			for _, rv := range tier.Vendors {
				keptRetry[routeEntryOf(rv, rv.RetryMS)] = true
				for k, w := range waitOrder {
					keptWait[waitKey{k, routeEntryOf(rv, w.below.ms(rv), w.above.ms(rv))}] = true
				}
			}
		}
	}
	for i, tier := range m.Route {
		for j, rv := range tier.Vendors {
			for _, f := range []struct {
				name string
				ms   int
			}{{"timeout_ms", rv.TimeoutMS}, {"first_token_ms", rv.FirstTokenMS}, {"first_answer_ms", rv.FirstAnswerMS}, {"idle_ms", rv.IdleMS}} {
				if f.ms > core.MaxTimeoutMS {
					return core.Errorf(core.ErrInvalid, "invalid model spec: route[%d].vendors[%d].%s: must be <= %d (one hour), got %d",
						i, j, f.name, core.MaxTimeoutMS, f.ms)
				}
			}
			for k, w := range waitOrder {
				lo, hi := w.below.ms(rv), w.above.ms(rv)
				if lo > 0 && hi > 0 && lo >= hi && !keptWait[waitKey{k, routeEntryOf(rv, lo, hi)}] {
					return core.Errorf(core.ErrInvalid, "invalid model spec: route[%d].vendors[%d].%s: must be below %s (%d), %s, got %d",
						i, j, w.below.name, w.above.name, hi, w.why, lo)
				}
			}
			switch {
			case keptRetry[routeEntryOf(rv, rv.RetryMS)]:
			case rv.RetryMS > 0 && rv.RetryMS <= core.MinRetryLeftMS:
				return core.Errorf(core.ErrInvalid, "invalid model spec: route[%d].vendors[%d].retry_ms: must be 0 or above %d "+
					"(no retry starts with 5 s or less of it left), got %d", i, j, core.MinRetryLeftMS, rv.RetryMS)
			case rv.RetryMS > core.MaxRetryMS:
				return core.Errorf(core.ErrInvalid, "invalid model spec: route[%d].vendors[%d].retry_ms: must be <= %d (four minutes, "+
					"under a proxy's 300-second timeout), got %d", i, j, core.MaxRetryMS, rv.RetryMS)
			}
		}
	}
	return nil
}

// waitBound is one of a route entry's bounds on the wait for a stream's start.
type waitBound struct {
	name string
	ms   func(core.RouteVendor) int
}

var (
	timeoutBound     = waitBound{"timeout_ms", func(rv core.RouteVendor) int { return rv.TimeoutMS }}
	firstTokenBound  = waitBound{"first_token_ms", func(rv core.RouteVendor) int { return rv.FirstTokenMS }}
	firstAnswerBound = waitBound{"first_answer_ms", func(rv core.RouteVendor) int { return rv.FirstAnswerMS }}
)

// waitOrder is each pair of a route entry's bounds a write keeps in order when both are set: below under above,
// since otherwise above ends the wait first and below never does. For a stream, timeout_ms and first_answer_ms bound
// the same wait, for the first text or tool call delta, and first_token_ms the wait for the first output, which comes
// no later.
var waitOrder = []struct {
	below, above waitBound
	why          string
}{
	{firstTokenBound, timeoutBound, "which bounds the same wait"},
	{firstAnswerBound, timeoutBound, "which bounds the same wait"},
	{firstTokenBound, firstAnswerBound, "which ends the wait first"},
}

// waitKey is a route entry with the values of the pair waitOrder[pair], as checkTimeouts matches a write's entries to
// the stored ones.
type waitKey struct {
	pair  int
	entry routeEntry
}

// routeEntry is a route entry with the values of one bound, its retry_ms, or of a pair of its bounds, as
// checkTimeouts matches a write's entries to the stored ones.
type routeEntry struct {
	vendor, vendorModel, lane, serviceTier, speed string
	ms                                            [2]int
}

func routeEntryOf(rv core.RouteVendor, ms ...int) routeEntry {
	e := routeEntry{vendor: rv.Vendor, vendorModel: rv.VendorModel, lane: rv.LaneOf(), serviceTier: rv.ServiceTier, speed: rv.Speed}
	copy(e.ms[:], ms)
	return e
}

// storedModel is a model as the table holds it before the write: nil when it does not exist or does not decode.
func (s *PG) storedModel(ctx context.Context, tx pgx.Tx, project, name string) (*core.ModelSpec, error) {
	spec, err := s.specAfter(ctx, tx, project, core.KindModel, name, nil)
	if err != nil || spec == nil {
		return nil, err
	}
	v, err := core.DecodeSpec(core.KindModel, spec)
	if err != nil {
		return nil, nil
	}
	m, _ := v.(*core.ModelSpec)
	return m, nil
}

// checkCatalogList refuses a vendor write that sets catalog.list to a name no lister has (core.CatalogListProblem).
// A vendor stored with such a name before keeps it through a write that leaves it as it was, so a write of another
// field is not refused; its list fails each run with the same words.
func (s *PG) checkCatalogList(ctx context.Context, tx pgx.Tx, in core.PutObject, list string) error {
	problem := core.CatalogListProblem(list)
	if problem == "" {
		return nil
	}
	raw, err := s.specAfter(ctx, tx, in.Project, core.KindVendor, in.Name, nil)
	if err != nil {
		return err
	}
	var stored struct {
		Catalog *struct {
			List string `json:"list"`
		} `json:"catalog"`
	}
	if raw != nil && json.Unmarshal(raw, &stored) == nil && stored.Catalog != nil && stored.Catalog.List == list {
		return nil
	}
	return core.Errorf(core.ErrInvalid, "%s", problem)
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
