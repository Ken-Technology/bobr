// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// post computes the measures marked AfterAggregation after the SQL and adds them to res. Not built yet:
// observability task 11 gives it its final signature and task 12 fills it. Nothing calls it yet.
func post(ctx context.Context, run Runner, res *core.QueryResult) error { return nil }
