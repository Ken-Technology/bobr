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
// interval), then the folded rest, whose rank and keys come back null. Each row starts with the rank the top CTE
// gave its key over the whole window (1 first), then the keys and the bucket; the measures follow, in the order of
// q.Measures. q is normalized, so every name in it is the catalog's and no caller text reaches the SQL.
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
		shown[i] = "CASE WHEN top.rank IS NOT NULL THEN r." + k + " END"
		join[i] = "r." + k + " = top." + k
	}
	shown = append([]string{"top.rank"}, shown...)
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
	rank := "row_number() OVER (ORDER BY " + measureSQL[name] + " " + dir + ", " + strings.Join(byBytes, ", ") + ") AS rank"
	return "WITH r AS " + source + ",\n" +
		"top AS (SELECT " + strings.Join(keys, ", ") + ", " + rank + " FROM r GROUP BY " + strings.Join(keys, ", ") + "\n" +
		"        ORDER BY rank LIMIT " + placeholder(len(*args)) + ")\n" +
		"SELECT " + strings.Join(shown, ", ") + ", " + measureList(q.Measures) + "\n" +
		"FROM r LEFT JOIN top ON " + strings.Join(join, " AND ") + "\n" +
		"GROUP BY " + strings.Join(group, ", ")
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
