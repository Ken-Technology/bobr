// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The top-N fold: a breakdown keeps the q.Limit keys that rank first by the order measure over the whole window,
// and folds every other key into one row whose keys are all "_other". Every measure of that row is computed over
// its rows in the database, never added up from other rows, so calls counts each of its calls once.

// otherKey is the key of each by column of the folded row.
const otherKey = "_other"

// topNSQL is the statement of a query with by. Its rows are each top key (with the time bucket when there is an
// interval), then the folded rest, whose keys come back null; the measures follow, in the order of q.Measures.
// q is normalized, so every name in it is the catalog's and no caller text reaches the SQL.
func topNSQL(plan Plan, project string, q core.QuerySpec, args *[]any) string {
	source := rowSource(plan, project, q.Interval, q.By, args)
	*args = append(*args, q.Limit)
	keys := make([]string, len(q.By))
	byBytes := make([]string, len(q.By))
	shown := make([]string, len(q.By))
	join := make([]string, len(q.By))
	for i := range q.By {
		k := "k" + strconv.Itoa(i+1)
		keys[i], byBytes[i] = k, byteOrder(k)
		shown[i] = "CASE WHEN top.hit THEN r." + k + " END"
		join[i] = "r." + k + " = top." + k
	}
	if q.Interval != "" {
		shown = append(shown, "r.bucket")
	}
	group := make([]string, len(shown))
	for i := range shown {
		group[i] = strconv.Itoa(i + 1)
	}
	name, desc := strings.CutPrefix(q.Order, "-")
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	return "WITH r AS " + source + ",\n" +
		"top AS (SELECT " + strings.Join(keys, ", ") + ", true AS hit FROM r GROUP BY " + strings.Join(keys, ", ") + "\n" +
		"        ORDER BY " + measureSQL[name] + " " + dir + ", " + strings.Join(byBytes, ", ") + " LIMIT " + placeholder(len(*args)) + ")\n" +
		"SELECT " + strings.Join(shown, ", ") + ", " + measureList(q.Measures) + "\n" +
		"FROM r LEFT JOIN top ON " + strings.Join(join, " AND ") + "\n" +
		"GROUP BY " + strings.Join(group, ", ")
}

// orderRows sorts rows into the answer's order, in Go rather than trusting the order the SQL returned them in:
// with by, the top keys ranked the way the top CTE ranks them (the order measure, highest first for "-<m>" and
// lowest first for "<m>", then the keys by bytes), the folded row last; within each key, or alone without by,
// the time buckets ascending. With an interval a key's rank is the sum of its buckets' values; for calls, a call
// whose attempts fall in two buckets counts in each, so two keys that nearly tie may swap places, but the set of
// top keys is always the database's.
func orderRows(q core.QuerySpec, rows []row) {
	name, desc := strings.CutPrefix(q.Order, "-")
	at := slices.Index(q.Measures, name)
	rank := map[string]float64{}
	for _, r := range rows {
		if v := r.values[at]; !r.other && v != nil {
			rank[r.group()] += *v
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		if a.other != b.other {
			if a.other {
				return 1
			}
			return -1
		}
		if !a.other {
			c := cmp.Compare(rank[a.group()], rank[b.group()])
			if desc {
				c = -c
			}
			if c != 0 {
				return c
			}
			if c := slices.Compare(a.keys, b.keys); c != 0 {
				return c
			}
		}
		return a.bucket.Compare(b.bucket)
	})
}
