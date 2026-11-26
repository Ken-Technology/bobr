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

// Scope is what every statement of one query shares. post.go builds its own statements from it.
type Scope struct {
	Project string
	Spec    core.QuerySpec // normalized: grain, measures, by, window, interval, limit, order
	// Rows is a parenthesized SQL subquery yielding the window's attempt rows with the filters applied (at the
	// calls grain: the attempt rows of the calls that pass them). Each row has every column of ledgerColumns,
	// then k1, k2 (the by keys, as text) and bucket (the start of its time bucket), as Keys names them.
	Rows string
	Args []any // its parameters, numbered from 1
	// Keys is one SQL expression per key column, in Columns order (each by, then the time bucket), over the
	// subquery aliased r: post writes FROM <Rows> AS r. At the calls grain they are the call's keys, from its
	// last attempt.
	Keys []string
	// Top holds the joined keys (Keys values, each as keyString writes it, joined with "\x00") of the rows of this
	// window that are not _other; nil when there is no breakdown.
	Top  map[string]bool
	Prev *Scope // the comparison window, when Spec.Compare is set
}

// Runner runs one read statement in the query's transaction (so the 15-second limit applies) and returns its
// rows, each a slice of scanned values.
type Runner func(ctx context.Context, sql string, args []any) ([][]any, error)

// Column kinds of a result.
const (
	columnKey     = "key"
	columnTime    = "time"
	columnMeasure = "measure"
)

// Defaults of a query.
const (
	defaultLimit = 10
	defaultSpan  = 24 * time.Hour // since, when only until is given (or neither)
)

// window is one window a query reads: the current one, or the comparison window.
type window struct {
	plan Plan
	// shift is added to started_at before it is bucketed: the comparison window's offset, so its buckets come
	// out as the current window's buckets they compare with. 0 for the current window.
	shift time.Duration
}

// builder holds one normalized query while its statements are written.
type builder struct {
	project string
	q       core.QuerySpec
	filters []core.Filter
	order   string // the measure that ranks the keys
	byDelta bool   // ranked by the change of order against the comparison window
	desc    bool   // highest first
	windows []window
	rollup  bool // the windows read the rollup (rollup or mixed plans): the measures take their rollup formulas
}

// Run answers q for project: it normalizes q, plans the window, builds the statements, runs them
// through run and puts the result together. An error that is the caller's fault wraps core.ErrInvalid.
//
// The statements, per window (the current one, then the comparison window with compare): with neither by nor an
// interval, one, whose one row is both the totals and the only row of Rows. Otherwise two: the rows (the top-N
// fold with by, the buckets with only an interval), then the totals over every row of the window, with no keys,
// so calls in the totals counts each call once. Then post, when a measure is computed after the SQL. A query that
// reads the rollup runs rollupNoJIT before them. The answer's source is the plan of the query's own window.
func Run(ctx context.Context, project string, q core.QuerySpec, now time.Time, run Runner) (*core.QueryResult, error) {
	b, err := prepare(project, q, now)
	if err != nil {
		return nil, err
	}
	q = b.q

	res := &core.QueryResult{Columns: columns(q), Rows: []core.QueryRow{}, Filters: b.filters, Source: b.windows[0].plan.Source}
	if b.rollup {
		// Postgres costs a rollup read by the whole ledger it may read raw, and would spend seconds compiling it
		// with JIT to run a statement of milliseconds: the query's statements run without JIT.
		if _, err := run(ctx, rollupNoJIT, nil); err != nil {
			return nil, err
		}
	}
	res.Approximate = b.rollup && slices.ContainsFunc(q.Measures, func(m string) bool { return slices.Contains(rollupPercentiles, m) })
	grouped := len(q.By) > 0 || q.Interval != ""
	rows := make([][]row, len(b.windows))
	totals := make([][]*float64, len(b.windows))
	for i := range b.windows {
		if grouped {
			var args []any
			sql, err := b.groupedSQL(i, &args)
			if err != nil {
				return nil, err
			}
			scanned, err := run(ctx, sql, args)
			if err != nil {
				return nil, err
			}
			if rows[i], err = readRows(q, scanned); err != nil {
				return nil, err
			}
		}
		var args []any
		source, err := b.rowSource(i, false, &args)
		if err != nil {
			return nil, err
		}
		scanned, err := run(ctx, "SELECT "+b.measureList()+"\nFROM "+source+" AS r", args)
		if err != nil {
			return nil, err
		}
		if len(scanned) != 1 {
			return nil, fmt.Errorf("analytics: the totals statement gave %d rows, want 1", len(scanned))
		}
		if totals[i], err = readValues(q.Measures, scanned[0]); err != nil {
			return nil, err
		}
	}

	compared := len(b.windows) > 1
	res.Totals = core.QueryRow{Keys: []string{}, Values: totals[0]}
	if compared {
		res.Totals.Previous = totals[1]
	}
	if grouped {
		all := rows[0]
		if compared {
			all = mergeWindows(rows[0], rows[1], len(q.Measures))
		}
		orderRows(all)
		for _, r := range all {
			res.Rows = append(res.Rows, r.queryRow(q.Interval != ""))
		}
	} else {
		r := core.QueryRow{Keys: []string{}, Values: copyValues(totals[0])}
		if compared {
			r.Previous = copyValues(totals[1])
		}
		res.Rows = append(res.Rows, r)
	}

	if slices.ContainsFunc(q.Measures, isAfterAggregation) {
		sc, err := b.scope(0, rows)
		if err != nil {
			return nil, err
		}
		if err := post(ctx, sc, run, res); err != nil {
			return nil, err
		}
	}
	if compared {
		fillDeltas(res)
	}
	return res, nil
}

