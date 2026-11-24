// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// kindPrompt is the kind a prompt binding points at. No prompt is ever stored yet.
const kindPrompt core.Kind = "prompt"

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

// refProblems returns the names in one project's live objects that point nowhere, sorted by text; none when every
// name resolves. An object that does not decode names nothing, but it still exists for the objects that name it.
//
// The rules: a model's route names a vendor; a settings block (the project defaults, a group's, an operation's, each
// variant's, an override's) names a model, binds a prompt, and orders the vendors of the nearest model set, from the
// block outwards; an operation is in a group, except unsorted; an override names an operation or a group, except
// unsorted.
func refProblems(objs map[objKey]json.RawMessage) []refProblem {
	exists := func(kind core.Kind, name string) bool {
		_, ok := objs[objKey{kind, name}]
		return ok
	}
	var (
		models    = map[string]*core.ModelSpec{}
		groups    = map[string]*core.GroupSpec{}
		ops       = map[string]*core.OperationSpec{}
		overrides = map[string]*core.OverrideSpec{}
		defaults  core.Settings
		settings  bool
	)
	for k, spec := range objs {
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		switch v := decoded.(type) {
		case *core.ModelSpec:
			models[k.Name] = v
		case *core.GroupSpec:
			groups[k.Name] = v
		case *core.OperationSpec:
			ops[k.Name] = v
		case *core.OverrideSpec:
			overrides[k.Name] = v
		case *core.SettingsSpec:
			defaults, settings = v.Defaults, true
		}
	}

	found := map[string]refProblem{}
	add := func(from, to objKey, format string, args ...any) {
		text := fmt.Sprintf(format, args...)
		found[text] = refProblem{From: from, To: to, Text: text}
	}
	for name, m := range models {
		for _, tier := range m.Route {
			for _, rv := range tier.Vendors {
				if !exists(core.KindVendor, rv.Vendor) {
					add(objKey{core.KindModel, name}, objKey{core.KindVendor, rv.Vendor},
						"model %s routes to vendor %s, which does not exist", name, rv.Vendor)
				}
			}
		}
	}
	// block checks one settings block of from, with the wider levels it inherits from, nearest first.
	block := func(from objKey, s core.Settings, wider ...core.Settings) {
		if s.Model != "" && !exists(core.KindModel, s.Model) {
			add(from, objKey{core.KindModel, s.Model}, "%s names model %s, which does not exist", from, s.Model)
		}
		if s.Prompt != nil {
			// Calls refuse a prompt binding while bobr has no prompt store, so a write refuses it too. The prompts
			// workstream replaces this rule with a check that the prompt exists.
			add(from, objKey{kindPrompt, s.Prompt.Name}, "%s binds prompt %s, and this server has no prompt store", from, s.Prompt.Name)
		}
		if len(s.Vendors) == 0 {
			return
		}
		// The vendor order, against the route of the nearest model set. checkVendors refuses it on the object
		// written; this catches an object the write leaves alone, such as an operation whose model loses a vendor.
		model := ""
		for _, level := range append([]core.Settings{s}, wider...) {
			if model = level.Model; model != "" {
				break
			}
		}
		if m := models[model]; m != nil {
			if _, err := core.EffectiveRoute(model, m.Route, s.Vendors); err != nil {
				add(from, objKey{core.KindModel, model}, "%s: %v", from, err)
			}
		}
	}
	groupSettings := func(name string) core.Settings {
		if g := groups[name]; g != nil {
			return g.Settings
		}
		return core.Settings{}
	}
	if settings {
		block(objKey{core.KindSettings, "project"}, defaults)
	}
	for name, g := range groups {
		block(objKey{core.KindGroup, name}, g.Settings, defaults)
	}
	for name, op := range ops {
		from := objKey{core.KindOperation, name}
		if op.Group != core.UnsortedGroup && !exists(core.KindGroup, op.Group) {
			add(from, objKey{core.KindGroup, op.Group}, "%s is in group %s, which does not exist", from, op.Group)
		}
		group := groupSettings(op.Group)
		block(from, op.Settings, group, defaults)
		for _, vr := range op.Variants {
			block(from, vr.Settings, op.Settings, group, defaults)
		}
	}
	for name, ov := range overrides {
		from := objKey{core.KindOverride, name}
		var op core.OperationSpec
		if ov.Operation != "" {
			if o := ops[ov.Operation]; o != nil {
				op = *o
			} else if !exists(core.KindOperation, ov.Operation) {
				add(from, objKey{core.KindOperation, ov.Operation}, "%s names operation %s, which does not exist", from, ov.Operation)
			}
		}
		if ov.Group != "" && ov.Group != core.UnsortedGroup && !exists(core.KindGroup, ov.Group) {
			add(from, objKey{core.KindGroup, ov.Group}, "%s names group %s, which does not exist", from, ov.Group)
		}
		group := ov.Group
		if group == "" {
			group = op.Group
		}
		block(from, ov.Settings, op.Settings, groupSettings(group), defaults)
	}

	problems := slices.Collect(maps.Values(found))
	slices.SortFunc(problems, func(a, b refProblem) int { return strings.Compare(a.Text, b.Text) })
	return problems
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
		rows, _ := tx.Query(ctx, `SELECT kind, name, spec FROM registry_objects WHERE project = $1 AND NOT deleted`, project)
		before := map[objKey]json.RawMessage{}
		var kind, name string
		var spec []byte
		if _, err := pgx.ForEachRow(rows, []any{&kind, &name, &spec}, func() error {
			before[objKey{core.Kind(kind), name}] = slices.Clone(spec)
			return nil
		}); err != nil {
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

		known := map[string]bool{}
		for _, p := range refProblems(before) {
			known[p.Text] = true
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
