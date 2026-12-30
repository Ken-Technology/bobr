// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Saved views: named queries and the page they open. A personal view belongs to the caller (Principal.Name); a
// shared one has owner "" and needs change to write. The presets are built-in shared views that are never stored
// and cannot be changed or deleted. A view is not config: its writes change no call and have no audit row. A
// dashboard is a view of page dashboard: it holds charts, each with its own query, and no query of its own.

// viewBodyLimit is the most a PUT /admin/v1/views/{name} body may hold.
const viewBodyLimit = 64 << 10

// viewTarget reads the name and shared of a view route, and answers 400 and false when either is bad.
func viewTarget(w http.ResponseWriter, r *http.Request) (name string, shared, ok bool) {
	if q := r.URL.Query(); q.Has("shared") {
		switch q.Get("shared") {
		case "true":
			shared = true
		case "false":
		default:
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "shared must be true or false")
			return "", false, false
		}
	}
	name = r.PathValue("name")
	if !core.ValidName(name) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"a view name is 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
		return "", false, false
	}
	return name, shared, true
}

// canWriteShared answers 403 and false when shared is set and p's role is below change.
func canWriteShared(w http.ResponseWriter, p core.Principal, shared bool) bool {
	if shared && !RoleAtLeast(p.Role, core.RoleChange) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "a shared view needs the change role; the caller has "+string(p.Role))
		return false
	}
	return true
}

// presetsOf returns the presets as views of project, in Presets order.
func presetsOf(project string) []core.View {
	out := make([]core.View, len(analytics.Presets))
	for i, v := range analytics.Presets {
		v.Project = project
		out[i] = v
	}
	return out
}

// findView returns the view name means for p: p's own, else the shared one, else the preset. With sharedOnly, only
// the shared one or the preset. None: ErrNotFound "view NAME not found".
func (a *API) findView(ctx context.Context, p core.Principal, name string, sharedOnly bool) (core.View, error) {
	owner := p.Name
	if sharedOnly {
		owner = ""
	}
	stored, err := a.p.Store.ListViews(ctx, p.Project, owner)
	if err != nil {
		return core.View{}, err
	}
	var shared *core.View
	for i, v := range stored {
		switch {
		case v.Name != name:
		case v.Owner != "":
			return v, nil
		default:
			shared = &stored[i]
		}
	}
	if shared != nil {
		return *shared, nil
	}
	if v, ok := analytics.Preset(name); ok {
		v.Project = p.Project
		return v, nil
	}
	return core.View{}, core.Errorf(core.ErrNotFound, "view %s not found", name)
}

// listViews answers every preset, then the project's shared views, then the caller's own.
func (a *API) listViews(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	stored, err := a.p.Store.ListViews(r.Context(), p.Project, p.Name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]core.View{"views": append(presetsOf(p.Project), stored...)})
}

