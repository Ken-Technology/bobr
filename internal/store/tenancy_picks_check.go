// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// pickList is one allow-list a write sets: where it is, and the call type its models must serve, "" when the type
// is not known when the list is written.
type pickList struct {
	at     string // "<kind> <name>: <field>", such as "operation support.reply: settings.picks"
	policy *core.PickPolicy
	typ    core.OperationType
}

// checkPickList refuses a registry write that leaves an allow-list (Settings.Picks) naming a model that does not
// exist or does not serve the operation, or over core.MaxPickModels. after is the project's live objects with
// the write; changed are its puts. Only the lists the puts set are checked, so a list an unrelated change left
// stale never blocks a write; the call checks the list again. A delete of a model a live list still names is
// refused, so a write never leaves a list stale and blocking the next edit of the object that holds it.
//
// A list over the cap, or a deleted model still listed, is ErrConflict; a model that is not a valid name, is listed
// twice, is not registered or does not serve the list's call type is ErrInvalid. Every problem of the write comes
// back in one error, joined with "; ", the conflicts first.
func checkPickList(after map[objKey]json.RawMessage, changed []core.PutObject) error {
	var conflicts, problems, gone []string
	for _, p := range changed {
		if p.Delete {
			if p.Kind == core.KindModel {
				gone = append(gone, p.Name)
			}
			continue
		}
		for _, l := range pickLists(after, p) {
			if n := len(l.policy.Models); n > core.MaxPickModels {
				// The list's own entries are not checked: one error stays short however long the list is.
				conflicts = append(conflicts, fmt.Sprintf("%s: at most %d models, got %d", l.at, core.MaxPickModels, n))
				continue
			}
			problems = append(problems, pickListProblems(after, l)...)
		}
	}
	conflicts = append(conflicts, stillListed(after, gone)...)
	switch {
	case len(conflicts) > 0:
		return core.Errorf(core.ErrConflict, "%s", strings.Join(append(conflicts, problems...), "; "))
	case len(problems) > 0:
		return core.Errorf(core.ErrInvalid, "%s", strings.Join(problems, "; "))
	}
	return nil
}

// stillListed answers, for each model in gone (the models a write deletes), the live lists in after that still name
// it, as "model alt-1 is still listed in <list>, <list>", lists sorted; none when no list names one.
func stillListed(after map[objKey]json.RawMessage, gone []string) []string {
	if len(gone) == 0 {
		return nil
	}
	users := map[string][]string{}
	for k, raw := range after {
		for _, l := range pickLists(after, core.PutObject{Kind: k.Kind, Name: k.Name, Spec: raw}) {
			for _, m := range l.policy.Models {
				if slices.Contains(gone, m.Model) && !slices.Contains(users[m.Model], l.at) {
					users[m.Model] = append(users[m.Model], l.at)
				}
			}
		}
	}
	var out []string
	for _, model := range gone {
		if at := users[model]; len(at) > 0 {
			slices.Sort(at)
			out = append(out, fmt.Sprintf("model %s is still listed in %s", model, strings.Join(at, ", ")))
		}
	}
	return out
}

// pickLists answers the allow-lists one put sets, with the call type each must serve: the operation's type for its
// own list and its variants', and for an override on an operation in after; none for the project's defaults, a
// group, or an override on a group. A spec that does not decode sets none: the write's own check refuses it.
func pickLists(after map[objKey]json.RawMessage, p core.PutObject) []pickList {
	switch p.Kind {
	case core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride:
	default:
		return nil
	}
	decoded, err := core.DecodeSpec(p.Kind, p.Spec)
	if err != nil {
		return nil
	}
	var lists []pickList
	add := func(field string, s core.Settings, typ core.OperationType) {
		if s.Picks != nil {
			lists = append(lists, pickList{at: fmt.Sprintf("%s %s: %s", p.Kind, p.Name, field), policy: s.Picks, typ: typ})
		}
	}
	switch spec := decoded.(type) {
	case *core.SettingsSpec:
		add("defaults.picks", spec.Defaults, "")
	case *core.GroupSpec:
		add("settings.picks", spec.Settings, "")
	case *core.OperationSpec:
		typ := pickCallType(spec.Type)
		add("settings.picks", spec.Settings, typ)
		for _, v := range spec.Variants {
			add("variants["+v.Name+"].settings.picks", v.Settings, typ)
		}
	case *core.OverrideSpec:
		var typ core.OperationType
		if raw, ok := after[objKey{core.KindOperation, spec.Operation}]; ok {
			var op struct {
				Type core.OperationType `json:"type"`
			}
			if json.Unmarshal(raw, &op) == nil {
				typ = pickCallType(op.Type)
			}
		}
		add("settings.picks", spec.Settings, typ)
	}
	return lists
}

// pickCallType is an operation's call type: chat when it names none, "" (not known) when it names one bobr does not.
func pickCallType(t core.OperationType) core.OperationType {
	switch {
	case t == "":
		return core.TypeChat
	case core.KnownType(t):
		return t
	}
	return ""
}

// pickListProblems answers what is wrong with one list's models, in list order: a name that is not valid, a model
// listed twice (once), one with no model object in after, one whose types lack the list's call type.
func pickListProblems(after map[objKey]json.RawMessage, l pickList) []string {
	var out []string
	seen := map[string]int{}
	for _, m := range l.policy.Models {
		name := m.Model
		if !core.ValidName(name) {
			if len(name) > 64 {
				name = name[:64] // the %q below keeps a cut rune visible, never invalid text
			}
			out = append(out, fmt.Sprintf("%s: %q is not a valid model name", l.at, name))
			continue
		}
		if seen[name]++; seen[name] > 1 {
			if seen[name] == 2 {
				out = append(out, fmt.Sprintf("%s: model %s is listed twice", l.at, name))
			}
			continue
		}
		raw, ok := after[objKey{core.KindModel, name}]
		if !ok {
			out = append(out, fmt.Sprintf("%s: model %s is not registered", l.at, name))
			continue
		}
		if l.typ == "" {
			continue
		}
		var model struct {
			Types []core.OperationType `json:"types"`
		}
		if json.Unmarshal(raw, &model) == nil && !slices.Contains(model.Types, l.typ) {
			out = append(out, fmt.Sprintf("%s: model %s does not serve %s calls", l.at, name, l.typ))
		}
	}
	return out
}
