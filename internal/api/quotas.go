// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Quotas: a quota is a budget limited to one caller or one tenant (core.QuotaOf). The list reads the budgets; the
// write puts one budget per caller and tenant named, all in one change set.

// maxQuotaBody is the most bytes a quota write's body takes: core.MaxQuotaNames names of up to 128 characters.
const maxQuotaBody = 1 << 20

// listQuotas is GET /admin/v1/quotas: every budget that is a quota, by budget name, with what it has spent in its
// current window.
func (a *API) listQuotas(w http.ResponseWriter, r *http.Request) {
	statuses, err := a.p.Store.ListBudgets(r.Context(), principal(r).Project, a.p.Clock.Now())
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	quotas := []core.Quota{}
	for _, st := range statuses { // sorted by name
		if q, ok := core.QuotaOf(st.Name, st.Spec); ok {
			q.SpentUSD = st.Spent
			q.Share = q.SpentUSD / q.LimitUSD
			quotas = append(quotas, q)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Quotas []core.Quota `json:"quotas"`
	}{quotas})
}

// putQuotas is PUT /admin/v1/quotas: one budget per caller and tenant named, all in one change set, each answered
// with what its caller or tenant has spent so far in the quota's window. A dry run writes nothing and answers the
// same.
func (a *API) putQuotas(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var req core.QuotaRequest
	if err := readJSON(w, r, maxQuotaBody, &req); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err := req.Check(); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	p, ctx, now := principal(r), r.Context(), a.p.Clock.Now()
	// A key's former name counts as the key's current one (core.BudgetFormerNames), so a quota on it would count
	// nothing. This process's snapshot holds the former names; when it cannot be read, the check is skipped.
	var snap *core.Snapshot
	if s, err := a.p.Registry.Snapshot(p.Project); err == nil {
		snap = s
	}

	// The stored budgets, as written (no defaults filled), so a quota written again keeps the fields set by hand.
	stored, err := a.p.Store.ListObjects(ctx, p.Project, core.KindBudget)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	bases := make(map[string]core.BudgetSpec, len(stored))
	for _, o := range stored {
		var s core.BudgetSpec
		if json.Unmarshal(o.Spec, &s) == nil {
			bases[o.Name] = s
		}
	}

	// window is one field's values whose quotas start their window at the same time: one spend query each.
	type window struct {
		field string
		since time.Time
	}
	type quota struct {
		value string
		at    window
		spec  core.BudgetSpec
		q     core.Quota
	}
	var all []quota
	var puts []core.PutObject
	values := map[window][]string{}
	for _, f := range []struct {
		field  string
		values []string
	}{{"caller", req.Callers}, {"tenant", req.Tenants}} {
		for _, v := range f.values {
			if f.field == "caller" && snap != nil {
				if cur, renamed := snap.FormerNames.Current(core.KindKey, v); renamed {
					writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf(
						"caller %s is a former name of key %s, and its calls count there; set the quota on %s", v, cur, cur))
					return
				}
			}
			name := core.QuotaBudgetName(f.field, v)
			spec := core.QuotaSpec(bases[name], f.field, v, req)
			raw, err := json.Marshal(spec)
			if err != nil {
				a.writeStoreError(w, FormatAdmin, err)
				return
			}
			q, _ := core.QuotaOf(name, spec) // a spec QuotaSpec built always reads as its quota
			start, _ := spec.Defaults().WindowAt(now)
			at := window{f.field, start}
			all = append(all, quota{v, at, spec, q})
			if len(spec.Exempt) == 0 && len(spec.FormerNames) == 0 {
				values[at] = append(values[at], v)
			}
			puts = append(puts, core.PutObject{Project: p.Project, Kind: core.KindBudget, Name: name, Spec: raw,
				Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun})
		}
	}

	// The spend so far does not depend on the write, so it is read first: a failed read writes nothing. A budget
	// that keeps exempt models set by hand, or a renamed key's former names, counts differently from the plain sum,
	// so its quota is summed as that budget counts.
	spent := make(map[window]map[string]float64, len(values))
	for at, vs := range values {
		if spent[at], err = a.p.Store.QuotaSpend(ctx, p.Project, at.field, vs, at.since); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	for i, o := range all {
		if len(o.spec.Exempt) == 0 && len(o.spec.FormerNames) == 0 {
			all[i].q.SpentUSD = spent[o.at][o.value]
			continue
		}
		buckets, _, err := a.p.Store.LedgerSum(ctx, p.Project, o.spec, o.at.since)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		all[i].q.SpentUSD = buckets[""] // a quota has no split_by: its one bucket
	}

	set, _, changes, err := core.PutSet(ctx, a.p.Store, core.ChangeSetInput{Title: core.QuotaTitle(len(req.Callers), len(req.Tenants)),
		Note: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, puts)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	quotas := make([]core.Quota, len(all))
	for i, o := range all {
		quotas[i] = o.q
		quotas[i].Share = quotas[i].SpentUSD / quotas[i].LimitUSD
	}
	if changes == nil {
		changes = []core.Change{}
	}
	var warnings []core.CheckResult
	if !dryRun && len(changes) > 0 {
		warnings = a.refresh(r, p.Project)
	}
	writeJSON(w, http.StatusOK, struct {
		ChangeSet *core.ChangeSet    `json:"change_set"`
		Quotas    []core.Quota       `json:"quotas"`
		Changes   []core.Change      `json:"changes"`
		Warnings  []core.CheckResult `json:"warnings,omitempty"`
	}{set, quotas, changes, warnings})
}
