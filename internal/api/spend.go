// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// getSpend is GET /admin/v1/spend: calls, cost and tokens of the key's project, summed by one dimension,
// and the total over every row the filter keeps.
func (a *API) getSpend(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := core.SpendFilter{By: q.Get("by"), Interval: q.Get("interval"), Group: q.Get("group"), Operation: q.Get("operation")}
	f.Tenant, f.Caller = q.Get("tenant"), q.Get("caller")
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if msg := textFilters(q, "group", "operation", "tenant", "caller"); msg != "" {
		bad(msg)
		return
	}
	switch f.By {
	case "":
		f.By = "group"
	case "group", "operation", "model", "vendor", "tier", "status", "day", "run", "lane", "experiment", "source", "payer", "tenant", "variant", "caller":
	default:
		bad("by must be group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller")
		return
	}
	seam, msg := seamFilters(q, "run", "source", "tagged")
	if msg != "" {
		bad(msg)
		return
	}
	f.Run, f.Source, f.Tagged = seam.Run, seam.Source, seam.Tagged
	if v := q.Get("trusted"); v != "" {
		if v != "true" && v != "false" {
			bad("trusted must be true or false")
			return
		}
		trusted := v == "true"
		f.Trusted = &trusted
	}
	var ok bool
	if f.Payer, ok = payerFilter(q); !ok {
		bad("payer must be operator or tenant")
		return
	}
	switch {
	case f.Interval != "" && f.Interval != "day":
		bad("interval must be day")
		return
	case f.Interval == "day" && f.By == "day":
		bad("interval=day does not go with by=day: each row is already one day")
		return
	}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				bad(p.name + " must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
				return
			}
			*p.dst = t
		}
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && !f.Until.After(f.Since) {
		bad("until must be after since")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			bad("limit must be a whole number from 1 to 1000")
			return
		}
		f.Limit = n
	}
	f.FormerNames = a.formerNames(principal(r).Project)
	rows, err := a.p.Store.Spend(r.Context(), principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The store's last row is the total, answered on its own. The store always sends it, even when no row
	// matches, so the rows left are never nil and answer [] when empty.
	var total core.SpendRow
	if n := len(rows); n > 0 && rows[n-1].Total {
		rows, total = rows[:n-1], rows[n-1]
	}
	writeJSON(w, http.StatusOK, struct {
		Rows  []core.SpendRow `json:"rows"`
		Total spendTotal      `json:"total"`
	}{rows, spendTotal{SpendRow: total}})
}

// formerNames is the project's former names that still stand for an object, from its snapshot, so spend and the
// call list count a renamed object's old rows under its current name. A former name a live object holds again
// means that object, as a call to it does (core.Snapshot.CurrentName): its rows stay its own. When the snapshot
// does not read it is nil: the answer is then what it was before renames were followed.
func (a *API) formerNames(project string) core.FormerNames {
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil || len(snap.FormerNames) == 0 {
		return nil
	}
	out := core.FormerNames{}
	for kind, m := range snap.FormerNames {
		for former := range m {
			if cur, renamed := snap.CurrentName(kind, former); renamed {
				if out[kind] == nil {
					out[kind] = map[string]string{}
				}
				out[kind][former] = cur
			}
		}
	}
	return out
}

// spendTotal is the total as answered: a SpendRow without key, day and others. Its own Key, always nil,
// hides the row's, which is written even when empty; day and others are empty on the total, so left out.
type spendTotal struct {
	core.SpendRow
	Key *string `json:"key,omitempty"`
}
