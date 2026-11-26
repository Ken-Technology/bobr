// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/batch/plan"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The cost cap: a job's max_cost_usd is checked at its start, against the plan's estimate, and before each
// escalation, against the cost so far plus what the move adds. A refusal is a money refusal: a
// *core.VendorError of kind budget, which the start route answers 409 budget_exceeded.

func init() { registerStep(func(s *Steps, _ Deps) { s.Capper = capper{} }) }

// capper keeps a job inside its max_cost_usd: at start, and before each escalation of a job with escalate
// auto, which always has one.
type capper struct{}

var _ Capper = capper{}

// capSlack is the rounding slack of every comparison, in USD.
const capSlack = 1e-9

// usd writes v for a message: strconv.FormatFloat(v, 'f', -1, 64).
func usd(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// Start allows the start of job, planned at estUSD: a job with no cap (0) always starts, and one with a cap
// starts while the estimate is at most the cap.
func (capper) Start(job core.BatchJob, estUSD float64) error {
	limit := job.Spec.MaxCostUSD
	if limit <= 0 || estUSD <= limit+capSlack {
		return nil
	}
	return &core.VendorError{Kind: core.ErrBudget,
		Message: "job " + job.ID + " is planned at " + usd(estUSD) + " USD, over its max_cost_usd of " + usd(limit) + " USD"}
}

// Escalate allows a move that adds addUSD to job while its cost so far plus addUSD is at most the cap. A job
// with no cap is refused: escalation never spends without a limit.
func (capper) Escalate(job core.BatchJob, addUSD float64) error {
	limit := job.Spec.MaxCostUSD
	if limit <= 0 {
		return &core.VendorError{Kind: core.ErrBudget, Message: "job " + job.ID + " has no max_cost_usd: escalation needs one"}
	}
	if total := job.CostUSD + addUSD; !(total <= limit+capSlack) { // a NaN total is refused too
		return &core.VendorError{Kind: core.ErrBudget,
			Message: "the move would take job " + job.ID + " to " + usd(total) + " USD, over its max_cost_usd of " + usd(limit) + " USD"}
	}
	return nil
}

// AtStart makes the plan's estimate of the whole job and answers Start. The plan holds every wave, as a preview
// shows it: a vendor batch slot taken now frees later, so no row is priced at nothing for want of one. Past the
// rows one round reads, the job's other queued rows are priced as the rows read are. A job with no cap starts
// without a plan.
func (c capper) AtStart(ctx context.Context, t *Tick, job *core.BatchJob) error {
	if job.Spec.MaxCostUSD <= 0 {
		return nil
	}
	rows, err := t.store().QueuedRows(ctx, job.ID, rowsPerRound)
	if err != nil {
		return err
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	in, _, _, _ := planInput(ctx, t, job, snap, rows)
	planner := t.Env.Steps.Planner
	if p, ok := planner.(plan.Planner); ok {
		p.StartNow = false
		planner = p
	}
	est := planner.Plan(in).EstUSD
	if q := job.Counts.Queued; len(rows) > 0 && q > int64(len(rows)) {
		est *= float64(q) / float64(len(rows))
	}
	return c.Start(*job, est)
}

// BeforeEscalation answers Escalate for a move that adds extraUSD.
func (c capper) BeforeEscalation(_ context.Context, _ *Tick, job *core.BatchJob, extraUSD float64) error {
	return c.Escalate(*job, extraUSD)
}
