// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/alerts"
	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The alert routes: each alert with the state of each of its series, and an alert's history.

// alertStatus is one alert of GET /admin/v1/alerts.
type alertStatus struct {
	Name       string            `json:"name"`
	Version    int64             `json:"version"`
	Spec       json.RawMessage   `json:"spec"`
	States     []core.AlertState `json:"states"`
	OverLimit  bool              `json:"over_limit"`  // past the first alerts.MaxAlerts by name: not evaluated
	WhereError string            `json:"where_error"` // why where does not parse; "" when it does
}

// listAlerts answers each live alert by name with the state of each of its series; ?name= only that alert.
func (a *API) listAlerts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	project := principal(r).Project
	name := r.URL.Query().Get("name")
	objs, err := a.p.Store.ListObjects(ctx, project, core.KindAlert)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	slices.SortFunc(objs, func(x, y core.Object) int { return cmp.Compare(x.Name, y.Name) })
	out := make([]alertStatus, 0, len(objs))
	for i, obj := range objs {
		if name == "" || obj.Name == name {
			out = append(out, alertStatus{Name: obj.Name, Version: obj.Version, Spec: obj.Spec, States: []core.AlertState{},
				OverLimit: i >= alerts.MaxAlerts})
		}
	}
	if name != "" && len(out) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("alert %s does not exist", name))
		return
	}
	states, err := a.p.Store.AlertStates(ctx, project, name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	now := a.p.Clock.Now().UTC()
	for i := range out {
		s := &out[i]
		var spec struct {
			Measure string `json:"measure"`
			Where   string `json:"where"`
			By      string `json:"by"`
		}
		_ = json.Unmarshal(s.Spec, &spec) // the registry checked it on write
		for _, st := range states {
			if st.Alert == s.Name && alerts.Belongs(spec.By, st.Series) {
				s.States = append(s.States, st)
			}
		}
		if !s.OverLimit {
			s.WhereError = a.whereError(r, project, spec.Measure, spec.Where, now)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
}

// whereError is why the alert's where does not parse: the message of the error Store.Query answers for a check
// query over the last minute when it wraps core.ErrInvalid. The check reads the grain of the alert's measure
// (analytics.AlertGrain), so a trace filter is read as one. "" when where is empty or parses, and on any other
// error.
func (a *API) whereError(r *http.Request, project, measure, where string, now time.Time) string {
	if where == "" {
		return ""
	}
	grain, count, ok := analytics.AlertGrain(measure)
	if !ok {
		count = "calls"
	}
	_, err := a.p.Store.Query(r.Context(), project, core.QuerySpec{Grain: grain, Measures: []string{count}, Where: where,
		Since: now.Add(-time.Minute), Until: now}, now)
	if errors.Is(err, core.ErrInvalid) {
		return err.Error()
	}
	return ""
}

// listAlertEvents answers an alert's state changes, newest first. History stays after its alert is deleted, so an
// unknown name answers an empty list.
func (a *API) listAlertEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 500")
			return
		}
		limit = n
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "before must be an event id")
			return
		}
		before = n
	}
	name := r.PathValue("name")
	if !core.ValidName(name) { // no alert ever had it, so it has no history
		writeJSON(w, http.StatusOK, map[string]any{"events": []core.AlertEvent{}})
		return
	}
	events, err := a.p.Store.ListAlertEvents(r.Context(), principal(r).Project, name, before, limit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}
