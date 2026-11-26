// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import "github.com/Ken-Technology/bobr/internal/batch/plan"

// The planner (internal/batch/plan) is the scheduler's Planner step, in place of plan v0, which stays the
// default in steps.go. The scheduler sends every chunk it plans at once, so the step plans with StartNow: only
// the vendor batches that can start now, the rows of later waves staying queued for a later tick.
func init() {
	registerStep(func(s *Steps, _ Deps) { s.Planner = plan.Planner{StartNow: true} })
}
