// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package refs finds where a registry name is used: every field of a live object that names it, with the JSON
// pointer of that field, so a caller can list the uses or rewrite them. It reads the same fields the store's
// reference rules check (internal/store refRules and the pick lists), and a store test holds it to them.
package refs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Objects is one project's live objects: raw specs by kind and name.
type Objects map[core.Kind]map[string]json.RawMessage

// kindDataset is the kind Find takes for an eval dataset, which is no registry object: a suite names it.
const kindDataset core.Kind = "dataset"

// Load reads every live object of project, of every kind of core.AllKinds.
func Load(ctx context.Context, st core.Store, project string) (Objects, error) {
	objs := Objects{}
	for _, kind := range core.AllKinds {
		list, err := st.ListObjects(ctx, project, kind)
		if err != nil {
			return nil, err
		}
		for _, o := range list {
			if objs[kind] == nil {
				objs[kind] = map[string]json.RawMessage{}
			}
			objs[kind][o.Name] = o.Spec
		}
	}
	return objs, nil
}

// Index is objs with each spec decoded at most once, for a caller that looks up many names in one set of objects,
// such as the inbox on one page of items. It is not safe for concurrent use.
type Index struct {
	objs    Objects
	decoded map[core.Kind]map[string]any // the specs decoded so far, by kind; nil for one that does not decode
	follow  map[string][]string          // the operations that take each default model, by holder; built once
}

// NewIndex wraps objs; nothing is decoded until a Find needs it.
func NewIndex(objs Objects) *Index {
	return &Index{objs: objs, decoded: map[core.Kind]map[string]any{}}
}

// Find lists every field of objs that names the object kind/name, sorted by id. A model-name field may hold a model
// or a family, so it counts for both kinds. Kind "dataset" lists the suites that run on a dataset. An object that
// does not decode names nothing. Find reads every field whatever its object's state, so a stopped experiment still
// names its operation; none when nothing names the object.
func Find(objs Objects, kind core.Kind, name string) []core.Reference {
	return NewIndex(objs).Find(kind, name)
}

// Find is the package's Find on the index's objects, decoding each spec once across every call.
func (x *Index) Find(kind core.Kind, name string) []core.Reference {
	f := &finder{Index: x, kind: kind, name: name}
	f.blocks()
	f.models()
	f.operations()
	f.overrides()
	f.budgets()
	f.rateLimits()
	f.families()
	f.evals()
	f.experiments()
	f.alerts()
	slices.SortFunc(f.out, func(a, b core.Reference) int { return cmp.Compare(a.ID, b.ID) })
	return f.out
}

// finder is one Find: the target, on a shared index.
type finder struct {
	*Index
	kind core.Kind
	name string
	out  []core.Reference
}

func (f *finder) add(r core.Reference) {
	r.ID = core.ReferenceID(r.Kind, r.Name, r.Path)
	f.out = append(f.out, r)
}

// is reports whether value names the target as an object of kind.
func (f *finder) is(kind core.Kind, value string) bool { return f.kind == kind && value == f.name }

// modelName reports whether a model-name field's value names the target: a model or a family of that name.
func (f *finder) modelName(value string) bool {
	return value == f.name && (f.kind == core.KindModel || f.kind == core.KindFamily)
}

// each calls fn with every object of kind that decodes to a *T, in name order. Each spec is decoded once per Index.
func each[T any](f *finder, kind core.Kind, fn func(name string, spec *T)) {
	cache := f.decoded[kind]
	if cache == nil {
		cache = map[string]any{}
		for name, raw := range f.objs[kind] {
			v, err := core.DecodeSpec(kind, raw)
			if err != nil {
				v = nil
			}
			cache[name] = v
		}
		f.decoded[kind] = cache
	}
	for _, name := range slices.Sorted(maps.Keys(cache)) {
		if spec, ok := cache[name].(*T); ok {
			fn(name, spec)
		}
	}
}

