// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// rate limits: the cap on rate limits a project holds, and the names a rate limit points at.

var maxRateLimits = core.MaxRateLimitsPerProject // a var so a test can lower it

// checkRateLimitCap refuses a write that leaves a project with more than maxRateLimits live rate limits, counted as
// checkBudgetCap counts budgets: the live names under the write's transaction, with the puts applied in memory. It
// refuses only when the count rises above the cap.
func (s *PG) checkRateLimitCap(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	var projects []string
	for _, p := range puts {
		if p.Kind == core.KindRateLimit && !slices.Contains(projects, p.Project) {
			projects = append(projects, p.Project)
		}
	}
	for _, project := range projects {
		rows, _ := tx.Query(ctx, `SELECT name FROM registry_objects WHERE project = $1 AND kind = $2 AND NOT deleted`,
			project, string(core.KindRateLimit))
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
			if p.Project != project || p.Kind != core.KindRateLimit {
				continue
			}
			if p.Delete {
				delete(live, p.Name)
			} else {
				live[p.Name] = true
			}
		}
		if n := len(live); n > maxRateLimits && n > before {
			return core.Errorf(core.ErrInvalid, "project %s would have %d rate limits; a project may have at most %d rate limits",
				project, n, maxRateLimits)
		}
	}
	return nil
}

// rateLimitRefsRule: a rate limit names groups, operations and models that exist. Group unsorted always exists.
// Tenant values are not objects and are not checked.
func rateLimitRefsRule(objs map[objKey]json.RawMessage) []refProblem {
	// The rate limits that decode, decoded once with the other kinds; one that does not decode is left out, since the
	// object's own check refuses it.
	reg := registryOf(objs)
	has := func(k objKey) bool { _, ok := objs[k]; return ok }
	var out []refProblem
	for _, name := range slices.Sorted(maps.Keys(reg.rateLimits)) {
		from := objKey{core.KindRateLimit, name}
		spec := reg.rateLimits[name]
		missing := func(kind core.Kind, v string) string {
			return fmt.Sprintf("rate limit %s names %s %s, which does not exist", name, kind, v)
		}
		for _, scope := range []core.RateLimitScope{spec.Match, spec.Exclude} {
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
			for _, v := range sortedValues(scope.Model) {
				// A model name holds when an object of any kind of modelNameKinds has it, as budgetRefsRule checks it:
				// one problem per kind, so deleting the object of any of them while it is named is refused as still used.
				if slices.ContainsFunc(modelNameKinds, func(k core.Kind) bool { return has(objKey{k, v}) }) {
					continue
				}
				for _, kind := range modelNameKinds {
					out = append(out, refProblem{from, objKey{kind, v}, missing(core.KindModel, v)})
				}
			}
		}
	}
	return out
}

// entryRateLimitRule: a route entry names a rate limit that exists and counts at entry (core.RouteVendor.RateLimit).
// A model's entry that names a missing one is refused as any missing name is, and deleting a rate limit an entry
// names is refused as still used. One that exists but counts calls is refused with its own text, so a write that
// turns a limit an entry names back to at call is refused too. A rate limit that does not decode still exists, as
// for every rule, and is not checked further: its own check refuses it.
func entryRateLimitRule(objs map[objKey]json.RawMessage) []refProblem {
	reg := registryOf(objs)
	var out []refProblem
	for _, model := range slices.Sorted(maps.Keys(reg.models)) {
		from := objKey{core.KindModel, model}
		for i, tier := range reg.models[model].Route {
			for j, rv := range tier.Vendors {
				if rv.RateLimit == "" {
					continue
				}
				to := objKey{core.KindRateLimit, rv.RateLimit}
				field := fmt.Sprintf("model %s route[%d].vendors[%d]", model, i, j)
				if _, ok := objs[to]; !ok {
					out = append(out, refProblem{from, to, fmt.Sprintf("%s names rate limit %s, which does not exist", field, rv.RateLimit)})
					continue
				}
				if spec, ok := reg.rateLimits[rv.RateLimit]; ok && !spec.AtEntry() {
					out = append(out, refProblem{from, to, fmt.Sprintf("%s names rate limit %s, which counts calls, not tries at an entry: "+
						"set its at to entry", field, rv.RateLimit)})
				}
			}
		}
	}
	return out
}
