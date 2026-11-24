// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The query builder: the one place an analytics query becomes SQL. Later measures, filters and grains extend it;
// there is never a second builder.

// Runner runs one read statement and returns its rows, each a slice of scanned values.
type Runner func(ctx context.Context, sql string, args []any) ([][]any, error)

// Column kinds of a result.
const (
	columnKey     = "key"
	columnTime    = "time"
	columnMeasure = "measure"
)

// Limits of a query.
const (
	defaultLimit = 10
	maxLimit     = 50
	maxBy        = 2
	defaultSpan  = 24 * time.Hour // since, when only until is given (or neither)
)

// Run answers q for project: it normalizes q, plans the window, builds the statements, runs them
// through run and puts the result together. An error that is the caller's fault wraps core.ErrInvalid.
//
// The statements: with neither by nor an interval, one, whose one row is both the totals and the only row of
// Rows. Otherwise two: the rows (the top-N fold with by, the buckets with only an interval), then the totals
// over every row of the window, with no keys, so calls in the totals counts each call once.
func Run(ctx context.Context, project string, q core.QuerySpec, now time.Time, run Runner) (*core.QueryResult, error) {
	q, err := normalize(q, now)
	if err != nil {
		return nil, err
	}
	plan := PlanWindow(q, q.Since, q.Until, now)
	res := &core.QueryResult{Columns: columns(q), Rows: []core.QueryRow{}, Filters: []core.Filter{}, Source: plan.Source}

	grouped := len(q.By) > 0 || q.Interval != ""
	var rows []row
	if grouped {
		var args []any
		var sql string
		if len(q.By) > 0 {
			sql = topNSQL(plan, project, q, &args)
		} else {
			sql = "SELECT r.bucket, " + measureList(q.Measures) + "\nFROM " + rowSource(plan, project, q.Interval, nil, &args) +
				" AS r\nGROUP BY 1"
		}
		scanned, err := run(ctx, sql, args)
		if err != nil {
			return nil, err
		}
		if rows, err = readRows(q, scanned); err != nil {
			return nil, err
		}
		orderRows(rows)
	}

	var args []any
	sql := "SELECT " + measureList(q.Measures) + "\nFROM " + rowSource(plan, project, "", nil, &args) + " AS r"
	scanned, err := run(ctx, sql, args)
	if err != nil {
		return nil, err
	}
	if len(scanned) != 1 {
		return nil, fmt.Errorf("analytics: the totals statement gave %d rows, want 1", len(scanned))
	}
	totals, err := readValues(q.Measures, scanned[0])
	if err != nil {
		return nil, err
	}
	res.Totals = core.QueryRow{Keys: []string{}, Values: totals}
	if !grouped {
		res.Rows = append(res.Rows, core.QueryRow{Keys: []string{}, Values: copyValues(totals)})
		return res, nil
	}
	for _, r := range rows {
		res.Rows = append(res.Rows, r.queryRow(q.Interval != ""))
	}
	return res, nil
}

// normalize checks q and fills its defaults. Every error wraps core.ErrInvalid.
func normalize(q core.QuerySpec, now time.Time) (core.QuerySpec, error) {
	bad := func(format string, args ...any) (core.QuerySpec, error) {
		return core.QuerySpec{}, core.Errorf(core.ErrInvalid, format, args...)
	}
	switch q.Grain {
	case "", core.GrainAttempts:
		q.Grain = core.GrainAttempts
	case core.GrainCalls:
		return bad("grain calls is not built yet")
	default:
		return bad("grain must be attempts or calls, got %q", q.Grain)
	}

	if len(q.Measures) == 0 {
		return bad("measures needs at least one measure")
	}
	for i, m := range q.Measures {
		if _, ok := core.MeasureByName(m); !ok {
			return bad("unknown measure %q", m)
		}
		if _, ok := measureSQL[m]; !ok {
			return bad("measure %s is not built yet", m)
		}
		if slices.Contains(q.Measures[:i], m) {
			return bad("measure %s is asked twice", m)
		}
	}

	if len(q.By) > maxBy {
		return bad("by takes at most two dimensions")
	}
	for i, b := range q.By {
		d, ok := core.DimensionByName(b)
		switch {
		case !ok:
			return bad("unknown dimension %q", b)
		case d.FilterOnly:
			return bad("%s is only a filter, not a breakdown", b)
		case slices.Contains(q.By[:i], b):
			return bad("by %s is asked twice", b)
		}
	}

	if q.Where != "" {
		return bad("where is not built yet")
	}
	if q.Compare != "" {
		return bad("compare is not built yet")
	}

	if q.Interval != "" && !slices.Contains(core.Intervals, q.Interval) {
		return bad("interval must be hour, day or week, got %q", q.Interval)
	}

	if q.Until.IsZero() {
		q.Until = now
	}
	if q.Since.IsZero() {
		q.Since = q.Until.Add(-defaultSpan)
	}
	q.Since, q.Until = q.Since.UTC(), q.Until.UTC()
	if !q.Since.Before(q.Until) {
		return bad("since must be before until")
	}

	switch {
	case q.Order == "":
		q.Order = "-" + q.Measures[0]
	case strings.HasPrefix(q.Order, "delta:"):
		return bad("order delta is not built yet")
	default:
		if m := strings.TrimPrefix(q.Order, "-"); !slices.Contains(q.Measures, m) {
			return bad("order names %s, which is not a measure of this query", m)
		}
	}

	switch {
	case q.Limit == 0:
		q.Limit = defaultLimit
	case q.Limit < 1 || q.Limit > maxLimit:
		return bad("limit must be from 1 to 50, got %d", q.Limit)
	}

	// Raw is accepted and changes nothing: the planner reads raw.
	if q.Saved != "" {
		return bad("saved is resolved by the route")
	}
	return q, nil
}

