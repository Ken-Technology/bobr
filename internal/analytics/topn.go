// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// The top-N fold: a breakdown keeps the q.Limit keys that rank first by the order measure over the whole window
// (or by its change, ordered by delta), and folds every other key into one row whose keys are all "_other". Every measure of that row is computed over
// its rows in the database, never added up from other rows, so calls counts each of its calls once.

// otherKey is the key of each by column of the folded row.
const otherKey = "_other"

// topNSQL is the rows statement of window i of a query with by. Its rows are each top key (with the time bucket
// when there is an interval), then the folded rest, whose rank and keys come back null. Each row starts with the
// rank the top CTE gave its key (1 first), then the keys and the bucket; the measures follow, in the order of
// q.Measures. q is normalized, so every name in it is the catalog's and no caller text reaches the SQL.
//
// The top CTE ranks the keys of the current window (cur) by the order measure. With compare it ranks the keys of
// both windows: the measure per key in the current window and in the comparison window (prev), joined so that a
// key of either window is ranked (a missing value is 0), by the current value, or ordered by delta by the current
// value minus the previous one. Each window's statement folds by that one top CTE, so _other holds the same keys
// in both windows and a measure of _other is computed over its own rows. The time bucket is never part of the
// top-N key: every bucket of a top key is a row.
func (b *builder) topNSQL(i int, args *[]any) (string, error) {
	q := b.q
	cur, err := b.rowSource(0, true, args)
	if err != nil {
		return "", err
	}
	with := "WITH cur AS " + cur
	compared := len(b.windows) > 1
	if compared {
		prev, err := b.rowSource(1, true, args)
		if err != nil {
			return "", err
		}
		with += ",\nprev AS " + prev
	}
	*args = append(*args, q.Limit)
	limit := placeholder(len(*args))

	keys := make([]string, len(q.By))
	byBytes := make([]string, len(q.By))
	shown := make([]string, len(q.By))
	join := make([]string, len(q.By))
	for k := range q.By {
		key := "k" + strconv.Itoa(k+1)
		keys[k], byBytes[k] = key, byteOrder(key)
		shown[k] = "CASE WHEN top.rank IS NOT NULL THEN r." + key + " END"
		join[k] = "r." + key + " = top." + key
	}
	shown = append([]string{"top.rank"}, shown...)
	if q.Interval != "" {
		shown = append(shown, "r.bucket")
	}
	group := make([]string, len(shown))
	for k := range shown {
		group[k] = strconv.Itoa(k + 1)
	}
	dir := "ASC"
	if b.desc {
		dir = "DESC"
	}
	// A measure post computes has no SQL to rank by: its keys rank by their rows, most first.
	rankBy := measureExpr(q.Grain, b.order)
	if isAfterAggregation(b.order) {
		rankBy, dir = "count(*)::float8", "DESC"
	}
	keyList := strings.Join(keys, ", ")
	var top string
	if compared {
		rank := "coalesce(a.v, 0)"
		if b.byDelta {
			rank += " - coalesce(p.v, 0)"
		}
		top = "top AS (SELECT " + keyList + ", row_number() OVER (ORDER BY " + rank + " " + dir + ", " +
			strings.Join(byBytes, ", ") + ") AS rank\n" +
			"        FROM (SELECT " + keyList + ", " + rankBy + " AS v FROM cur AS r GROUP BY " + keyList + ") AS a\n" +
			"        FULL JOIN (SELECT " + keyList + ", " + rankBy + " AS v FROM prev AS r GROUP BY " + keyList + ") AS p USING (" + keyList + ")\n" +
			"        ORDER BY rank LIMIT " + limit + ")"
	} else {
		top = "top AS (SELECT " + keyList + ", row_number() OVER (ORDER BY " + rankBy + " " + dir + ", " + strings.Join(byBytes, ", ") +
			") AS rank FROM cur AS r GROUP BY " + keyList + "\n" +
			"        ORDER BY rank LIMIT " + limit + ")"
	}
	from := "cur"
	if i == 1 {
		from = "prev"
	}
	return with + ",\n" + top + "\n" +
		"SELECT " + strings.Join(shown, ", ") + ", " + measureList(q.Grain, q.Measures) + "\n" +
		"FROM " + from + " AS r LEFT JOIN top ON " + strings.Join(join, " AND ") + "\n" +
		"GROUP BY " + strings.Join(group, ", "), nil
}

// orderRows sorts rows into the answer's order, in Go rather than trusting the order the SQL returned them in:
// with by, the top keys in the order the top CTE ranked them (its rank: the order measure over the whole window,
// highest first for "-<m>" and lowest first for "<m>", then the keys by bytes), the folded row last; within each
// key, or alone without by, the time buckets ascending.
func orderRows(rows []row) {
	slices.SortStableFunc(rows, func(a, b row) int {
		if a.other != b.other {
			if a.other {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		return a.bucket.Compare(b.bucket)
	})
}
