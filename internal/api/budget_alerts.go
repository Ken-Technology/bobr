// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Budget alerts: every alert claimed in budget_alerts, newest first, with its delivery state.

func (a *API) listBudgetAlerts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if b := q.Get("budget"); b != "" && !core.ValidName(b) {
		bad("budget must be a budget name: 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
		return
	}
	f := core.BudgetAlertFilter{Project: principal(r).Project, Budget: q.Get("budget"), Kind: core.BudgetAlertKind(q.Get("kind")), Limit: 100}
	switch f.Kind {
	case "", core.BudgetAlertThreshold, core.BudgetAlertExhausted, core.BudgetAlertOver, core.BudgetAlertBlocked, core.BudgetAlertSwitched,
		core.BudgetAlertForecast, core.BudgetAlertVendorBilling, core.BudgetAlertUnbucketed:
	default:
		bad("kind must be threshold, exhausted, over, blocked, switched, forecast, vendor_billing or unbucketed")
		return
	}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			bad("before must be a whole number above 0")
			return
		}
		f.Before = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			bad("limit must be a whole number from 1 to 1000")
			return
		}
		f.Limit = n
	}
	alerts, err := a.p.Store.ListBudgetAlerts(r.Context(), f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if alerts == nil {
		alerts = []core.BudgetAlert{}
	}
	// next_before is the last id of a full page, and 0 on the last page, as the OpenAPI file says.
	var next int64
	if len(alerts) == f.Limit {
		next = alerts[len(alerts)-1].ID
	}
	writeJSON(w, http.StatusOK, struct {
		Alerts     []core.BudgetAlert `json:"alerts"`
		NextBefore int64              `json:"next_before"`
	}{alerts, next})
}