// getView answers one view: the caller's own, else the shared one, else the preset; with shared=true, only the
// shared one or the preset.
func (a *API) getView(w http.ResponseWriter, r *http.Request) {
	name, shared, ok := viewTarget(w, r)
	if !ok {
		return
	}
	v, err := a.findView(r.Context(), principal(r), name, shared)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// viewInput is the body of PUT /admin/v1/views/{name}. A dashboard sends charts and no query. ExpectedUpdatedAt is
// the updated_at of the view the caller read, when it wants the write refused if the view moved since.
// ExpectedAbsent is true when the caller makes a new view and wants the write refused if one is stored.
type viewInput struct {
	Page              string                `json:"page"`
	Query             core.QuerySpec        `json:"query"`
	Charts            []core.DashboardChart `json:"charts"`
	ExpectedUpdatedAt *time.Time            `json:"expected_updated_at"`
	ExpectedAbsent    bool                  `json:"expected_absent"`
}

// putView creates or replaces a view: the caller's own, or with shared=true the shared one, which needs change.
// It answers 409 conflict when the stored view is a dashboard and the body a view of one query, or the reverse;
// with expected_updated_at, when the stored view is no longer the one that was read, which at the caller's own
// address can be the project's shared one (the store's sentence says what it found); and with expected_absent,
// when a view of that owner and name is stored. A view has no change row, so what such a write replaced could
// not be brought back.
func (a *API) putView(w http.ResponseWriter, r *http.Request) {
	name, shared, ok := viewTarget(w, r)
	if !ok {
		return
	}
	p := principal(r)
	if !canWriteShared(w, p, shared) {
		return
	}
	if _, isPreset := analytics.Preset(name); shared && isPreset {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "presets cannot be changed")
		return
	}
	var in viewInput
	if err := readJSON(w, r, viewBodyLimit, &in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err := checkViewInput(in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if in.ExpectedAbsent && in.ExpectedUpdatedAt != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "send expected_updated_at or expected_absent, not both")
		return
	}
	v := core.View{Project: p.Project, Name: name, Owner: p.Name, Page: in.Page, Query: in.Query, Charts: in.Charts,
		UpdatedAt: a.p.Clock.Now().UTC().Truncate(time.Microsecond), UpdatedBy: p.Name}
	if len(v.Charts) == 0 {
		v.Charts = nil // the answer is what a read gives
	}
	if shared {
		v.Owner = ""
	}
	var err error
	switch {
	case in.ExpectedUpdatedAt != nil:
		err = a.p.Store.PutViewIfUnchanged(r.Context(), v, *in.ExpectedUpdatedAt)
	case in.ExpectedAbsent:
		err = a.p.Store.PutViewIfAbsent(r.Context(), v)
	default:
		err = a.p.Store.PutView(r.Context(), v)
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// checkViewInput checks a view's page, then its query, or for a dashboard its charts: no query of its own, at most
// core.MaxDashboardCharts charts, each with a title, a type, a span and a query a view could hold.
func checkViewInput(in viewInput) error {
	if !slices.Contains(core.ViewPages, in.Page) {
		return errors.New("page must be analytics, calls, traces or dashboard")
	}
	if in.Page != core.ViewPageDashboard {
		if len(in.Charts) > 0 {
			return errors.New("only a dashboard holds charts (page dashboard)")
		}
		return checkViewQuery(in.Query)
	}
	// Every field of a query is left out of its JSON when empty, so an empty one is "{}".
	if b, _ := json.Marshal(in.Query); string(b) != "{}" {
		return errors.New("a dashboard holds charts, not a query")
	}
	if len(in.Charts) > core.MaxDashboardCharts {
		return errors.New("a dashboard holds at most " + strconv.Itoa(core.MaxDashboardCharts) + " charts")
	}
	for i, c := range in.Charts {
		at := "charts[" + strconv.Itoa(i) + "]"
		switch {
		case strings.TrimSpace(c.Title) == "":
			return errors.New(at + ".title is empty")
		case !slices.Contains(core.ChartTypes, c.Type):
			return errors.New(at + ".type must be line, bar, number or table")
		case c.Span != 1 && c.Span != 2:
			return errors.New(at + ".span must be 1 or 2")
		}
		if err := checkViewQuery(c.Query); err != nil {
			return errors.New(at + ": " + err.Error())
		}
	}
	return nil
}

// checkViewQuery checks the query of a view or of a dashboard's chart. The where text is stored as written: the
// query parses it.
func checkViewQuery(q core.QuerySpec) error {
	if q.Saved != "" {
		return errors.New("a view cannot name another view (query.saved)")
	}
	if len(q.Measures) == 0 {
		return errors.New("query.measures needs at least one measure")
	}
	for _, m := range q.Measures {
		_, ledger := core.MeasureByName(m)
		if _, trace := core.TraceMeasureByName(m); !ledger && !trace {
			return errors.New("unknown measure " + m)
		}
	}
	if len(q.By) > 2 {
		return errors.New("query.by takes at most two dimensions")
	}
	// A by is a dimension of the first measure's grain. A view that mixes grains saves; its query answers why when
	// it runs.
	first, trace := core.TraceMeasureByName(q.Measures[0])
	for _, by := range q.By {
		d, ok := core.DimensionByName(by)
		if trace {
			d, ok = core.TraceDimensionByName(first.Grain, by)
		}
		if !ok || d.FilterOnly {
			return errors.New("unknown dimension " + by)
		}
	}
	if _, ok := windowDuration(q.Window); q.Window != "" && !ok {
		return errors.New("query.window takes a duration like 1h or 7d")
	}
	if q.Window != "" && !q.Since.IsZero() {
		return errors.New("a view takes window or since, not both")
	}
	// A window keeps the view's start relative to now, so a fixed end would fall behind it in time.
	if q.Window != "" && !q.Until.IsZero() {
		return errors.New("a view takes window or until, not both")
	}
	return nil
}

// deleteView deletes the caller's own view, or with shared=true the shared one, which needs change. A preset
// cannot be deleted; without shared, a preset's name deletes the caller's own view of that name when there is one.
// When there is none, a delete that names no expected_updated_at answers 403: it read nothing, and the only view
// of the name is the preset. With one, the view read was the caller's own, deleted since: 404, as for any view of
// the caller's own that is gone, so a client that takes 404 as "deleted already" is right here too.
// Without shared, a name the caller has no view of while the project has a shared one answers 409 conflict and
// says the view is the project's and needs shared=true, as a PUT there does: GET at that address answers the
// shared view, so "not found" would be untrue.
// With expected_updated_at in the query it deletes only the view that was read, and answers 409 conflict when the
// view was written since. The caller's own view that is gone answers the shared-view sentence only while the time
// is the shared view's updated_at; with any other time, beside a shared view, the caller's own was deleted since
// or the shared one was written since, and the 409 says both, as a PUT there does. With no shared view: 404.
// An expected_updated_at that is empty is 400 like any other that is no time: a client that lost the time it read
// must not delete whatever is stored. The answer holds the view as it was stored: a view has no change row, so
// that is all a client has to put it back from.
func (a *API) deleteView(w http.ResponseWriter, r *http.Request) {
	name, shared, ok := viewTarget(w, r)
	if !ok {
		return
	}
	var readAt *time.Time
	if q := r.URL.Query(); q.Has("expected_updated_at") {
		at, err := time.Parse(time.RFC3339Nano, q.Get("expected_updated_at"))
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "expected_updated_at must be an RFC 3339 time, like 2026-11-24T10:20:00Z")
			return
		}
		readAt = &at
	}
	p := principal(r)
	if !canWriteShared(w, p, shared) {
		return
	}
	_, isPreset := analytics.Preset(name)
	if shared && isPreset {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "presets cannot be deleted")
		return
	}
	owner := p.Name
	if shared {
		owner = ""
	}
	v, err := a.p.Store.TakeView(r.Context(), p.Project, owner, name, readAt)
	if err != nil {
		if isPreset && readAt == nil && errors.Is(err, core.ErrNotFound) {
			writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "presets cannot be deleted")
			return
		}
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "deleted": true, "view": v})
}