// prepare normalizes q and plans its windows: the current one, then the comparison window with compare.
func prepare(project string, q core.QuerySpec, now time.Time) (*builder, error) {
	q, err := normalize(q, now)
	if err != nil {
		return nil, err
	}
	b := &builder{project: project, q: q}
	if b.filters, err = parseWhere(q.Grain, q.Where); err != nil {
		return nil, err
	}
	if b.order, b.byDelta, b.desc, err = parseOrder(q.Order, q.Measures, q.Compare); err != nil {
		return nil, err
	}
	b.windows = []window{{plan: PlanWindow(q, q.Since, q.Until, now)}}
	if q.Compare != "" {
		since, until, err := compareWindow(q.Compare, q.Since, q.Until)
		if err != nil {
			return nil, err
		}
		b.windows = append(b.windows, window{plan: PlanWindow(q, since, until, now), shift: q.Since.Sub(since)})
	}
	// Every window reads with one set of formulas: the rollup's when each reads the rollup, else the ledger's.
	b.rollup = !slices.ContainsFunc(b.windows, func(w window) bool { return w.plan.Source == SourceRaw })
	if !b.rollup {
		for i := range b.windows {
			b.windows[i].plan = Plan{Source: SourceRaw, Since: b.windows[i].plan.Since, Until: b.windows[i].plan.Until}
		}
	}
	return b, nil
}

// isAfterAggregation reports whether measure m is computed after the SQL (post).
func isAfterAggregation(m string) bool {
	def, _ := measureDef(m)
	return def.AfterAggregation
}

// measureIndex is the index of measure name in each row's Values, or -1 when the query does not ask for it.
func measureIndex(res *core.QueryResult, name string) int {
	i := 0
	for _, c := range res.Columns {
		if c.Kind != columnMeasure {
			continue
		}
		if c.Name == name {
			return i
		}
		i++
	}
	return -1
}

// scope is the Scope of window i, with the comparison window's as Prev when i is 0 and the query compares.
// rows are each window's scanned rows, for Top.
func (b *builder) scope(i int, rows [][]row) (Scope, error) {
	spec := b.q
	w := b.windows[i]
	if i > 0 {
		spec.Since, spec.Until, spec.Compare = w.plan.Since, w.plan.Until, ""
	}
	sc := Scope{Project: b.project, Spec: spec}
	var err error
	if sc.Rows, err = b.postRows(i, &sc.Args); err != nil {
		return Scope{}, err
	}
	for k := range b.q.By {
		sc.Keys = append(sc.Keys, "r.k"+strconv.Itoa(k+1))
	}
	if b.q.Interval != "" {
		sc.Keys = append(sc.Keys, "r.bucket")
	}
	if len(b.q.By) > 0 {
		sc.Top = map[string]bool{}
		for _, r := range rows[i] {
			if !r.other {
				sc.Top[strings.Join(r.queryRow(b.q.Interval != "").Keys, "\x00")] = true
			}
		}
	}
	if i == 0 && len(b.windows) > 1 {
		prev, err := b.scope(1, rows)
		if err != nil {
			return Scope{}, err
		}
		sc.Prev = &prev
	}
	return sc, nil
}

