// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Where a window reads from.
const (
	SourceRaw    = "raw"
	SourceRollup = "rollup"
	SourceMixed  = "mixed"
)

// Plan says where one window of a query reads from.
type Plan struct {
	Source string    // SourceRaw, SourceRollup or SourceMixed
	Since  time.Time // the window
	Until  time.Time
}

// PlanWindow decides how one window of q reads. Not built yet (observability task 13): every window reads raw.
func PlanWindow(q core.QuerySpec, since, until, now time.Time) Plan {
	return Plan{Source: SourceRaw, Since: since, Until: until}
}
