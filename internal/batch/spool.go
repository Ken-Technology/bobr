// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The Spooler step for open jobs. An open job keeps taking rows after its start, often one by one. Its queued
// rows wait to be cut into chunks until there are min_chunk_rows of them or the oldest has waited max_wait_s, so
// they go out as fuller vendor batches, and never past the moment the plan needs them sent. A job that was
// closed, or never open, never waits: its next round cuts every queued row.

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Spooler = spooler{} })
}

// Defaults for a job spec that sets 0.
const (
	defaultMinChunkRows = 1000
	defaultMaxWait      = 300 * time.Second
)

// spoolMargin is the least margin the plan keeps before a deadline: the margin is max(spoolMargin, 5% of the
// time left), so a late answer still has time to be run fast.
const spoolMargin = 30 * time.Second

// spooler holds an open job's queued rows until there are min_chunk_rows of them or the oldest has waited
// max_wait_s, and never past the moment the plan needs them sent.
type spooler struct{}

// Wait builds a SpoolInput (Rows len(queued), Oldest the least UpdatedAt among them, Now t.Now, SendBy
// zero) and answers spoolWait of it.
func (spooler) Wait(t *Tick, job *core.BatchJob, queued []core.BatchRow) bool {
	in := SpoolInput{Job: *job, Rows: len(queued), Now: t.Now}
	for i, r := range queued {
		if i == 0 || r.UpdatedAt.Before(in.Oldest) {
			in.Oldest = r.UpdatedAt
		}
	}
	return spoolWait(in)
}

// SpoolInput is what the rule reads. It is this task's own type, so the rule is table-tested.
type SpoolInput struct {
	Job    core.BatchJob // with Open and Spec
	Rows   int           // queued rows not yet in a chunk
	Oldest time.Time     // when the oldest of them was queued
	SendBy time.Time     // the latest moment the plan needs them sent; zero to compute it from the deadline
	Now    time.Time
}

// spoolWait is the rule: the rows wait only while the job is open, has queued rows, fewer than min_chunk_rows of
// them (at most rowsPerRound, the most a round reads), the oldest has waited less than max_wait_s, and the
// moment the plan needs them sent has not come. A value below 0 in the spec never makes rows wait.
func spoolWait(in SpoolInput) bool {
	if !in.Job.Open || in.Rows <= 0 {
		return false
	}
	if in.Rows >= min(cmp.Or(in.Job.Spec.MinChunkRows, defaultMinChunkRows), rowsPerRound) {
		return false
	}
	if in.Now.Sub(in.Oldest) >= cmp.Or(time.Duration(in.Job.Spec.MaxWaitS)*time.Second, defaultMaxWait) {
		return false
	}
	by := sendBy(in)
	return by.IsZero() || in.Now.Before(by)
}

// sendBy is in.SendBy, else the job's deadline minus max(30 s, 5% of the time left), else zero.
func sendBy(in SpoolInput) time.Time {
	if !in.SendBy.IsZero() {
		return in.SendBy
	}
	if in.Job.DeadlineAt == nil {
		return time.Time{}
	}
	left := in.Job.DeadlineAt.Sub(in.Now)
	return in.Job.DeadlineAt.Add(-max(spoolMargin, left/20))
}