// blocks lists the fields of every settings block: the project defaults, each group's, each operation's and each of
// its variants', each override's; and the settings object's admin_only names.
func (f *finder) blocks() {
	each(f, core.KindSettings, func(name string, s *core.SettingsSpec) {
		f.block(core.KindSettings, name, "/defaults", "default ", s.Defaults)
		for i, v := range s.AdminOnly {
			if f.is(core.KindOperation, v) || f.is(core.KindGroup, v) {
				f.add(core.Reference{Kind: core.KindSettings, Name: name, Path: fmt.Sprintf("/admin_only/%d", i), Field: "admin only", Role: "admin_only"})
			}
		}
	})
	each(f, core.KindGroup, func(name string, g *core.GroupSpec) { f.block(core.KindGroup, name, "/settings", "", g.Settings) })
	each(f, core.KindOperation, func(name string, op *core.OperationSpec) {
		f.block(core.KindOperation, name, "/settings", "", op.Settings)
		for i, v := range op.Variants {
			f.block(core.KindOperation, name, fmt.Sprintf("/variants/%d/settings", i), "variant "+v.Name+" ", v.Settings)
		}
	})
	each(f, core.KindOverride, func(name string, ov *core.OverrideSpec) {
		f.block(core.KindOverride, name, "/settings", "", ov.Settings)
	})
}

// block lists the fields of one settings block at pointer base; words go before each field's words.
func (f *finder) block(kind core.Kind, name, base, words string, s core.Settings) {
	if f.modelName(s.Model) {
		f.add(core.Reference{Kind: kind, Name: name, Path: base + "/model", Field: words + "model", Role: "model",
			Follows: f.follows(kind, name, base)})
	}
	for i, v := range s.Vendors {
		if f.is(core.KindVendor, v) {
			f.add(core.Reference{Kind: kind, Name: name, Path: fmt.Sprintf("%s/vendors/%d", base, i), Field: words + "vendor order", Role: "vendor_order"})
		}
	}
	if p := s.Prompt; p != nil && p.Name == f.name {
		switch {
		case f.kind == core.KindPrompt:
			f.add(core.Reference{Kind: kind, Name: name, Path: base + "/prompt/name", Field: words + "prompt", Role: "prompt_binding"})
		case f.kind == core.KindPromptLabels && p.Label != "" && p.Label != core.LatestLabel:
			f.add(core.Reference{Kind: kind, Name: name, Path: base + "/prompt/label", Field: words + "prompt label", Role: "prompt_binding"})
		}
	}
	if s.Picks != nil {
		for i, m := range s.Picks.Models {
			if f.modelName(m.Model) {
				f.add(core.Reference{Kind: kind, Name: name, Path: fmt.Sprintf("%s/picks/models/%d/model", base, i), Field: words + "picks", Role: "pick"})
			}
		}
	}
}

// follows lists the operations that take their model from a default: for the project defaults, each operation that
// sets no model of its own and whose group sets none (or does not exist); for a group, each of its operations that
// sets none. Nil for any other block.
func (f *finder) follows(kind core.Kind, name, base string) []string {
	var holder string
	switch {
	case kind == core.KindSettings && base == "/defaults":
		holder = "settings"
	case kind == core.KindGroup && base == "/settings":
		holder = "group/" + name
	default:
		return nil
	}
	if f.follow == nil {
		f.follow = map[string][]string{}
		groupModel := map[string]string{}
		each(f, core.KindGroup, func(g string, spec *core.GroupSpec) { groupModel[g] = spec.Settings.Model })
		each(f, core.KindOperation, func(op string, spec *core.OperationSpec) {
			if spec.Settings.Model != "" {
				return
			}
			if _, ok := groupModel[spec.Group]; ok {
				f.follow["group/"+spec.Group] = append(f.follow["group/"+spec.Group], "operation/"+op)
			}
			if groupModel[spec.Group] == "" {
				f.follow["settings"] = append(f.follow["settings"], "operation/"+op)
			}
		})
	}
	return slices.Clone(f.follow[holder])
}

