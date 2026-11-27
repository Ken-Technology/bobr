// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The JobExplainer part: why a job ran as it did, read from its chunks, its events and the ledger. It shows each
// event's detail as the step that wrote it did, invents nothing, and reads no row text: events, chunks and ledger
// rows hold none.

// explainMaxEvents and explainMaxChunks are the most events, and the most chunks, an explain reads and answers: the
// oldest. Package-level so tests can lower them.
var explainMaxEvents, explainMaxChunks = 5000, 5000

// explainMaxCalls is the most ledger rows of one row an explain answers.
const explainMaxCalls = 500

// explainEscalations are the kinds of the events that say how a late job spent more or stopped: a vendor batch
// canceled ahead of its deadline, rows moved to a faster lane, and the cost cap reached.
var explainEscalations = []string{"cancel_ahead", "escalated", "budget_exceeded"}

func init() {
	registerPart(func(e *Env, p *api.BatchParts) error {
		p.Explainer = &explainer{deps: e.Deps}
		return nil
	})
}

// explainer answers GET /admin/v1/batch/jobs/{id}/explain.
type explainer struct{ deps Deps }

var _ core.JobExplainer = (*explainer)(nil)

// Explain answers the job p may see (another project's, or another call key's, is not found), its chunks oldest
// first (at most explainMaxChunks), its events oldest first (at most explainMaxEvents), the plan decisions and the
// escalations among them, and with customID that row: its id, its state and its ledger rows in attempt order.
// The store reads no more than the caps; the job's counts still say what happened past them.
func (x *explainer) Explain(ctx context.Context, p core.Principal, jobID, customID string) (*core.BatchExplain, error) {
	st := x.deps.Store
	job, err := st.GetBatchJob(ctx, p.Project, jobID)
	if err != nil {
		return nil, err
	}
	if !visible(p, job) {
		return nil, core.Errorf(core.ErrNotFound, "batch job %s does not exist", jobID)
	}
	chunks, err := st.FirstChunks(ctx, p.Project, job.ID, explainMaxChunks)
	if err != nil {
		return nil, err
	}
	events, err := st.FirstBatchEvents(ctx, p.Project, job.ID, explainMaxEvents)
	if err != nil {
		return nil, err
	}
	out := &core.BatchExplain{Job: *job, Chunks: chunks, Events: events, Plans: []core.BatchEvent{}, Escalations: []core.BatchEvent{}}
	if out.Chunks == nil {
		out.Chunks = []core.BatchChunk{}
	}
	if out.Events == nil {
		out.Events = []core.BatchEvent{}
	}
	for _, e := range out.Events {
		switch {
		case e.Kind == eventPlanned:
			out.Plans = append(out.Plans, e)
		case slices.Contains(explainEscalations, e.Kind):
			out.Escalations = append(out.Escalations, e)
		}
	}
	if customID == "" {
		return out, nil
	}

	rowID, state, expired, err := st.BatchRowRef(ctx, p.Project, job.ID, customID)
	switch {
	case errors.Is(err, core.ErrNotFound) && expired:
		return nil, core.Errorf(core.ErrNotFound, "row %s of job %s is no longer stored: the job's results expired", customID, job.ID)
	case errors.Is(err, core.ErrNotFound):
		return nil, core.Errorf(core.ErrNotFound, "row %s is not in job %s", customID, job.ID)
	case err != nil:
		return nil, err
	}
	calls, _, err := st.ListCalls(ctx, p.Project, core.CallFilter{CallID: rowID, Limit: explainMaxCalls})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(calls, func(a, b core.CallRow) int {
		return cmp.Or(cmp.Compare(a.Attempt, b.Attempt), a.StartedAt.Compare(b.StartedAt))
	})
	// The row as the ledger tells it: every attempt, the lane that tried last, and what its attempts cost.
	row := &core.BatchRowResult{CustomID: customID, State: core.RowState(state), Attempts: make([]core.BatchAttempt, 0, len(calls))}
	for _, c := range calls {
		a := core.BatchAttemptOf(c)
		row.Attempts = append(row.Attempts, a)
		row.Lane = a.Lane
		row.CostUSD += a.CostUSD
	}
	out.CallID, out.Row, out.Calls = rowID, row, calls
	return out, nil
}
