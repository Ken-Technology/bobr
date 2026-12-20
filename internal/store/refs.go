// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// objKey names one object of a project.
type objKey struct {
	Kind core.Kind
	Name string
}

func (k objKey) String() string { return string(k.Kind) + " " + k.Name }

// refProblem is one name that points nowhere: From names To, which does not exist.
type refProblem struct {
	From, To objKey
	Text     string
}

// refRule is one rule that refuses a name pointing nowhere: it returns the problems in one project's live objects.
// An object that does not decode names nothing, but it still exists for the objects that name it.
type refRule func(objs map[objKey]json.RawMessage) []refProblem

// refRules are the rules refProblems runs, one per line.
var refRules = []refRule{
	modelVendorRule,
	modelAliasRule,
	settingsModelRule,
	promptBindingRule,
	vendorOrderRule,
	operationGroupRule,
	overrideTargetRule,

	// Every new kind whose objects name other objects adds a rule here, in its own refs_<workstream>.go file, so a
	// write that names something missing is refused the same way on every path. Each workstream adds its rule under
	// its own slot comment.

	// prompts: bound prompts and labels exist

	// ab: an experiment names an operation that exists
	experimentRefs,

	// evals: a suite names rubrics and judges that exist
	evalsRefRule,

	// budgets: a budget names what exists
	budgetRefsRule,

	// rate limits: a rate limit names what exists, and a route entry a rate limit at entry
	rateLimitRefsRule,
	entryRateLimitRule,

	// observability: an alert names channels that exist
	channelRule,

	// catalog: a family names models that exist
	familyCurrentRule,
}

// modelNameKinds are the kinds whose objects stand for a model where a settings block names one, one per line: the
// name exists when an object of any of them has it. Each workstream adds its kind under its own slot comment.
var modelNameKinds = []core.Kind{
	core.KindModel,

	// catalog: family
	core.KindFamily,
}

// refProblems returns the names in one project's live objects that point nowhere, by every rule of refRules, sorted
// by text; none when every name resolves.
func refProblems(objs map[objKey]json.RawMessage) []refProblem {
	// Every foundation rule reads the same decoded objects: decode them once for this call.
	key := reflect.ValueOf(objs).UnsafePointer()
	decoding.Store(key, decodeRegistry(objs))
	defer decoding.Delete(key)

	found := map[refProblem]bool{}
	for _, rule := range refRules {
		for _, p := range rule(objs) {
			found[p] = true
		}
	}
	problems := slices.Collect(maps.Keys(found))
	slices.SortFunc(problems, func(a, b refProblem) int {
		return cmp.Or(strings.Compare(a.Text, b.Text), strings.Compare(a.To.String(), b.To.String()))
	})
	return problems
}

// refRegistry is one project's live objects that decode, by kind and name.
type refRegistry struct {
	objs      map[objKey]json.RawMessage
	models    map[string]*core.ModelSpec
	groups    map[string]*core.GroupSpec
	ops       map[string]*core.OperationSpec
	overrides map[string]*core.OverrideSpec
	defaults  core.Settings
	settings  bool // the settings object exists and decodes

	budgets map[string]*core.BudgetSpec // budgets: decoded here once for budgetRefsRule

	rateLimits map[string]*core.RateLimitSpec // rate limits: decoded here once for rateLimitRefsRule

	families map[string]*core.FamilySpec // catalog: decoded here once for vendorOrderRule
}

// decoding holds, while refProblems runs, the registry it decoded for its objects, by the address of their map.
var decoding sync.Map

// registryOf is objs decoded: the registry refProblems decoded for them while it runs, else decoded now.
func registryOf(objs map[objKey]json.RawMessage) *refRegistry {
	if r, ok := decoding.Load(reflect.ValueOf(objs).UnsafePointer()); ok {
		return r.(*refRegistry)
	}
	return decodeRegistry(objs)
}

// decodeRegistry decodes the objects of the foundation's kinds, budgets, rate limits and families; one that does not
// decode is left out.
func decodeRegistry(objs map[objKey]json.RawMessage) *refRegistry {
	r := &refRegistry{objs: objs, models: map[string]*core.ModelSpec{}, groups: map[string]*core.GroupSpec{},
		ops: map[string]*core.OperationSpec{}, overrides: map[string]*core.OverrideSpec{}}
	for k, spec := range objs {
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		switch v := decoded.(type) {
		case *core.ModelSpec:
			r.models[k.Name] = v
		case *core.GroupSpec:
			r.groups[k.Name] = v
		case *core.OperationSpec:
			r.ops[k.Name] = v
		case *core.OverrideSpec:
			r.overrides[k.Name] = v
		case *core.SettingsSpec:
			r.defaults, r.settings = v.Defaults, true
		case *core.BudgetSpec:
			if r.budgets == nil {
				r.budgets = map[string]*core.BudgetSpec{}
			}
			r.budgets[k.Name] = v
		case *core.RateLimitSpec:
			if r.rateLimits == nil {
				r.rateLimits = map[string]*core.RateLimitSpec{}
			}
			r.rateLimits[k.Name] = v
		case *core.FamilySpec:
			if r.families == nil {
				r.families = map[string]*core.FamilySpec{}
			}
			r.families[k.Name] = v
		}
	}
	return r
}

