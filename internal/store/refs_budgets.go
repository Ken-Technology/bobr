// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budgets: the budget cap and the names a budget or an operation's budget_model points at.

var maxBudgets = core.MaxBudgetsPerProject // a var so a test can lower it

// checkBudgetCap refuses a write that leaves a project with more than maxBudgets live budgets.
// It reads the live budget names of each project in puts, applies the puts in memory, and
// refuses only when the count rises above the cap. First it refuses an exempt entry that has
// passed (checkExemptUntil), then refuses a quota name out of a quota's shape (checkQuotaShape), then
// deletes the budget_defs rows the puts leave stale (resetBudgetDefs).
func (s *PG) checkBudgetCap(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	var projects []string
	for _, p := range puts {
		if p.Kind == core.KindBudget && !slices.Contains(projects, p.Project) {
			projects = append(projects, p.Project)
		}
	}
	if len(projects) == 0 {
		return nil
	}
	if err := s.checkExemptUntil(ctx, tx, puts, time.Now()); err != nil {
		return err
	}
	if err := checkQuotaShape(ctx, tx, puts); err != nil {
		return err
	}
	if err := resetBudgetDefs(ctx, tx, puts); err != nil {
		return err
	}
	for _, project := range projects {
		rows, _ := tx.Query(ctx, `SELECT name FROM registry_objects WHERE project = $1 AND kind = $2 AND NOT deleted`,
			project, string(core.KindBudget))
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		live := map[string]bool{}
		for _, n := range names {
			live[n] = true
		}
		before := len(live)
		for _, p := range puts {
			if p.Project != project || p.Kind != core.KindBudget {
				continue
			}
			if p.Delete {
				delete(live, p.Name)
			} else {
				live[p.Name] = true
			}
		}
		if n := len(live); n > maxBudgets && n > before {
			return core.Errorf(core.ErrInvalid, "project %s would have %d budgets; a project may have at most %d", project, n, maxBudgets)
		}
	}
	return nil
}

// budgetRefsRule: a budget names vendors, models, groups and operations that exist, and its
// switch_to, the models of each exempt entry (live or expired) and every operation's budget_model
// name models that exist. Group unsorted always exists. Tenant, payer and notify values are not
// objects and are not checked.
func budgetRefsRule(objs map[objKey]json.RawMessage) []refProblem {
	// The budgets that decode, decoded once with the other kinds; one that does not decode is left out, since the
	// object's own check refuses it.
	reg := registryOf(objs)
	budgets := slices.Sorted(maps.Keys(reg.budgets))
	var ops []string
	for k := range objs {
		if k.Kind == core.KindOperation {
			ops = append(ops, k.Name)
		}
	}
	slices.Sort(ops)

	var out []refProblem
	has := func(k objKey) bool { _, ok := objs[k]; return ok }
	// model reports a model name no kind of modelNameKinds holds: one problem per kind, all with one text, as
	// settingsModelRule does, so deleting the object of any of them while it is named is refused as still used.
	model := func(from objKey, name, text string) {
		if slices.ContainsFunc(modelNameKinds, func(k core.Kind) bool { return has(objKey{k, name}) }) {
			return
		}
		for _, kind := range modelNameKinds {
			out = append(out, refProblem{from, objKey{kind, name}, text})
		}
	}
	for _, name := range budgets {
		from := objKey{core.KindBudget, name}
		spec := reg.budgets[name]
		missing := func(kind core.Kind, value string) string {
			return fmt.Sprintf("budget %s names %s %s, which does not exist", name, kind, value)
		}
		for _, scope := range []core.BudgetScope{spec.Match, spec.Exclude} {
			for _, v := range sortedValues(scope.Vendor) {
				if to := (objKey{core.KindVendor, v}); !has(to) {
					out = append(out, refProblem{from, to, missing(core.KindVendor, v)})
				}
			}
			for _, v := range sortedValues(scope.Model) {
				model(from, v, missing(core.KindModel, v))
			}
			for _, v := range sortedValues(scope.Group) {
				if to := (objKey{core.KindGroup, v}); v != core.UnsortedGroup && !has(to) {
					out = append(out, refProblem{from, to, missing(core.KindGroup, v)})
				}
			}
			for _, v := range sortedValues(scope.Operation) {
				if to := (objKey{core.KindOperation, v}); !has(to) {
					out = append(out, refProblem{from, to, missing(core.KindOperation, v)})
				}
			}
		}
		if spec.SwitchTo != "" {
			model(from, spec.SwitchTo, missing(core.KindModel, spec.SwitchTo))
		}
		for _, e := range spec.Exempt {
			for _, v := range sortedValues(e.Models) {
				model(from, v, missing(core.KindModel, v))
			}
		}
	}
	for _, name := range ops {
		from := objKey{core.KindOperation, name}
		m, ok := core.BudgetModelOf(objs[from])
		if !ok || m == "" {
			continue
		}
		model(from, m, fmt.Sprintf("operation %s names model %s as its budget_model, which does not exist", name, m))
	}
	return out
}

// sortedValues is a sorted copy of values.
func sortedValues(values []string) []string {
	return slices.Sorted(slices.Values(values))
}
