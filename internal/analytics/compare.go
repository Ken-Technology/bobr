// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Compare: a query with compare also reads an earlier window over the same keys, and every row gets the earlier
// window's values (Previous) and the change (Delta). Ordering by delta:<measure> ranks the keys by that change.

// Values of QuerySpec.Compare.
const (
	ComparePrevious = "previous"
	CompareWeek     = "week"
)

// compareWindow returns the window a compare reads: "previous" is [since - (until - since), since),
// "week" is [since - 7 days, until - 7 days). Anything else is an error.
func compareWindow(compare string, since, until time.Time) (time.Time, time.Time, error) {
	switch compare {
	case ComparePrevious:
		return since.Add(-until.Sub(since)), since, nil
	case CompareWeek:
		week := 7 * 24 * time.Hour
		return since.Add(-week), until.Add(-week), nil
	}
	return time.Time{}, time.Time{}, core.Errorf(core.ErrInvalid, "compare must be previous or week, got %q", compare)
}

// parseOrder reads order: "<measure>" ascending, "-<measure>" descending (03's rule; keep it),
// "delta:<measure>" by delta, highest first, "-delta:<measure>" by delta, lowest first. A measure not in
// the query, or a delta order without compare, is an error naming it. An empty order is the first measure,
// highest first.
func parseOrder(order string, measures []string, compare string) (measure string, byDelta, desc bool, err error) {
	if order == "" {
		if len(measures) == 0 {
			return "", false, false, core.Errorf(core.ErrInvalid, "measures needs at least one measure")
		}
		return measures[0], false, true, nil
	}
	rest, minus := strings.CutPrefix(order, "-")
	measure, byDelta = strings.CutPrefix(rest, "delta:")
	desc = minus != byDelta // -<m> is highest first; delta:<m> is highest first, -delta:<m> lowest first
	if !slices.Contains(measures, measure) {
		return "", false, false, core.Errorf(core.ErrInvalid, "order names %s, which is not a measure of this query", measure)
	}
	if byDelta && compare == "" {
		return "", false, false, core.Errorf(core.ErrInvalid, "order %s needs compare: a delta is the change against the earlier window", order)
	}
	return measure, byDelta, desc, nil
}

// rowKey is the string rows of two windows are matched by: the by keys and the bucket.
func rowKey(r row) string {
	return strings.Join(r.keys, "\x00") + "\x00" + r.bucket.Format(time.RFC3339Nano)
}

// mergeWindows matches the comparison window's rows to the current window's by their keys and bucket (the
// comparison window's buckets come shifted from the SQL), and gives each row its previous values: 0 where the
// comparison window has no row. A row only in the comparison window is a row of the answer with values 0, ranked
// by the same top CTE. n is the number of measures.
func mergeWindows(cur, prev []row, n int) []row {
	at := make(map[string]int, len(cur))
	out := make([]row, 0, len(cur)+len(prev))
	for _, r := range cur {
		at[rowKey(r)] = len(out)
		r.prev = zeros(n)
		out = append(out, r)
	}
	for _, p := range prev {
		if i, ok := at[rowKey(p)]; ok {
			out[i].prev = p.values
			continue
		}
		p.prev, p.values = p.values, zeros(n)
		out = append(out, p)
	}
	return out
}

// zeros is n values of 0.
func zeros(n int) []*float64 {
	out := make([]*float64, n)
	for i := range out {
		out[i] = new(float64)
	}
	return out
}

// delta is values minus previous, per measure; null where either is null. A measure marked in usd (a sum in USD)
// is rounded to 9 decimals, the decimals its amounts are kept at, so its delta shows no float noise.
func delta(values, previous []*float64, usd []bool) []*float64 {
	out := make([]*float64, len(values))
	for i, v := range values {
		if v != nil && i < len(previous) && previous[i] != nil {
			d := *v - *previous[i]
			if i < len(usd) && usd[i] {
				d = round9(d)
			}
			out[i] = &d
		}
	}
	return out
}

// fillDeltas sets Delta on every row and the totals of a compared result, from Values and Previous.
func fillDeltas(res *core.QueryResult) {
	var usd []bool // per measure: a sum in USD
	for _, c := range res.Columns {
		if c.Kind == columnMeasure {
			usd = append(usd, c.Unit == core.UnitUSD && c.Additive)
		}
	}
	for i := range res.Rows {
		res.Rows[i].Delta = delta(res.Rows[i].Values, res.Rows[i].Previous, usd)
	}
	res.Totals.Delta = delta(res.Totals.Values, res.Totals.Previous, usd)
}
