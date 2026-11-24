// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// getSpend is GET /admin/v1/spend: calls, cost and tokens of the key's project, summed by one dimension.
func (a *API) getSpend(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := core.SpendFilter{By: q.Get("by"), Interval: q.Get("interval"), Group: q.Get("group"), Operation: q.Get("operation")}
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if msg := textFilters(q, "group", "operation"); msg != "" {
		bad(msg)
		return
	}
	switch f.By {
	case "":
		f.By = "group"
	case "group", "operation", "model", "vendor", "tier", "status", "day", "run", "lane", "experiment", "source":
	default:
		bad("by must be group, operation, model, vendor, tier, status, day, run, lane, experiment or source")
		return
	}
	seam, msg := seamFilters(q, "run", "source", "tagged")
	if msg != "" {
		bad(msg)
		return
	}
	f.Run, f.Source, f.Tagged = seam.Run, seam.Source, seam.Tagged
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
	rows, err := a.p.Store.Spend(r.Context(), principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rows == nil {
		rows = []core.SpendRow{}
	}
	writeJSON(w, http.StatusOK, struct {
		Rows []core.SpendRow `json:"rows"`
	}{rows})
}
