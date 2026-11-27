// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch/plan"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The JobPlanner part: POST /v1/batch/plan. It runs a job create's checks on the body, then the scheduler's own
// resolution, targets, stats, cache reads per lane and Planner step on the rows, which it holds in memory only. It
// stores nothing, asks no admitter, sends nothing to a vendor and keeps no row text, for a sensitive operation too.

func init() {
	registerPart(func(e *Env, p *api.BatchParts) error {
		p.Planner = plannerService{e: e}
		return nil
	})
}

// plannerService answers the plan of rows that are not stored.
type plannerService struct{ e *Env }

var _ core.JobPlanner = plannerService{}

// Plan checks in as a job create does (the spec, the operation registered and not no_batch, each row), with at
// most core.BatchMaxPlanRows rows and each custom_id once; then plans the rows as the scheduler's tick would plan
// them for a job of the spec started now. Row i has sequence number i, its custom_id as the rendezvous key, its
// encoded request as its bytes, no exclusions and no attempts. Each (tenant, entity, unit) group is resolved
// once, a sync resolve; a group whose resolve fails answers an invalid error naming the group.
func (s plannerService) Plan(ctx context.Context, p core.Principal, in core.BatchJobCreate) (*core.BatchPlan, error) {
	if len(in.Rows) > core.BatchMaxPlanRows {
		return nil, core.Errorf(core.ErrInvalid, "at most %d rows in a plan", core.BatchMaxPlanRows)
	}
	t := s.e.tick(time.Time{})
	if t.API == nil {
		return nil, errors.New("batch: a plan needs the server's API, which is not bound yet")
	}
	t.Now = t.clock().Now().UTC() // as a round reads it: the API's clock
	snap, err := t.registry().Snapshot(p.Project)
	if err != nil {
		return nil, err
	}
	op, err := checkSpec(snap, in.Spec, t.Now)
	if err != nil {
		return nil, err
	}
	if err := checkRows(in.Spec.Operation, op.Type, in.Rows); err != nil {
		return nil, err
	}
	deadline, err := jobDeadline(in.Spec, t.Now)
	if err != nil {
		return nil, err
	}
	rows, err := previewRows(in.Rows)
	if err != nil {
		return nil, err
	}
	job := &core.BatchJob{Project: p.Project, Operation: in.Spec.Operation, State: core.JobDraft, Spec: in.Spec,
		Sensitive: op.Sensitive, CreatedBy: p.Name, CreatedByKind: p.Kind, DeadlineAt: &deadline}

	// The targets of every lane, and the planner keeps the rows to the job's lanes: so a target the lanes leave out
	// is noted lane_not_allowed, and sync_equivalent_usd is each group's first sync target even without sync.
	every := *job
	every.Spec.Lanes = nil
	pin, groups, failed, _ := planInput(ctx, t, &every, snap, rows)
	if len(failed) > 0 {
		f := failed[0].Row
		return nil, core.Errorf(core.ErrInvalid, "the rows of tenant %q, entity %q and unit %q do not resolve: %s",
			f.Tenant, f.Entity, f.Unit, failed[0].Message)
	}
	// planInput's cache step skips a job that is not stored: the preview's cache reads come from its own rows.
	lanes := cacheLanes.forPreview(in.Rows, rows)
	for i := range pin.Groups {
		g := &pin.Groups[i]
		g.Targets = lanes.apply(ctx, t, job, groups[groupKey{g.Tenant, g.Entity, g.Unit}].Variant, g.Targets)
	}
	pin.Lanes = jobLanes(job)
	out := previewPlanner(s.e.Steps.Planner).Plan(pin)
	return &out, nil
}

// previewRows are the rows of a plan as the planner reads stored rows: queued, row i with sequence number i and its
// custom_id as its id, its bytes and input estimate measured as sealRows measures them. Each custom_id must be
// unique among the rows: it is the rendezvous key.
func previewRows(in []core.BatchRowIn) ([]core.BatchRow, error) {
	out := make([]core.BatchRow, len(in))
	first := make(map[string]int, len(in))
	for i, r := range in {
		if j, ok := first[r.CustomID]; ok {
			return nil, core.Errorf(core.ErrInvalid, "rows[%d].custom_id is the same as rows[%d].custom_id: each row needs its own", i, j)
		}
		first[r.CustomID] = i
		plain, err := json.Marshal(RowText{Request: r.Request, Embed: r.Embed})
		if err != nil {
			return nil, core.Errorf(core.ErrInvalid, "rows[%d] does not encode", i)
		}
		out[i] = core.BatchRow{Seq: int64(i), ID: r.CustomID, CustomID: r.CustomID, State: core.RowQueued, Tenant: r.Tenant,
			Entity: r.Entity, Unit: r.Unit, EstInputTokens: len(plain) / 4, Bytes: int64(len(plain))}
	}
	return out, nil
}

// previewPlanner is the scheduler's Planner step as a preview runs it. The step's plan.Planner plans with
// StartNow, leaving out the vendor batches that cannot start this tick; a preview sends nothing, so it plans every
// wave. Any other step is used as it is.
func previewPlanner(pl core.Planner) core.Planner {
	if p, ok := pl.(plan.Planner); ok {
		p.StartNow = false
		return p
	}
	return pl
}
