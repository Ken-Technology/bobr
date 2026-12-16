// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/alerts"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The kinds that come from running bobr: an alert that fires, a budget at its alert level or past it, and a vendor
// that refuses bobr's own key. Each is read on every list and never stored here.

func init() {
	addCollector(core.InboxAlert, opsWithStore(alertCollector))
	addCollector(core.InboxBudget, opsWithStore(budgetCollector))
	addCollector(core.InboxVendorKey, opsWithStore(vendorKeyCollector))
}

// opsWithStore builds a kind that reads the store only when there is one: a service built without a store, as
// the service's own tests build it, lists none of these kinds.
func opsWithStore(build func(d Deps) Collector) func(d Deps) Collector {
	return func(d Deps) Collector {
		if d.Store == nil {
			return func(context.Context, string, time.Time) ([]core.InboxItem, error) { return nil, nil }
		}
		return build(d)
	}
}

const (
	opsKeyLookback = 7 * 24 * time.Hour // how far back a vendor's first refusal is looked for
	opsKeyRecent   = 24 * time.Hour     // a vendor whose last refusal is older is no longer news
)

// alertCollector answers each firing series of an alert that is on, not muted and whose by the series belongs to.
func alertCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		objs, err := d.Store.ListObjects(ctx, project, core.KindAlert)
		if err != nil {
			return nil, err
		}
		specs := map[string]core.AlertSpec{}
		for _, o := range objs {
			var spec core.AlertSpec
			if err := json.Unmarshal(o.Spec, &spec); err != nil {
				continue // a spec that no longer decodes fires nothing either
			}
			if spec.Disabled || (spec.MutedUntil != nil && spec.MutedUntil.After(now)) {
				continue
			}
			specs[o.Name] = spec
		}
		if len(specs) == 0 {
			return nil, nil
		}
		states, err := d.Store.AlertStates(ctx, project, "")
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, s := range states {
			spec, ok := specs[s.Alert]
			if !ok || s.State != "firing" || !alerts.Belongs(spec.By, s.Series) {
				continue
			}
			touches := []core.InboxRef{{Kind: "alert", Name: s.Alert}}
			if s.Series != "" && (spec.By == "operation" || spec.By == "model" || spec.By == "vendor") {
				touches = append(touches, core.InboxRef{Kind: spec.By, Name: s.Series})
			}
			out = append(out, core.InboxItem{ID: fmt.Sprintf("alert:%s:%s:%d", s.Alert, s.Series, s.Since.Unix()), Kind: core.InboxAlert,
				Title: opsAlertTitle(s, spec, now), Subject: core.InboxRef{Kind: "alert", Name: s.Alert}, Touches: touches,
				Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: s.Since})
		}
		return out, nil
	}
}

// opsAlertTitle, in the alerts page's words: "The alert support-errors is firing since 14:05 UTC: error rate for
// operation support.reply is 18% over 5 minutes, above 10%." With compare: "... cost changed +45.2% against the
// previous 1 hour, above 20%."
func opsAlertTitle(s core.AlertState, spec core.AlertSpec, now time.Time) string {
	of := ""
	if s.Series != "" {
		of = " for " + spec.By + " " + s.Series
	}
	head := fmt.Sprintf("The alert %s is firing since %s: %s%s", s.Alert, opsClock(s.Since, now), opsMeasureWords(spec.Measure), of)
	op := opsOps[spec.Condition.Op]
	window := opsWindowWords(spec.Window)
	if spec.Compare == "" {
		unit := ""
		if m, ok := core.MeasureByName(spec.Measure); ok {
			unit = m.Unit
		}
		return fmt.Sprintf("%s is %s over %s, %s %s.", head, opsValue(unit, s.Value), window, op, opsValue(unit, spec.Condition.Value))
	}
	against := "the previous " + window
	if spec.Compare == "week" {
		against = "the same " + window + " last week"
	}
	change := opsNumber(math.Round(s.Value*10) / 10)
	if s.Value >= 0 {
		change = "+" + change
	}
	return fmt.Sprintf("%s changed %s%% against %s, %s %s%%.", head, change, against, op, opsNumber(spec.Condition.Value))
}

var opsOps = map[string]string{">": "above", ">=": "at or above", "<": "below", "<=": "at or below"}

