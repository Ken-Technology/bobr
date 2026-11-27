// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The planner route (spec section 11).

// planWindow is how far back the planner reads when the query names no since.
const planWindow = 14 * 24 * time.Hour

// planExperiment answers GET /admin/v1/operations/{name}/plan: how many units and days a 50/50 test on the
// operation needs, from one call metric's baseline over the operation's recent ledger rows. It writes nothing.
func (a *API) planExperiment(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	op, ok := snap.Operations[name]
	if !ok {
		msg := "the operation does not exist"
		if core.ValidName(name) {
			msg = "operation " + name + " does not exist"
		}
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", msg)
		return
	}
	now := a.p.Clock.Now()
	in, metric, msg := planInput(r, op, now)
	if msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	in.Operation = name
	num, den := metric.Columns()
	sums, days, err := a.p.Store.PlanBaseline(ctx, project, in, core.MetricPair{Name: in.Metric, Num: num, Den: den})
	switch {
	case errors.Is(err, core.ErrReportTimeout):
		writeError(w, FormatAdmin, http.StatusServiceUnavailable, "unavailable", "the plan query ran past its 60-second limit; try again later")
		return
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	since := in.Since.UTC().Format(time.RFC3339)
	ratio := stats.RatioFromSums(sums)
	switch {
	case ratio.N < 2:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("not enough data: %d units since %s; the planner needs at least 2", ratio.N, since))
		return
	case !ratio.HasMean:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("not enough data: metric %s has nothing to divide by since %s", in.Metric, since))
		return
	case ratio.Mean == 0:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "the baseline is 0: there is no relative change to find")
		return
	}
	sigma2 := float64(ratio.N) * ratio.Var
	delta := in.MDE * math.Abs(ratio.Mean)
	var units core.PlanCounts
	for _, m := range []struct {
		mode string
		dst  *int64
	}{{stats.PlanFixed, &units.Fixed}, {stats.PlanSequential, &units.Sequential}} {
		n, err := stats.PlanUnits(m.mode, delta, sigma2, in.Alpha, in.Power)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return
		}
		*m.dst = int64(n)
	}
	perDay := float64(ratio.N) / float64(max(days, 1))
	writeJSON(w, http.StatusOK, core.Plan{
		Operation: name, Metric: in.Metric, MDE: in.MDE, Alpha: in.Alpha, Power: in.Power, Share: in.Share,
		Since: in.Since.UTC(), Units: ratio.N, Baseline: ratio.Mean, UnitVariance: sigma2, UnitsPerDay: perDay, UnitsPerArm: units,
		Days:      int64(stats.PlanDays(int(units.Sequential), perDay, in.Share)),
		DaysFixed: int64(stats.PlanDays(int(units.Fixed), perDay, in.Share)),
	})
}

// planInput reads the plan's query: metric (a call metric) and mde in (0, 1), both required; alpha in (0, 0.2]
// (0.05); power in [0.5, 0.99] (0.8); share in (0, 1] (1); since an RFC 3339 time, a whole number of days
// such as 14d, or a Go duration such as 36h, back from now (14 days); variant one of op's; unit unit, tenant,
// entity or call (unit). A message names what is wrong; "" means the input is good.
func planInput(r *http.Request, op core.OperationSpec, now time.Time) (core.ABPlanInput, ab.CallMetric, string) {
	q := r.URL.Query()
	in := core.ABPlanInput{Metric: q.Get("metric"), Alpha: 0.05, Power: 0.8, Share: 1, Since: now.Add(-planWindow)}

	var calls []string
	for _, m := range metrics.Default.Calls() {
		calls = append(calls, m.Name())
	}
	m, found := metrics.Default.Lookup(in.Metric)
	metric, isCall := m.(ab.CallMetric)
	switch {
	case in.Metric == "":
		return in, nil, "metric is required: one of " + strings.Join(calls, ", ")
	case found && !isCall, !found && (strings.HasPrefix(in.Metric, "outcome:") || strings.HasPrefix(in.Metric, "score:")):
		return in, nil, fmt.Sprintf("metric %q: the planner reads call metrics only, such as %s", in.Metric, strings.Join(calls, ", "))
	case !found:
		return in, nil, fmt.Sprintf("metric must be one of %s, got %q", strings.Join(calls, ", "), in.Metric)
	}

	if !q.Has("mde") {
		return in, nil, "mde is required: the smallest relative change worth finding, such as 0.05"
	}
	for _, p := range []struct {
		name     string
		dst      *float64
		ok       func(float64) bool
		describe string
	}{
		{"mde", &in.MDE, func(v float64) bool { return v > 0 && v < 1 }, "above 0 and below 1"},
		{"alpha", &in.Alpha, func(v float64) bool { return v > 0 && v <= 0.2 }, "above 0 and at most 0.2"},
		{"power", &in.Power, func(v float64) bool { return v >= 0.5 && v <= 0.99 }, "from 0.5 to 0.99"},
		{"share", &in.Share, func(v float64) bool { return v > 0 && v <= 1 }, "above 0 and at most 1"},
	} {
		if !q.Has(p.name) {
			continue
		}
		v, err := strconv.ParseFloat(q.Get(p.name), 64)
		if err != nil || !p.ok(v) {
			return in, nil, fmt.Sprintf("%s must be a number %s, got %q", p.name, p.describe, q.Get(p.name))
		}
		*p.dst = v
	}

	if q.Has("since") {
		since, ok := planSince(q.Get("since"), now)
		if !ok {
			return in, nil, fmt.Sprintf("since must be an RFC 3339 time, a number of days such as 14d, or a duration such as 36h, got %q", q.Get("since"))
		}
		in.Since = since
	}

	if q.Has("variant") {
		in.Variant = q.Get("variant")
		names := []string{core.DefaultVariant}
		if len(op.Variants) > 0 {
			names = names[:0]
			for _, v := range op.Variants {
				names = append(names, v.Name)
			}
		}
		if !slices.Contains(names, in.Variant) {
			return in, nil, fmt.Sprintf("variant must be one of the operation's variants (%s), got %q", strings.Join(names, ", "), in.Variant)
		}
	}

	switch u := core.UnitKind(q.Get("unit")); u {
	case "", core.UnitUnit, core.UnitTenant, core.UnitEntity, core.UnitCall:
		in.Unit = u
	default:
		return in, nil, fmt.Sprintf("unit must be unit, tenant, entity or call, got %q", u)
	}
	return in, metric, ""
}

// planSince reads since: an RFC 3339 time, or a positive whole number of days ("14d") or Go duration ("36h")
// back from now.
func planSince(s string, now time.Time) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days < 1 || days > 36500 { // past 100 years the duration would overflow soon enough
			return time.Time{}, false
		}
		return now.Add(-time.Duration(days) * 24 * time.Hour), true
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return time.Time{}, false
	}
	return now.Add(-d), true
}