// columns describes the result's columns: each by (key), the time bucket (time, named after the interval),
// then each measure with its catalog unit and whether it adds up.
func columns(q core.QuerySpec) []core.Column {
	out := make([]core.Column, 0, len(q.By)+1+len(q.Measures))
	for _, b := range q.By {
		out = append(out, core.Column{Name: b, Kind: columnKey})
	}
	if q.Interval != "" {
		out = append(out, core.Column{Name: q.Interval, Kind: columnTime})
	}
	for _, m := range q.Measures {
		def, _ := core.MeasureByName(m)
		out = append(out, core.Column{Name: m, Kind: columnMeasure, Unit: def.Unit, Additive: def.Additive})
	}
	return out
}

// rowSource writes the FROM clause of a window: the calls of project in [since, until), with the key
// expressions and the columns the measures need. The one place a plan picks the relation (task 13).
//
// keys are by dimension names, each selected as its catalog Column cast to text, aliased k1, k2. A non-empty
// interval (one of core.Intervals) adds the start of each row's bucket as bucket. project and the window are
// parameters appended to args.
func rowSource(plan Plan, project, interval string, keys []string, args *[]any) string {
	sel := make([]string, 0, len(keys)+len(measureColumns)+1)
	for i, k := range keys {
		d, _ := core.DimensionByName(k)
		sel = append(sel, "("+d.Column+")::text AS k"+strconv.Itoa(i+1))
	}
	sel = append(sel, measureColumns...)
	if interval != "" {
		sel = append(sel, timeBucket(interval, "started_at")+" AS bucket")
	}
	*args = append(*args, project, plan.Since, plan.Until)
	n := len(*args)
	return "(SELECT " + strings.Join(sel, ", ") + " FROM calls WHERE project = " + placeholder(n-2) +
		" AND started_at >= " + placeholder(n-1) + " AND started_at < " + placeholder(n) + ")"
}

// row is one scanned row of a grouped statement, before it becomes a core.QueryRow.
type row struct {
	rank   int64     // the top CTE's rank of the row's keys, 1 first; 0 in the folded row and without by
	keys   []string  // the by keys, "_other" each in the folded row; nil without by
	other  bool      // the folded row
	bucket time.Time // the bucket's start; zero without an interval
	values []*float64
}

// queryRow is r as the answer holds it: its keys, then its bucket in RFC 3339 when withTime, then its values.
func (r row) queryRow(withTime bool) core.QueryRow {
	keys := append(make([]string, 0, len(r.keys)+1), r.keys...)
	if withTime {
		keys = append(keys, keyString(r.bucket))
	}
	return core.QueryRow{Keys: keys, Values: r.values}
}

// readRows turns the scanned rows of a grouped statement into rows: with by, the rank (null is the fold) and the
// by keys; the bucket when there is an interval; then one value per measure.
func readRows(q core.QuerySpec, scanned [][]any) ([]row, error) {
	width := len(q.By) + len(q.Measures)
	if len(q.By) > 0 {
		width++
	}
	if q.Interval != "" {
		width++
	}
	out := make([]row, 0, len(scanned))
	for _, s := range scanned {
		if len(s) != width {
			return nil, fmt.Errorf("analytics: a row has %d columns, want %d", len(s), width)
		}
		var r row
		at := 0
		if n := len(q.By); n > 0 {
			switch x := s[0].(type) {
			case nil:
				r.other = true
			case int64:
				r.rank = x
			default:
				return nil, fmt.Errorf("analytics: the rank scanned as %T, want a bigint", s[0])
			}
			r.keys = make([]string, n)
			for i := range n {
				r.keys[i] = otherKey
				if !r.other {
					r.keys[i] = keyString(s[1+i])
				}
			}
			at = 1 + n
		}
		if q.Interval != "" {
			t, ok := s[at].(time.Time)
			if !ok {
				return nil, fmt.Errorf("analytics: the time bucket scanned as %T, want a time", s[at])
			}
			r.bucket = t.UTC()
			at++
		}
		var err error
		if r.values, err = readValues(q.Measures, s[at:]); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// readValues turns the scanned measures of one row into values: a float8 as it is, null as nil.
func readValues(measures []string, scanned []any) ([]*float64, error) {
	if len(scanned) != len(measures) {
		return nil, fmt.Errorf("analytics: a row has %d measures, want %d", len(scanned), len(measures))
	}
	out := make([]*float64, len(scanned))
	for i, v := range scanned {
		switch x := v.(type) {
		case nil:
		case float64:
			out[i] = &x
		default:
			return nil, fmt.Errorf("analytics: measure %s scanned as %T, want a float8", measures[i], v)
		}
	}
	return out, nil
}

// copyValues copies values and what they point to.
func copyValues(values []*float64) []*float64 {
	out := make([]*float64, len(values))
	for i, v := range values {
		if v != nil {
			x := *v
			out[i] = &x
		}
	}
	return out
}

// keyString turns a scanned key value into a QueryRow key: text as it is, an integer in decimal,
// a bool as true or false, a time as RFC 3339 in UTC, null as "".
func keyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	default:
		return fmt.Sprint(x)
	}
}