// opsMeasureWords is a measure's name in words, as the alerts page writes it (measureWords in
// web/src/screens/alerts/alerts.ts): the unit suffix dropped and each "_" a space.
func opsMeasureWords(m string) string {
	if s, ok := strings.CutSuffix(m, "_usd"); ok {
		m = s
	} else {
		m = strings.TrimSuffix(m, "_ms")
	}
	return strings.ReplaceAll(m, "_", " ")
}

// opsWindowRE is a window the alerts page writes in words: a whole number of seconds, minutes or hours.
var opsWindowRE = regexp.MustCompile(`^(\d+)([smh])$`)

var opsUnits = map[string]string{"s": "second", "m": "minute", "h": "hour"}

// opsWindowWords is a window in words, as the alerts page writes it (windowWords): "5 minutes", "1 hour". Any
// other window, such as "1h30m", stays as written.
func opsWindowWords(w string) string {
	m := opsWindowRE.FindStringSubmatch(w)
	if m == nil {
		return w
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return w
	}
	if n == 1 {
		return "1 " + opsUnits[m[2]]
	}
	return strconv.Itoa(n) + " " + opsUnits[m[2]] + "s"
}

// opsValue writes a value in its measure's unit: 18%, $12.40, 850 ms or a plain number.
func opsValue(unit string, v float64) string {
	switch unit {
	case core.UnitRatio:
		return opsNumber(math.Round(v*1000)/10) + "%"
	case core.UnitUSD:
		return opsUSD(v)
	case core.UnitMS:
		return fmt.Sprintf("%.0f ms", v)
	}
	return opsNumber(v)
}

// opsUSD writes dollars as the screens do (money in web/src/lib/format.ts): two decimals from $1 and for 0, four
// from $0.01, and two significant digits under $0.01, so a cost per call keeps its digits: $12.40, $0.5000,
// $0.0031, $0.000022.
func opsUSD(v float64) string {
	a := math.Abs(v)
	var s string
	switch r := math.Round(a*1e4) / 1e4; {
	case a == 0 || r >= 1:
		s = strconv.FormatFloat(a, 'f', 2, 64)
	case r < 0.01:
		s = strconv.FormatFloat(a, 'f', 1-int(math.Floor(math.Log10(a))), 64)
	default:
		s = strconv.FormatFloat(a, 'f', 4, 64)
	}
	if v < 0 {
		return "-$" + s
	}
	return "$" + s
}

// opsNumber is internal/alerts' number (evaluator.go:338): at most six significant digits, never an exponent.
func opsNumber(v float64) string {
	short, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 6, 64), 64)
	return strconv.FormatFloat(short, 'f', -1, 64)
}

// opsClock is "14:05 UTC" on now's UTC day, else "2026-11-30 22:00 UTC".
func opsClock(t, now time.Time) string {
	t, now = t.UTC(), now.UTC()
	if t.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return t.Format("15:04") + " UTC"
	}
	return t.Format("2006-01-02 15:04") + " UTC"
}

// budgetCollector answers each budget at its alert level, at its limit or past it, in its current window.
func budgetCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		list, err := d.Store.ListBudgets(ctx, project, now)
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, b := range list {
			switch b.State {
			case core.BudgetLevelAlert, core.BudgetLevelExhausted, core.BudgetLevelOver:
			default:
				continue
			}
			since, err := budgetSince(ctx, d.Store, project, b)
			if err != nil {
				return nil, err
			}
			ref := core.InboxRef{Kind: "budget", Name: b.Name}
			out = append(out, core.InboxItem{ID: fmt.Sprintf("budget:%s:%s:%d", b.Name, b.DefHash, b.WindowStart.Unix()), Kind: core.InboxBudget,
				Title: opsBudgetTitle(b), Subject: ref, Touches: []core.InboxRef{ref},
				Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: since})
		}
		return out, nil
	}
}

// budgetSince is when b reached the level its item is about: the first threshold, exhausted or over alert bobr
// claimed for its definition and current window, else the window's start (a budget past its level before alerts
// were kept has none).
func budgetSince(ctx context.Context, st core.Store, project string, b core.BudgetStatus) (time.Time, error) {
	alerts, err := st.ListBudgetAlerts(ctx, core.BudgetAlertFilter{Project: project, Budget: b.Name, Limit: 1000})
	if err != nil {
		return time.Time{}, err
	}
	var since time.Time
	for _, a := range alerts {
		switch a.Kind {
		case core.BudgetAlertThreshold, core.BudgetAlertExhausted, core.BudgetAlertOver:
		default:
			continue
		}
		if a.DefHash == b.DefHash && a.WindowStart.Equal(b.WindowStart) && (since.IsZero() || a.FiredAt.Before(since)) {
			since = a.FiredAt
		}
	}
	if since.IsZero() {
		return b.WindowStart, nil
	}
	return since, nil
}