func (r *refRegistry) exists(kind core.Kind, name string) bool {
	_, ok := r.objs[objKey{kind, name}]
	return ok
}

func (r *refRegistry) groupSettings(name string) core.Settings {
	if g := r.groups[name]; g != nil {
		return g.Settings
	}
	return core.Settings{}
}

// eachBlock calls fn with every settings block (the project defaults, a group's, an operation's, each variant's, an
// override's), its object, and the wider levels it inherits from, nearest first.
func (r *refRegistry) eachBlock(fn func(from objKey, s core.Settings, wider []core.Settings)) {
	if r.settings {
		fn(objKey{core.KindSettings, "project"}, r.defaults, nil)
	}
	for name, g := range r.groups {
		fn(objKey{core.KindGroup, name}, g.Settings, []core.Settings{r.defaults})
	}
	for name, op := range r.ops {
		from := objKey{core.KindOperation, name}
		group := r.groupSettings(op.Group)
		fn(from, op.Settings, []core.Settings{group, r.defaults})
		for _, vr := range op.Variants {
			fn(from, vr.Settings, []core.Settings{op.Settings, group, r.defaults})
		}
	}
	for name, ov := range r.overrides {
		var op core.OperationSpec
		if o := r.ops[ov.Operation]; ov.Operation != "" && o != nil {
			op = *o
		}
		group := ov.Group
		if group == "" {
			group = op.Group
		}
		fn(objKey{core.KindOverride, name}, ov.Settings, []core.Settings{op.Settings, r.groupSettings(group), r.defaults})
	}
}

// modelVendorRule: a model's route names vendors that exist.
func modelVendorRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	for name, m := range r.models {
		for _, tier := range m.Route {
			for _, rv := range tier.Vendors {
				if !r.exists(core.KindVendor, rv.Vendor) {
					out = append(out, refProblem{objKey{core.KindModel, name}, objKey{core.KindVendor, rv.Vendor},
						fmt.Sprintf("model %s routes to vendor %s, which does not exist", name, rv.Vendor)})
				}
			}
		}
	}
	return out
}

// settingsModelRule: a settings block names a model that exists, as an object of a kind of modelNameKinds. A name
// no kind holds is one problem per kind, all with one text, so deleting the object of any of them while a block
// names it is refused as still used.
func settingsModelRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	r.eachBlock(func(from objKey, s core.Settings, _ []core.Settings) {
		if s.Model == "" || slices.ContainsFunc(modelNameKinds, func(k core.Kind) bool { return r.exists(k, s.Model) }) {
			return
		}
		for _, kind := range modelNameKinds {
			out = append(out, refProblem{from, objKey{kind, s.Model}, fmt.Sprintf("%s names model %s, which does not exist", from, s.Model)})
		}
	})
	return out
}

// vendorOrderRule: a settings block orders only vendors of the route of the nearest model set, from the block
// outwards. checkVendors refuses it on the object written; this catches an object the write leaves alone, such as
// an operation whose model loses a vendor. As in checkVendors, a block of an operation in group unsorted, or of an
// override that names one, is not checked when its nearest model is the group's or the project defaults': a call
// that names a model runs its own. A family name stands for the family's current model, as in checkVendors, so a
// family that moves to a model without the vendor is refused too.
func vendorOrderRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	r.eachBlock(func(from objKey, s core.Settings, wider []core.Settings) {
		if len(s.Vendors) == 0 {
			return
		}
		levels := append([]core.Settings{s}, wider...)
		model, at := "", len(levels)
		for j, level := range levels {
			if level.Model != "" {
				model, at = level.Model, j
				break
			}
		}
		// The group and the project defaults are always the last two levels of an operation's or an override's block.
		if r.unsorted(from) && at >= len(levels)-2 {
			return
		}
		to, label, m := model, model, r.models[model]
		if m == nil {
			to, label, m = r.familyModel(model) // catalog: a family name
		}
		if m != nil {
			if _, err := core.EffectiveRoute(label, m.Route, s.Vendors); err != nil {
				out = append(out, refProblem{from, objKey{core.KindModel, to}, fmt.Sprintf("%s: %v", from, err)})
			}
		}
	})
	return out
}

// unsorted reports whether from is an operation in group unsorted, or an override that names one.
func (r *refRegistry) unsorted(from objKey) bool {
	name := from.Name
	switch from.Kind {
	case core.KindOperation:
	case core.KindOverride:
		ov := r.overrides[from.Name]
		if ov == nil {
			return false
		}
		name = ov.Operation
	default:
		return false
	}
	op := r.ops[name]
	return op != nil && op.Group == core.UnsortedGroup
}

// operationGroupRule: an operation is in a group that exists, except unsorted.
func operationGroupRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	for name, op := range r.ops {
		from := objKey{core.KindOperation, name}
		if op.Group != core.UnsortedGroup && !r.exists(core.KindGroup, op.Group) {
			out = append(out, refProblem{from, objKey{core.KindGroup, op.Group},
				fmt.Sprintf("%s is in group %s, which does not exist", from, op.Group)})
		}
	}
	return out
}

