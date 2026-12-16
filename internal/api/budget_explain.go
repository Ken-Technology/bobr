// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Explain, recount and preview: a budget anyone can audit against the ledger, and try before it is saved.
// The answers and the log lines carry names, ids and numbers, never request text.

// previewBodyLimit is the largest preview body read.
const previewBodyLimit = 1 << 20

// explainBudget answers how a budget counts, in a sentence and in SQL, and its counter in the current
// window against a fresh sum of the ledger.
func (a *API) explainBudget(w http.ResponseWriter, r *http.Request) {
	p, name := principal(r), r.PathValue("name")
	spec, ok := a.explainSpec(w, p.Project, name)
	if !ok {
		return
	}
	start, _ := spec.WindowAt(a.p.Clock.Now())
	reading, err := store.ReadBudget(r.Context(), a.p.Store, p.Project, name, spec, start)
	if err != nil {
		a.explainStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, core.BudgetExplain{Name: name, Sentence: explainSentence(spec, start), SQL: reading.SQL,
		WindowStart: start, Counter: reading.Counter, Ledger: reading.Ledger, Drift: reading.Counter - reading.Ledger})
}

// recountBudget counts the budget's current window again from the ledger. It changes no config, so it
// writes no change row and has no dry run; the reason is logged.
func (a *API) recountBudget(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if dryRun {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "a recount has no dry run")
		return
	}
	p, name := principal(r), r.PathValue("name")
	spec, ok := a.explainSpec(w, p.Project, name)
	if !ok {
		return
	}
	hash := spec.CountHash()
	if err := a.p.Store.Recount(r.Context(), p.Project, name, spec, a.p.Clock.Now()); err != nil {
		a.explainStoreError(w, r, err)
		return
	}
	attrs := []any{"project", p.Project, "budget", name, "def_hash", hash, "actor", p.Name, "reason", reason}
	if onBehalfOf != "" {
		attrs = append(attrs, "on_behalf_of", onBehalfOf)
	}
	a.p.Log.Info("budget recounted", attrs...)
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "def_hash": hash})
}

// previewBudget replays the budget spec in the body over the ledger's current and previous windows.
func (a *API) previewBudget(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := readJSON(w, r, previewBodyLimit, &raw); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	decoded, err := core.DecodeSpec(core.KindBudget, raw)
	spec, ok := decoded.(*core.BudgetSpec)
	if err != nil || !ok {
		msg := "the body is not a budget spec"
		if err != nil {
			msg = err.Error()
		}
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	preview, err := a.p.Store.PreviewBudget(r.Context(), principal(r).Project, spec.Defaults(), a.p.Clock.Now())
	if err != nil {
		a.explainStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

// explainSpec answers the live budget's spec, with defaults, or writes 404 and answers false.
func (a *API) explainSpec(w http.ResponseWriter, project, name string) (core.BudgetSpec, bool) {
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return core.BudgetSpec{}, false
	}
	spec, ok := snap.Budgets[name]
	if !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "budget "+name+" does not exist")
		return core.BudgetSpec{}, false
	}
	return spec.Defaults(), true
}

// explainStoreError writes a store error; a method not built yet answers as the route not built.
func (a *API) explainStoreError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotBuilt) {
		a.notBuilt(w, r)
		return
	}
	a.writeStoreError(w, FormatAdmin, err)
}

// explainSentence says in words which ledger rows the budget counts in the window starting at start:
// "dollars of calls through bobr sent to vendor fake-a, month of November 2026, UTC". The rows are the trusted
// ones, of the calls bobr's gateway made; "calls through bobr" says so to a person.
func explainSentence(spec core.BudgetSpec, start time.Time) string {
	spec = spec.Defaults()
	var b strings.Builder
	switch spec.Metric {
	case core.BudgetTokens:
		b.WriteString("tokens of calls through bobr")
	case core.BudgetCalls:
		b.WriteString("calls through bobr to a vendor")
	default:
		b.WriteString("dollars of calls through bobr")
	}
	for _, part := range scopeWords(spec.Match, true) {
		b.WriteString(" " + part)
	}
	switch ex := scopeWords(spec.Exclude, false); len(ex) {
	case 0:
	case 1:
		b.WriteString(" except " + ex[0])
	default:
		b.WriteString(" except calls with " + strings.Join(ex, " and "))
	}
	var dims []string
	for _, d := range core.BudgetDims {
		if slices.Contains(spec.SplitBy, d) {
			dims = append(dims, string(d))
		}
	}
	if len(dims) > 0 {
		b.WriteString(", split by " + strings.Join(dims, " and "))
	}
	loc, err := time.LoadLocation(spec.Timezone)
	if err != nil {
		loc = time.UTC
	}
	ls := start.In(loc)
	switch spec.Window {
	case core.BudgetDay:
		b.WriteString(", day of " + ls.Format("2 January 2006"))
	case core.BudgetWeek:
		b.WriteString(", week from " + ls.Format("Monday 2 January 2006"))
	case core.BudgetTotal:
		b.WriteString(", since " + ls.Format("2 January 2006"))
		if h, m, s := ls.Clock(); h+m+s > 0 || ls.Nanosecond() > 0 {
			b.WriteString(" " + ls.Format("15:04:05"))
		}
	default:
		b.WriteString(", month of " + ls.Format("January 2006"))
	}
	b.WriteString(", " + spec.Timezone)
	return b.String()
}

// scopeWords says each field a scope sets: "sent to vendor fake-a or fake-b" in a match, "vendor fake-a"
// in an exclude. Several values join with "or".
func scopeWords(s core.BudgetScope, match bool) []string {
	var out []string
	for _, f := range []struct {
		matchWords, excludeWords string
		values                   []string
	}{
		{"sent to vendor", "vendor", s.Vendor}, {"on model", "model", s.Model}, {"in group", "group", s.Group},
		{"of operation", "operation", s.Operation}, {"for tenant", "tenant", s.Tenant}, {"made by", "caller", s.Caller},
	} {
		if len(f.values) == 0 {
			continue
		}
		words := f.excludeWords
		if match {
			words = f.matchWords
		}
		out = append(out, words+" "+strings.Join(f.values, " or "))
	}
	if len(s.Payer) > 0 {
		payers := make([]string, len(s.Payer))
		for i, p := range s.Payer {
			payers[i] = "the operator's key"
			if p == core.PayerTenant {
				payers[i] = "a tenant's own key"
			}
		}
		out = append(out, "paid by "+strings.Join(payers, " or "))
	}
	return out
}
