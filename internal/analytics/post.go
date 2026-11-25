// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// postBuilt turns on the measures marked AfterAggregation. While it is false the builder answers a request for one
// of them "measure <name> is not built yet". Observability task 12 sets it to true when it fills post.
const postBuilt = false

// post computes the measures marked AfterAggregation after the SQL and adds them to res: their columns are in
// res.Columns and their values start at 0 (measureIndex finds each). It may also fill Previous of each row and
// of the totals (sc.Prev is the comparison window); the builder computes Delta after it. Run calls it after the
// main statements whenever a requested measure has AfterAggregation. Not built yet: observability task 12 fills it.
func post(ctx context.Context, sc Scope, run Runner, res *core.QueryResult) error { return nil }