// overrideTargetRule: an override names an operation or a group that exists, except unsorted.
func overrideTargetRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	for name, ov := range r.overrides {
		from := objKey{core.KindOverride, name}
		if ov.Operation != "" && !r.exists(core.KindOperation, ov.Operation) {
			out = append(out, refProblem{from, objKey{core.KindOperation, ov.Operation},
				fmt.Sprintf("%s names operation %s, which does not exist", from, ov.Operation)})
		}
		if ov.Group != "" && ov.Group != core.UnsortedGroup && !r.exists(core.KindGroup, ov.Group) {
			out = append(out, refProblem{from, objKey{core.KindGroup, ov.Group},
				fmt.Sprintf("%s names group %s, which does not exist", from, ov.Group)})
		}
	}
	return out
}

// checkRefs refuses a write that leaves a name pointing nowhere. For each project in puts it reads every live
// object in tx (the write holds the project's lock), applies the puts in memory, and compares the problems of the
// registry before and after: only a problem the write adds refuses it, so one already there never blocks an
// unrelated write. A new problem that points at an object the write deletes is ErrConflict, naming what still
// uses each deleted object; any other is ErrInvalid, the names that point nowhere under one "this change names objects
// that do not exist" and each vendor order a route does not hold on its own. puts holds only the puts that change
// something.
func (s *PG) checkRefs(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	var projects []string
	for _, p := range puts {
		if !slices.Contains(projects, p.Project) {
			projects = append(projects, p.Project)
		}
	}
	for _, project := range projects {
		before, err := liveObjects(ctx, tx, project)
		if err != nil {
			return err
		}
		after := maps.Clone(before)
		deleted := map[objKey]bool{}
		for _, p := range puts {
			if p.Project != project {
				continue
			}
			k := objKey{p.Kind, p.Name}
			if p.Delete {
				delete(after, k)
				deleted[k] = true
			} else {
				after[k] = p.Spec
			}
		}

		// A problem the batch did not make is known: one of before, or one of before carried over a rename, its ends
		// under their new names. A problem the new name itself makes, such as another model's alias, is not.
		known := map[string]bool{}
		was := refProblems(before)
		for _, p := range was {
			known[p.Text] = true
		}
		if slices.ContainsFunc(puts, func(p core.PutObject) bool { return p.RenameFrom != "" }) {
			moved := func(k objKey) objKey {
				for _, p := range puts {
					if p.RenameFrom != "" && p.Project == project && p.Kind == k.Kind && p.RenameFrom == k.Name {
						return objKey{p.Kind, p.Name}
					}
				}
				return k
			}
			carried := map[[2]objKey]bool{}
			for _, p := range was {
				carried[[2]objKey{moved(p.From), moved(p.To)}] = true
			}
			for _, p := range refProblems(movedBefore(before, puts)) {
				if carried[[2]objKey{p.From, p.To}] {
					known[p.Text] = true
				}
			}
		}
		var missing, order []string
		users := map[objKey][]string{}
		for _, p := range refProblems(after) {
			_, exists := after[p.To]
			switch {
			case known[p.Text]:
			case deleted[p.To]:
				users[p.To] = append(users[p.To], p.From.String())
			case exists:
				order = append(order, p.Text) // a vendor order: the model exists, its route lacks the vendor
			default:
				missing = append(missing, p.Text)
			}
		}
		if len(users) > 0 {
			used := make([]string, 0, len(users))
			for to, from := range users {
				slices.Sort(from)
				used = append(used, fmt.Sprintf("%s is still used by %s", to, strings.Join(slices.Compact(from), ", ")))
			}
			slices.Sort(used)
			return core.Errorf(core.ErrConflict, "%s", strings.Join(used, "; "))
		}
		// A name that may be of several kinds is one problem per kind, all with one text.
		missing = slices.Compact(missing)
		var msgs []string
		if len(missing) > 0 {
			msgs = append(msgs, "this change names objects that do not exist: "+strings.Join(missing, "; "))
		}
		if msgs = append(msgs, order...); len(msgs) > 0 {
			return core.Errorf(core.ErrInvalid, "%s", strings.Join(msgs, "; "))
		}
	}
	return nil
}

// querier runs a read: the pool, or the transaction of a write.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// liveObjects reads the live objects of one project on q: the pool, or the transaction of a write. The specs are
// raw JSON, so an object this binary cannot decode is still there.
func liveObjects(ctx context.Context, q querier, project string) (map[objKey]json.RawMessage, error) {
	rows, _ := q.Query(ctx, `SELECT kind, name, spec FROM registry_objects WHERE project = $1 AND NOT deleted`, project)
	objs := map[objKey]json.RawMessage{}
	var kind, name string
	var spec []byte
	if _, err := pgx.ForEachRow(rows, []any{&kind, &name, &spec}, func() error {
		objs[objKey{core.Kind(kind), name}] = slices.Clone(spec)
		return nil
	}); err != nil {
		return nil, err
	}
	return objs, nil
}
