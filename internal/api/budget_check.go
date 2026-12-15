// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// checkBudgets is GET /admin/v1/budget-check: how the budgets would treat one call of an operation now. An
// app asks it before it queues work. It resolves the operation as /admin/v1/resolve does, through every
// resolver wrapper, then lists the bucket of each budget the call would add to on each entry of its route,
// with what is left, from the counted state: money in flight is not in it, so it can admit a call that a
// hard budget's hold then refuses. It holds no money and writes nothing, and it reads the counters without
// the budgets lock, so it never waits on ledger batches.
//
// The math is here, not in internal/budget, because that package imports this one. It follows the budget
// router: an entry is dropped when an enforced hard budget with nothing left covers it, or when the call's
// values name no bucket of an enforced hard budget (its row then has bucket "" and would_admit false), and
// the call is refused only when no entry is left. A budget the resolver switched the call for never refuses
// it, and a budget that exempts the call's model now is not listed: it lets the call through without
// counting it.
func (a *API) checkBudgets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if msg := textFilters(q, "operation", "tenant", "entity"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	op, tenant := q.Get("operation"), q.Get("tenant")
	if op == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation is required")
		return
	}
	project := principal(r).Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	in := core.ResolveInput{Project: project, Operation: op, Type: core.TypeChat, Tenant: tenant, Caller: principal(r).Name, Entity: q.Get("entity")}
	if spec, ok := snap.Operations[op]; ok && spec.Type != "" {
		in.Type = spec.Type
	}
	// tenancy: with the tenant key check, as a call resolves, so the payer of each entry is the call's.
	snap, res, err := a.resolveLive(registry.WithoutRegistering(r.Context()), snap, in)
	var ve *core.VendorError
	switch {
	case err == nil:
	case refusalOf(err) != nil: // a refusal (a pick, a tenant key) is answered as the call and the resolve route answer it
		status, code := callErrorStatus(err)
		writeError(w, FormatAdmin, status, code, err.Error())
		return
	case errors.As(err, &ve):
		status, code := callErrorStatus(err)
		writeError(w, FormatAdmin, status, code, ve.Message)
		return
	default:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	scope := core.CallScope{Project: project, Group: res.Group, Operation: res.Operation, Variant: res.Variant, Model: res.ModelName, Tenant: tenant, Caller: principal(r).Name}
	var entries []core.RouteVendor
	for _, tr := range res.Model.Route {
		entries = append(entries, tr.Vendors...)
	}
	// Each budget the call would add to, with the bucket it adds to on each entry it covers.
	type noted struct {
		name, bucket string
		spec         core.BudgetSpec
		unbucketed   bool // the call's values name no bucket of this hard budget, so it refuses the entry
	}
	var notes []noted
	covers := make([][]int, len(entries)) // the index in notes of each (budget, bucket) covering the entry
	var keys []core.BudgetKey
	now := a.p.Clock.Now()
	for _, name := range slices.Sorted(maps.Keys(snap.Budgets)) {
		spec := snap.Budgets[name].Defaults()
		if spec.ExemptAt(res.ModelName, now) {
			continue // the budget lets the call through without counting it
		}
		listed := false
		for i, rv := range entries {
			payer, _ := core.PayerOf(rv)
			if !spec.MatchesCall(scope, rv.Vendor, payer) {
				continue
			}
			bucket, ok := spec.BucketOf(scope, rv.Vendor)
			if !ok && !(spec.Hard && spec.Mode == core.BudgetEnforce) {
				continue // a value that fits no bucket: the call adds to none of this soft or observed budget
			}
			n := slices.IndexFunc(notes, func(x noted) bool { return x.name == name && x.bucket == bucket && x.unbucketed == !ok })
			if n < 0 {
				n = len(notes)
				notes = append(notes, noted{name: name, bucket: bucket, spec: spec, unbucketed: !ok})
			}
			covers[i] = append(covers[i], n)
			if !listed {
				start, _ := spec.WindowAt(now)
				keys = append(keys, core.BudgetKey{Budget: name, DefHash: spec.CountHash(), WindowStart: start})
				listed = true
			}
		}
	}
	spent := map[string]map[string]float64{} // by budget, then bucket
	if len(keys) > 0 {
		counts, err := a.p.Store.BudgetSpend(r.Context(), project, keys)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err) // the check never guesses
			return
		}
		for _, c := range counts {
			spent[c.Key.Budget] = c.Buckets
		}
	}

	rows := make([]core.BudgetCheckRow, len(notes))
	for i, n := range notes {
		row := core.BudgetCheckRow{Budget: n.name, Bucket: n.bucket, Metric: n.spec.Metric, Spent: spent[n.name][n.bucket],
			Limit: n.spec.LimitFor(n.bucket), Hard: n.spec.Hard, Mode: n.spec.Mode}
		row.Remaining = max(0, row.Limit-row.Spent)
		if n.unbucketed {
			row.Spent, row.Remaining = 0, 0
		}
		row.WouldAdmit = !(row.Hard && row.Mode == core.BudgetEnforce && row.Remaining <= 0)
		if _, end := n.spec.WindowAt(now); !end.IsZero() {
			row.ResetsAt = &end
		}
		rows[i] = row
	}

	var switched []string
	out := core.BudgetCheck{Operation: op, Tenant: tenant, Budgets: rows}
	if res.BudgetSwitch != nil {
		switched, out.SwitchTo = res.BudgetSwitch.Budgets, res.BudgetSwitch.To
	}
	// Refused when every entry is covered by a row that refuses it, and the call has an entry.
	blocked := len(entries) > 0
	for _, cov := range covers {
		if !slices.ContainsFunc(cov, func(n int) bool { return !rows[n].WouldAdmit && !slices.Contains(switched, rows[n].Budget) }) {
			blocked = false
			break
		}
	}
	out.WouldAdmit = !blocked
	slices.SortStableFunc(out.Budgets, func(x, y core.BudgetCheckRow) int {
		return cmp.Or(strings.Compare(x.Budget, y.Budget), strings.Compare(x.Bucket, y.Bucket))
	})
	writeJSON(w, http.StatusOK, out)
}