// models lists the vendors and the rate limits at entry each model's route names.
func (f *finder) models() {
	each(f, core.KindModel, func(name string, m *core.ModelSpec) {
		for i, tier := range m.Route {
			for j, rv := range tier.Vendors {
				at := fmt.Sprintf("/route/%d/vendors/%d", i, j)
				if f.is(core.KindVendor, rv.Vendor) {
					f.add(core.Reference{Kind: core.KindModel, Name: name, Path: at + "/vendor", Field: fmt.Sprintf("route tier %d", i+1), Role: "route"})
				}
				if f.is(core.KindRateLimit, rv.RateLimit) {
					f.add(core.Reference{Kind: core.KindModel, Name: name, Path: at + "/rate_limit",
						Field: fmt.Sprintf("rate limit at %s, tier %d", rv.Vendor, i+1), Role: "route_rate_limit"})
				}
			}
		}
	})
}

// operations lists each operation's group and budget_model.
func (f *finder) operations() {
	each(f, core.KindOperation, func(name string, op *core.OperationSpec) {
		if f.is(core.KindGroup, op.Group) {
			f.add(core.Reference{Kind: core.KindOperation, Name: name, Path: "/group", Field: "group", Role: "group"})
		}
		if f.modelName(op.BudgetModel) {
			f.add(core.Reference{Kind: core.KindOperation, Name: name, Path: "/budget_model", Field: "budget model", Role: "budget_model"})
		}
	})
}

// overrides lists the operation or group each override applies to.
func (f *finder) overrides() {
	each(f, core.KindOverride, func(name string, ov *core.OverrideSpec) {
		if f.is(core.KindOperation, ov.Operation) {
			f.add(core.Reference{Kind: core.KindOverride, Name: name, Path: "/operation", Field: "operation", Role: "override_operation"})
		}
		if f.is(core.KindGroup, ov.Group) {
			f.add(core.Reference{Kind: core.KindOverride, Name: name, Path: "/group", Field: "group", Role: "override_group"})
		}
	})
}

// scope lists the values of one match or exclude scope at pointer at that name the target.
func (f *finder) scope(kind core.Kind, name, at, words, role string, vendors, models, groups, ops []string) {
	for _, d := range []struct {
		key, words string
		values     []string
		names      func(string) bool
	}{
		{"vendor", "vendors", vendors, func(v string) bool { return f.is(core.KindVendor, v) }},
		{"model", "models", models, f.modelName},
		{"group", "groups", groups, func(v string) bool { return f.is(core.KindGroup, v) }},
		{"operation", "operations", ops, func(v string) bool { return f.is(core.KindOperation, v) }},
	} {
		for i, v := range d.values {
			if d.names(v) {
				f.add(core.Reference{Kind: kind, Name: name, Path: fmt.Sprintf("%s/%s/%d", at, d.key, i), Field: words + " " + d.words, Role: role})
			}
		}
	}
}

// budgets lists each budget's match and exclude scopes, switch_to and exempt models.
func (f *finder) budgets() {
	each(f, core.KindBudget, func(name string, b *core.BudgetSpec) {
		f.scope(core.KindBudget, name, "/match", "match", "budget_match", b.Match.Vendor, b.Match.Model, b.Match.Group, b.Match.Operation)
		f.scope(core.KindBudget, name, "/exclude", "exclude", "budget_exclude", b.Exclude.Vendor, b.Exclude.Model, b.Exclude.Group, b.Exclude.Operation)
		if f.modelName(b.SwitchTo) {
			f.add(core.Reference{Kind: core.KindBudget, Name: name, Path: "/switch_to", Field: "switch to", Role: "budget_switch_to"})
		}
		for i, e := range b.Exempt {
			for j, m := range e.Models {
				if f.modelName(m) {
					f.add(core.Reference{Kind: core.KindBudget, Name: name, Path: fmt.Sprintf("/exempt/%d/models/%d", i, j), Field: "exempt models", Role: "budget_exempt"})
				}
			}
		}
	})
}