// normalize checks q and fills its defaults. Every error wraps core.ErrInvalid.
func normalize(q core.QuerySpec, now time.Time) (core.QuerySpec, error) {
	bad := func(format string, args ...any) (core.QuerySpec, error) {
		return core.QuerySpec{}, core.Errorf(core.ErrInvalid, format, args...)
	}
	if len(q.Measures) == 0 {
		return bad("measures needs at least one measure")
	}
	for i, m := range q.Measures {
		def, ok := measureDef(m)
		if !ok {
			return bad("unknown measure %q", m)
		}
		if _, ok := measureSQL[m]; !ok && traceMeasureSQL[m] == "" && spanMeasureSQL[m] == "" && !(def.AfterAggregation && postBuilt) {
			return bad("measure %s is not built yet", m)
		}
		if slices.Contains(q.Measures[:i], m) {
			return bad("measure %s is asked twice", m)
		}
	}
	grain, traced, err := traceGrainOf(q)
	if err == nil && !traced {
		grain, err = grainOf(q)
	}
	if err != nil {
		return core.QuerySpec{}, err
	}
	q.Grain = grain

	if len(q.By) > MaxBy {
		return bad("by takes at most two dimensions")
	}
	for i, b := range q.By {
		d, ok := dimensionDef(grain, b)
		switch {
		case !ok && traced:
			return bad("dimension %s is not in the %s grain; its dimensions are: %s", b, grain, strings.Join(breakdowns(grain), ", "))
		case !ok:
			return bad("unknown dimension %q", b)
		case d.FilterOnly:
			return bad("%s is only a filter, not a breakdown", b)
		case slices.Contains(q.By[:i], b):
			return bad("by %s is asked twice", b)
		}
	}

	if _, err := parseWhere(grain, q.Where); err != nil {
		return core.QuerySpec{}, err
	}
	if q.Compare != "" {
		if _, _, err := compareWindow(q.Compare, q.Since, q.Until); err != nil {
			return core.QuerySpec{}, err
		}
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
	if err := checkLimits(q); err != nil {
		return core.QuerySpec{}, err
	}

	measure, _, _, err := parseOrder(q.Order, q.Measures, q.Compare)
	if err != nil {
		return core.QuerySpec{}, err
	}
	if q.Order == "" {
		q.Order = "-" + q.Measures[0]
	} else if isAfterAggregation(measure) {
		return bad("order cannot rank by %s: it is computed after the SQL", measure)
	}

	if q.Limit == 0 {
		q.Limit = defaultLimit
	}

	// Raw is kept for the planner, which then reads the ledger rows (PlanWindow).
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
		def, _ := measureDef(m)
		out = append(out, core.Column{Name: m, Kind: columnMeasure, Unit: def.Unit, Additive: def.Additive})
	}
	return out
}

// windowParams appends project and window i's bounds to args and returns their three placeholders.
func (b *builder) windowParams(i int, args *[]any) (project, since, until string) {
	p := b.windows[i].plan
	*args = append(*args, b.project, p.Since, p.Until)
	n := len(*args)
	return placeholder(n - 2), placeholder(n - 1), placeholder(n)
}

// keyColumns are the key columns of window i over bare ledger columns, as SQL expressions and their aliases:
// each by dimension as its catalog Column cast to text (k1, k2), then, with an interval, the start of the row's
// bucket after the window's shift (bucket). Each is a catalog name or a number, never caller text.
func (b *builder) keyColumns(i int) (exprs, aliases []string) {
	for k, name := range b.q.By {
		d, _ := dimensionDef(b.q.Grain, name)
		exprs, aliases = append(exprs, "("+d.Column+")::text"), append(aliases, "k"+strconv.Itoa(k+1))
	}
	if b.q.Interval != "" {
		at := "started_at"
		if shift := b.windows[i].shift; shift != 0 {
			at += " + interval '" + strconv.FormatInt(shift.Microseconds(), 10) + " microseconds'"
		}
		exprs, aliases = append(exprs, timeBucket(b.q.Interval, at)), append(aliases, "bucket")
	}
	return exprs, aliases
}

// selectKeys is the select list of the key columns of window i, each "<expr> AS <alias>".
func (b *builder) selectKeys(i int) []string {
	exprs, aliases := b.keyColumns(i)
	out := make([]string, len(exprs))
	for k := range exprs {
		out[k] = exprs[k] + " AS " + aliases[k]
	}
	return out
}

