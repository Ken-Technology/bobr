// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import "strings"

// measureSQL is the SQL of each measure this package builds, over the rows aliased r at the attempts grain.
// Each yields float8, never null. A catalog measure missing here answers "not built yet".
var measureSQL = map[string]string{
	"calls":    "count(DISTINCT r.call_id)::float8",
	"attempts": "count(*)::float8",
	"errors":   "(count(*) FILTER (WHERE r.status <> 'ok'))::float8",
	"cost_usd": "coalesce(sum(r.cost_usd), 0)::float8",
}

// measureColumns are the columns of the calls table the row source selects for the measures, beside the keys.
// A measure added to measureSQL adds the columns it reads here.
var measureColumns = []string{"call_id", "status", "cost_usd"}

// measureList is the SQL of the measures, in order, separated by commas.
func measureList(measures []string) string {
	sql := make([]string, len(measures))
	for i, m := range measures {
		sql[i] = measureSQL[m]
	}
	return strings.Join(sql, ", ")
}