// rateLimits lists each rate limit's match and exclude scopes; a rate limit has no vendor scope.
func (f *finder) rateLimits() {
	each(f, core.KindRateLimit, func(name string, rl *core.RateLimitSpec) {
		f.scope(core.KindRateLimit, name, "/match", "match", "rate_limit_match", nil, rl.Match.Model, rl.Match.Group, rl.Match.Operation)
		f.scope(core.KindRateLimit, name, "/exclude", "exclude", "rate_limit_exclude", nil, rl.Exclude.Model, rl.Exclude.Group, rl.Exclude.Operation)
	})
}

// families lists the model each family runs now. A family's current is a model, never another family.
func (f *finder) families() {
	each(f, core.KindFamily, func(name string, fam *core.FamilySpec) {
		if f.is(core.KindModel, fam.Current) {
			f.add(core.Reference{Kind: core.KindFamily, Name: name, Path: "/current", Field: "current model", Role: "family_current"})
		}
	})
}

// evals lists each judge's rubric and models, and each suite's operation, dataset and scorer judges.
func (f *finder) evals() {
	each(f, core.KindJudge, func(name string, j *core.JudgeSpec) {
		if f.is(core.KindRubric, j.Rubric) {
			f.add(core.Reference{Kind: core.KindJudge, Name: name, Path: "/rubric", Field: "rubric", Role: "judge_rubric"})
		}
		if f.modelName(j.Model) {
			f.add(core.Reference{Kind: core.KindJudge, Name: name, Path: "/model", Field: "judge model", Role: "judge_model"})
		}
		for i, m := range j.Panel {
			if f.modelName(m) {
				f.add(core.Reference{Kind: core.KindJudge, Name: name, Path: fmt.Sprintf("/panel/%d", i), Field: "panel", Role: "judge_model"})
			}
		}
	})
	each(f, core.KindSuite, func(name string, s *core.SuiteSpec) {
		if f.is(core.KindOperation, s.Operation) {
			f.add(core.Reference{Kind: core.KindSuite, Name: name, Path: "/operation", Field: "operation", Role: "suite_operation"})
		}
		if f.is(kindDataset, s.Dataset) {
			f.add(core.Reference{Kind: core.KindSuite, Name: name, Path: "/dataset", Field: "dataset", Role: "suite_dataset"})
		}
		for i, sc := range s.Scorers {
			if f.is(core.KindJudge, sc.Judge) {
				f.add(core.Reference{Kind: core.KindSuite, Name: name, Path: fmt.Sprintf("/scorers/%d/judge", i),
					Field: "scorer " + sc.Name + " judge", Role: "suite_judge"})
			}
		}
	})
}

// experiments lists the operation each experiment runs on, in any state.
func (f *finder) experiments() {
	each(f, core.KindExperiment, func(name string, e *core.ExperimentSpec) {
		if f.is(core.KindOperation, e.Operation) {
			f.add(core.Reference{Kind: core.KindExperiment, Name: name, Path: "/operation", Field: "operation", Role: "experiment_operation"})
		}
	})
}

// alerts lists each alert's notify channels as uses of the settings object, which holds the channels.
func (f *finder) alerts() {
	if !f.is(core.KindSettings, "project") {
		return
	}
	each(f, core.KindAlert, func(name string, a *core.AlertSpec) {
		for i, ch := range a.Notify {
			f.add(core.Reference{Kind: core.KindAlert, Name: name, Path: fmt.Sprintf("/notify/%d", i), Field: "notify channel " + ch, Role: "alert_channel"})
		}
	})
}