// savedQuery returns the query of the view q.Saved names for p (own, then shared, then preset), with every
// field q sets laid over it and Saved cleared. A view's window becomes a since of now minus the window, unless q
// sets since; Window is cleared either way. No such view: an error wrapping core.ErrNotFound. A dashboard is
// ErrInvalid: it holds charts, not one query.
func (a *API) savedQuery(ctx context.Context, p core.Principal, q core.QuerySpec) (core.QuerySpec, error) {
	v, err := a.findView(ctx, p, q.Saved, false)
	if err != nil {
		return q, err
	}
	if v.Page == core.ViewPageDashboard {
		return q, core.Errorf(core.ErrInvalid, "view %s is a dashboard: it holds charts, not one query", v.Name)
	}
	out := v.Query
	for _, f := range []struct{ dst, src *string }{
		{&out.Grain, &q.Grain}, {&out.Where, &q.Where}, {&out.Interval, &q.Interval},
		{&out.Compare, &q.Compare}, {&out.Order, &q.Order},
	} {
		if *f.src != "" {
			*f.dst = *f.src
		}
	}
	if len(q.Measures) > 0 {
		out.Measures = q.Measures
	}
	if len(q.By) > 0 {
		out.By = q.By
	}
	if !q.Since.IsZero() {
		out.Since = q.Since
	}
	if !q.Until.IsZero() {
		out.Until = q.Until
	}
	if q.Limit != 0 {
		out.Limit = q.Limit
	}
	if q.Raw {
		out.Raw = true
	}
	if q.Since.IsZero() && out.Window != "" {
		d, ok := windowDuration(out.Window)
		if !ok {
			return q, core.Errorf(core.ErrInvalid, "view %s: query.window takes a duration like 1h or 7d", v.Name)
		}
		out.Since = a.p.Clock.Now().UTC().Add(-d)
	}
	out.Saved, out.Window = "", ""
	return out, nil
}

// windowDuration reads a view's window: a whole number followed by m, h or d, a day being 24 hours, the form the
// CLI's --since takes. ok is false for anything else.
func windowDuration(s string) (d time.Duration, ok bool) {
	if len(s) < 2 {
		return 0, false
	}
	var unit time.Duration
	switch s[len(s)-1] {
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	default:
		return 0, false
	}
	digits := s[:len(s)-1]
	if strings.Trim(digits, "0123456789") != "" {
		return 0, false // a sign, a fraction or a space is not a whole number
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n > math.MaxInt64/int64(unit) {
		return 0, false
	}
	return time.Duration(n) * unit, true
}