func opsBudgetTitle(b core.BudgetStatus) string {
	window := opsWindows[b.Spec.Window]
	if len(b.Spec.SplitBy) > 0 {
		n := b.BucketCounts[core.BudgetLevelAlert] + b.BucketCounts[core.BudgetLevelExhausted] + b.BucketCounts[core.BudgetLevelOver]
		if n == 1 {
			return fmt.Sprintf("The budget %s has 1 bucket at or past its alert level %s.", b.Name, window)
		}
		return fmt.Sprintf("The budget %s has %d buckets at or past their alert level %s.", b.Name, n, window)
	}
	limit := opsAmount(b.Spec.Metric, b.Limit)
	switch b.State {
	case core.BudgetLevelAlert:
		return fmt.Sprintf("The budget %s has used %d%% of %s %s.", b.Name, int(math.Floor(b.Used*100+1e-9)), limit, window)
	case core.BudgetLevelExhausted:
		return fmt.Sprintf("The budget %s has reached its limit of %s %s.", b.Name, limit, window)
	}
	return fmt.Sprintf("The budget %s is over its limit: %s of %s %s.", b.Name, opsAmount(b.Spec.Metric, b.Spent), limit, window)
}

var opsWindows = map[core.BudgetWindow]string{core.BudgetDay: "today", core.BudgetWeek: "this week", core.BudgetMonth: "this month", core.BudgetTotal: "in total"}

// opsAmount is internal/budget's amount (alerts.go:316): $1.50, $0.00010, 1500 tokens, 12 calls. No metric reads as
// usd.
func opsAmount(m core.BudgetMetric, x float64) string {
	switch m {
	case core.BudgetTokens:
		return strconv.FormatFloat(x, 'f', -1, 64) + " tokens"
	case core.BudgetCalls:
		return strconv.FormatFloat(x, 'f', -1, 64) + " calls"
	}
	return opsBudgetUSD(x)
}

// opsBudgetUSD is a budget's dollar amount, internal/budget's usd: to the cent from $0.01 up, else to two significant
// digits ("$0.00010"), as the web's money does, so a small limit never reads $0.00. opsUSD keeps four decimals under
// $1 for a cost per call; a budget's limit reads to the cent.
func opsBudgetUSD(x float64) string {
	a := math.Abs(x)
	if a == 0 || a >= 0.01 {
		return fmt.Sprintf("$%.2f", x)
	}
	return fmt.Sprintf("$%.*f", 1-int(math.Floor(math.Log10(a))), x)
}

// vendorKeyCollector answers each vendor that refuses bobr's own key since its last ok call with it, while the
// refusals go on: the last one under a day old.
func vendorKeyCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		fails, err := d.Store.VendorAuthFailures(ctx, project, now.Add(-opsKeyLookback))
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, f := range fails {
			if now.Sub(f.Last) >= opsKeyRecent {
				continue
			}
			status := ""
			if f.HTTPStatus != 0 {
				status = fmt.Sprintf("HTTP %d, ", f.HTTPStatus)
			}
			calls := fmt.Sprintf("%d calls", f.Calls)
			if f.Calls == 1 {
				calls = "1 call"
			}
			ref := core.InboxRef{Kind: "vendor", Name: f.Vendor}
			out = append(out, core.InboxItem{ID: fmt.Sprintf("vendor_key:%s:%d", f.Vendor, f.First.Truncate(time.Hour).Unix()),
				Kind: core.InboxVendorKey, Title: fmt.Sprintf("%s has refused bobr's key since %s (%s%s).", f.Vendor, opsClock(f.First, now), status, calls),
				Subject: ref, Touches: []core.InboxRef{ref}, Actions: []string{core.InboxActOpen, core.InboxActDismiss}, Vendor: f.Vendor,
				CreatedAt: f.First})
		}
		return out, nil
	}
}