// rowSource writes the FROM clause of window i: the rows of project in the window at the query's grain (one per
// attempt, or one per call as grain_calls.go builds them), with the where filters applied, each with every column
// of ledgerColumns (and failed_attempts at the calls grain). keyed adds the key columns (keyColumns). The one
// place a plan picks the relation: a rollup or mixed plan reads rollupSource instead, at either grain, with no
// per-call step. The traces and spans grains read their own tables instead (traceRowSource, spanRowSource). Every
// parameter is appended to args.
func (b *builder) rowSource(i int, keyed bool, args *[]any) (string, error) {
	if b.windows[i].plan.Source != SourceRaw {
		return b.rollupSource(i, keyed, args)
	}
	project, since, until := b.windowParams(i, args)
	var keys []string
	if keyed {
		keys = b.selectKeys(i)
	}
	switch b.q.Grain {
	case core.GrainTraces:
		return traceRowSource(project, since, until, keys, b.filters, args)
	case core.GrainSpans:
		return spanRowSource(project, since, until, keys, b.filters, args)
	}
	cond, err := b.where(args)
	if err != nil {
		return "", err
	}
	if b.q.Grain == core.GrainCalls {
		if cond != "" {
			cond = " WHERE " + cond
		}
		return "(" + callsCTE(project, since, until) + "SELECT " + strings.Join(append([]string{"c.*"}, keys...), ", ") +
			" FROM c" + cond + ")", nil
	}
	if cond != "" {
		cond = " AND " + cond
	}
	return "(SELECT " + strings.Join(append(slices.Clone(ledgerColumns), keys...), ", ") + " FROM calls WHERE project = " + project +
		" AND started_at >= " + since + " AND started_at < " + until + cond + ")", nil
}

// postRows is Scope.Rows of window i: its attempt rows with the filters applied and the key columns; at the calls
// grain, the attempt rows of the calls that pass the filters, each with its call's key columns.
func (b *builder) postRows(i int, args *[]any) (string, error) {
	if b.q.Grain != core.GrainCalls {
		return b.rowSource(i, true, args)
	}
	project, since, until := b.windowParams(i, args)
	cond, err := b.where(args)
	if err != nil {
		return "", err
	}
	if cond != "" {
		cond = " WHERE " + cond
	}
	sel := []string{"w.*"}
	_, aliases := b.keyColumns(i)
	for _, a := range aliases {
		sel = append(sel, "f."+a)
	}
	return "(" + callsCTE(project, since, until) + "SELECT " + strings.Join(sel, ", ") + " FROM w JOIN (SELECT " +
		strings.Join(append([]string{"call_id"}, b.selectKeys(i)...), ", ") + " FROM c" + cond + ") AS f USING (call_id))", nil
}

// where is the condition of the where filters over bare ledger columns, or "" without filters.
func (b *builder) where(args *[]any) (string, error) {
	if len(b.filters) == 0 {
		return "", nil
	}
	return WhereSQL("", b.filters, args)
}

// groupedSQL is the rows statement of window i: the top-N fold with by (topNSQL), else one row per bucket.
func (b *builder) groupedSQL(i int, args *[]any) (string, error) {
	if len(b.q.By) > 0 {
		return b.topNSQL(i, args)
	}
	source, err := b.rowSource(i, true, args)
	if err != nil {
		return "", err
	}
	return "SELECT r.bucket, " + b.measureList() + "\nFROM " + source + " AS r\nGROUP BY 1", nil
}

// row is one scanned row of a grouped statement, before it becomes a core.QueryRow.
type row struct {
	rank   int64     // the top CTE's rank of the row's keys, 1 first; 0 in the folded row and without by
	keys   []string  // the by keys, "_other" each in the folded row; nil without by
	other  bool      // the folded row
	bucket time.Time // the bucket's start; zero without an interval
	values []*float64
	prev   []*float64 // with compare: the comparison window's values; nil without compare
}

// queryRow is r as the answer holds it: its keys, then its bucket in RFC 3339 when withTime, then its values (and
// its previous values with compare).
func (r row) queryRow(withTime bool) core.QueryRow {
	keys := append(make([]string, 0, len(r.keys)+1), r.keys...)
	if withTime {
		keys = append(keys, keyString(r.bucket))
	}
	return core.QueryRow{Keys: keys, Values: r.values, Previous: r.prev}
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

// measureExpr is the SQL of measure m in this query: its rollup formula when the windows read the rollup
// (rollupExpr), else its formula over the ledger rows (measureExpr).
func (b *builder) measureExpr(m string) string {
	if b.rollup {
		return rollupExpr(b.q.Grain, m)
	}
	return measureExpr(b.q.Grain, m)
}

// measureList is the SQL of the query's measures, in order, separated by commas (b.measureExpr of each).
func (b *builder) measureList() string {
	sql := make([]string, len(b.q.Measures))
	for i, m := range b.q.Measures {
		sql[i] = b.measureExpr(m)
	}
	return strings.Join(sql, ", ")
}
