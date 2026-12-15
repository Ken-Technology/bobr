// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The Jobs part: the native job API, checked and acted on for a principal. Nothing here runs a job; a
// started job waits for the scheduler.

func init() {
	registerPart(func(e *Env, p *api.BatchParts) error {
		p.Jobs = &jobs{e: e}
		return nil
	})
}

type jobs struct{ e *Env }

var _ core.Jobs = (*jobs)(nil)

// The bounds of a job's spec and of the text fields of a row.
const (
	minWithin     = 5 * time.Minute
	maxWithin     = 168 * time.Hour
	defaultWithin = 24 * time.Hour
	maxTextField  = 256
)

// The events this part appends.
const (
	eventCreated         = "created"
	eventStarted         = "started"
	eventClosed          = "closed"
	eventCancelRequested = "cancel_requested"
	eventCanceled        = "canceled"
)

// reasonBatchRefused is the cancel reason of a draft whose operation turned no_batch before its start.
const reasonBatchRefused = "batch_refused"

func (j *jobs) Create(ctx context.Context, p core.Principal, in core.BatchJobCreate, o core.CreateOptions) (*core.BatchJob, bool, error) {
	if o.IdempotencyKey != "" {
		// A repeat is answered before any check: no cap it already counts in refuses it.
		job, err := j.e.Store.GetBatchJobByKey(ctx, p.Project, p.Kind, p.Name, o.IdempotencyKey)
		if err == nil {
			return job, false, nil
		}
		if !errors.Is(err, core.ErrNotFound) {
			return nil, false, err
		}
	}
	snap, err := j.e.Registry.Snapshot(p.Project)
	if err != nil {
		return nil, false, err
	}
	in.Spec.Operation = currentOp(snap, in.Spec.Operation)
	op, err := checkSpec(snap, in.Spec, j.e.Clock.Now())
	if err != nil {
		return nil, false, err
	}
	if len(in.Rows) > core.BatchMaxCreateRows {
		return nil, false, core.Errorf(core.ErrInvalid,
			"a create takes at most %d rows; add the rest with POST /v1/batch/jobs/{id}/rows", core.BatchMaxCreateRows)
	}
	if err := checkRows(in.Spec.Operation, op.Type, in.Rows); err != nil {
		return nil, false, err
	}
	if err := j.checkPrivacyNodes(ctx, in.Rows); err != nil {
		return nil, false, err
	}
	jobID := core.NewID()
	rows, err := j.sealRows(jobID, in.Rows)
	if err != nil {
		return nil, false, err
	}
	for i := range rows {
		rows[i].Sensitive = op.Sensitive
	}
	source := cmp.Or(o.Source, core.JobSourceNative)
	job := core.BatchJob{ID: jobID, Project: p.Project, Operation: in.Spec.Operation, State: core.JobDraft, Source: source,
		Spec: in.Spec, Open: true, Sensitive: op.Sensitive, CreatedBy: p.Name, CreatedByKind: p.Kind}
	// The store checks the project's caps under the project's batch lock, so two creates at once never pass one.
	out, existing, err := j.e.Store.CreateBatchJob(ctx, job, o.IdempotencyKey, rows, projectCaps(snap))
	if err != nil {
		return nil, false, err
	}
	if existing { // another create with the key won the race
		return out, false, nil
	}
	j.event(ctx, out.ID, eventCreated, int(out.Counts.Total), map[string]any{"rows": out.Counts.Total, "source": source})
	return out, true, nil
}

func (j *jobs) AddRows(ctx context.Context, p core.Principal, jobID string, in []core.BatchRowIn) (core.BatchRowsAdded, error) {
	job, err := j.load(ctx, p, jobID)
	if err != nil {
		return core.BatchRowsAdded{}, err
	}
	if err := creatorOnly(p, job); err != nil {
		return core.BatchRowsAdded{}, err
	}
	snap, err := j.e.Registry.Snapshot(p.Project)
	if err != nil {
		return core.BatchRowsAdded{}, err
	}
	op, err := registeredOp(snap, job.Operation)
	if err != nil {
		return core.BatchRowsAdded{}, err
	}
	if len(in) > core.BatchMaxAddRows {
		return core.BatchRowsAdded{}, core.Errorf(core.ErrInvalid, "an add takes at most %d rows", core.BatchMaxAddRows)
	}
	if err := checkRows(job.Operation, op.Type, in); err != nil {
		return core.BatchRowsAdded{}, err
	}
	if err := j.checkPrivacyNodes(ctx, in); err != nil {
		return core.BatchRowsAdded{}, err
	}
	rows, err := j.sealRows(job.ID, in)
	if err != nil {
		return core.BatchRowsAdded{}, err
	}
	for i := range rows {
		rows[i].Sensitive = job.Sensitive || op.Sensitive
	}
	// The store checks max_stored_bytes on the rows it keeps, so a retried add of repeats is never refused.
	added, skipped, err := j.e.Store.AddBatchRows(ctx, p.Project, job.ID, rows, core.BatchMaxJobRows, core.BatchMaxJobBytes, projectCaps(snap))
	if err != nil {
		return core.BatchRowsAdded{}, err
	}
	return core.BatchRowsAdded{Added: added, Skipped: skipped}, nil
}

func (j *jobs) Start(ctx context.Context, p core.Principal, jobID string) (*core.BatchJob, error) {
	job, err := j.load(ctx, p, jobID)
	if err != nil {
		return nil, err
	}
	if err := creatorOnly(p, job); err != nil {
		return nil, err
	}
	if job.State != core.JobDraft {
		return nil, core.Errorf(core.ErrConflict, "batch job %s is %s, not a draft", job.ID, job.State)
	}
	if job.Counts.Total == 0 && !job.Spec.Open {
		return nil, core.Errorf(core.ErrInvalid, "batch job %s has no rows: add rows before the start, or create it open", job.ID)
	}
	snap, err := j.e.Registry.Snapshot(p.Project)
	if err != nil {
		return nil, err
	}
	now := j.e.Clock.Now().UTC()
	op, ok := snap.Operations[job.Operation]
	if !ok {
		return nil, opMissing(job.Operation)
	}
	if op.NoBatch {
		// The operation refused batch jobs after the create: the draft ends here and its text goes.
		reason, expire := reasonBatchRefused, resultsExpire(snap, now)
		moved, err := j.e.Store.MoveBatchJob(ctx, p.Project, job.ID, core.JobDraft, core.JobCanceled,
			core.JobMove{CancelRows: true, DropText: true, CancelReason: &reason, EndedAt: &now, ResultsExpireAt: &expire})
		if err != nil {
			return nil, err
		}
		j.event(ctx, job.ID, eventCanceled, int(moved.Counts.Canceled), map[string]string{"reason": reason})
		return nil, opRefused(job.Operation)
	}
	if d := job.Spec.Deadline; d != nil && d.Sub(now) < minWithin {
		return nil, core.Errorf(core.ErrInvalid, "spec.deadline %s is less than 5 minutes away; cancel this job and create another",
			d.UTC().Format(time.RFC3339))
	}
	deadline, err := jobDeadline(job.Spec, now)
	if err != nil {
		return nil, err
	}
	job.DeadlineAt = &deadline // the Capper plans the start's estimate against the deadline the start sets
	if err := j.e.Steps.Capper.AtStart(ctx, j.e.tick(now), job); err != nil {
		return nil, err
	}
	open := job.Spec.Open
	moved, err := j.e.Store.MoveBatchJob(ctx, p.Project, job.ID, core.JobDraft, core.JobRunning,
		core.JobMove{Open: &open, StartedAt: &now, DeadlineAt: &deadline, NextTickAt: &now})
	if err != nil {
		return nil, err
	}
	j.event(ctx, job.ID, eventStarted, 0, map[string]string{"deadline_at": deadline.Format(time.RFC3339)})
	return moved, nil
}

func (j *jobs) Close(ctx context.Context, p core.Principal, jobID string) (*core.BatchJob, error) {
	job, err := j.load(ctx, p, jobID)
	if err != nil {
		return nil, err
	}
	if err := creatorOnly(p, job); err != nil {
		return nil, err
	}
	switch job.State {
	case core.JobDraft:
		return nil, core.Errorf(core.ErrConflict, "batch job %s is a draft: start it or cancel it", job.ID)
	case core.JobCompleted, core.JobCanceled:
		return nil, core.Errorf(core.ErrConflict, "batch job %s already ended: it is %s", job.ID, job.State)
	case core.JobRunning:
		if !job.Open {
			return job, nil
		}
		closed := false
		moved, err := j.e.Store.MoveBatchJob(ctx, p.Project, job.ID, core.JobRunning, core.JobRunning, core.JobMove{Open: &closed})
		if err != nil {
			return nil, err
		}
		j.event(ctx, job.ID, eventClosed, 0, nil)
		return moved, nil
	}
	// A canceling job takes no rows already.
	return job, nil
}

func (j *jobs) Cancel(ctx context.Context, p core.Principal, jobID, reason string) (*core.BatchJob, error) {
	job, err := j.load(ctx, p, jobID)
	if err != nil {
		return nil, err
	}
	if !creator(p, job) && !api.RoleAtLeast(p.Role, core.RoleChange) {
		return nil, core.Errorf(core.ErrNotCreator, "cancelling a batch job another key created needs role change")
	}
	if !isText(reason, maxTextField) {
		return nil, core.Errorf(core.ErrInvalid, "reason must be at most 256 characters of text")
	}
	snap, err := j.e.Registry.Snapshot(p.Project)
	if err != nil {
		return nil, err
	}
	out, err := j.cancel(ctx, snap, job, reason)
	if errors.Is(err, errMoved) {
		// The job moved between the read and the move: apply the rule to its new state, once.
		if job, err = j.e.Store.GetBatchJob(ctx, p.Project, job.ID); err != nil {
			return nil, err
		}
		out, err = j.cancel(ctx, snap, job, reason)
	}
	if errors.Is(err, errMoved) {
		return nil, core.Errorf(core.ErrConflict, "batch job %s moved while it was cancelled; try again", job.ID)
	}
	return out, err
}

// errMoved is a cancel's compare-and-set lost to another move.
var errMoved = errors.New("batch: the job moved")

// cancel applies the cancel rule to job as read. A lost compare-and-set answers errMoved.
func (j *jobs) cancel(ctx context.Context, snap *core.Snapshot, job *core.BatchJob, reason string) (*core.BatchJob, error) {
	now := j.e.Clock.Now().UTC()
	var moved *core.BatchJob
	var err error
	switch job.State {
	case core.JobDraft:
		expire := resultsExpire(snap, now)
		moved, err = j.e.Store.MoveBatchJob(ctx, job.Project, job.ID, core.JobDraft, core.JobCanceled,
			core.JobMove{CancelRows: true, CancelReason: &reason, EndedAt: &now, ResultsExpireAt: &expire})
		if err == nil {
			j.event(ctx, job.ID, eventCanceled, int(moved.Counts.Canceled), map[string]string{"reason": reason})
		}
	case core.JobRunning:
		moved, err = j.e.Store.MoveBatchJob(ctx, job.Project, job.ID, core.JobRunning, core.JobCanceling,
			core.JobMove{CancelReason: &reason, NextTickAt: &now})
		if err == nil {
			j.event(ctx, job.ID, eventCancelRequested, 0, map[string]string{"reason": reason})
		}
	case core.JobCanceling:
		return job, nil
	default:
		return nil, core.Errorf(core.ErrConflict, "batch job %s already ended: it is %s", job.ID, job.State)
	}
	if errors.Is(err, core.ErrConflict) {
		return nil, errMoved
	}
	return moved, err
}

func (j *jobs) Get(ctx context.Context, p core.Principal, jobID string) (*core.BatchJob, error) {
	return j.load(ctx, p, jobID)
}

func (j *jobs) List(ctx context.Context, p core.Principal, f core.JobFilter) (core.BatchJobPage, error) {
	if !api.RoleAtLeast(p.Role, core.RoleRead) {
		f.CreatedBy, f.CreatedByKind = p.Name, p.Kind
	}
	list, next, err := j.e.Store.ListBatchJobs(ctx, p.Project, f)
	if err != nil {
		return core.BatchJobPage{}, err
	}
	if list == nil {
		list = []core.BatchJob{}
	}
	return core.BatchJobPage{Jobs: list, NextCursor: next}, nil
}

func (j *jobs) Results(ctx context.Context, p core.Principal, jobID string, f core.ResultFilter) (core.BatchResultPage, error) {
	job, err := j.load(ctx, p, jobID)
	if err != nil {
		return core.BatchResultPage{}, err
	}
	if err := sensitiveRead(ctx, j.e.Store, p, job); err != nil {
		return core.BatchResultPage{}, err
	}
	// Each answer is opened inside the read: one that does not open rolls back the deletes of the page's
	// sensitive text, so a retry still answers them. So does a row marked sensitive after sensitiveRead looked.
	results := []core.BatchRowResult{}
	_, next, err := j.e.Store.BatchResults(ctx, p.Project, job.ID, f, func(r core.BatchRow) error {
		if r.Sensitive && !creator(p, job) {
			return notCreatorRead(job)
		}
		res, err := j.resultOf(r)
		if err != nil {
			return err
		}
		results = append(results, res)
		return nil
	})
	if err != nil {
		return core.BatchResultPage{}, err
	}
	return core.BatchResultPage{Results: results, NextCursor: next}, nil
}

// resultOf is one stored row as the results route answers it. A succeeded row's sealed result is
// opened; a failed or canceled row carries its error; a sensitive row with no text left (Request and
// Result nil) has TextDeleted true and no answer; Attempts is never nil.
func (j *jobs) resultOf(r core.BatchRow) (core.BatchRowResult, error) {
	res := core.BatchRowResult{CustomID: r.CustomID, State: r.State, Lane: r.Lane, CostUSD: r.CostUSD, Attempts: r.AttemptLog}
	if res.Attempts == nil {
		res.Attempts = []core.BatchAttempt{}
	}
	res.TextDeleted = r.Sensitive && r.Request == nil && r.Result == nil
	switch r.State {
	case core.RowSucceeded:
		if r.Result == nil {
			break
		}
		a, err := j.e.OpenAnswer(r.JobID, r.ID, r.Result)
		if err != nil {
			// Never the text: the open's error names the row id and the box's fixed reason.
			return core.BatchRowResult{}, fmt.Errorf("batch job %s: the result of row %q does not open: %w", r.JobID, r.CustomID, err)
		}
		res.Response, res.Embedding = a.Response, a.Embed
	case core.RowFailed, core.RowCanceled:
		res.Error = &core.BatchRowError{Kind: r.ErrorKind, Message: r.ErrorMessage}
	}
	return res, nil
}

// jobDeadline is the deadline of a job of spec s started at now: spec.deadline, else now plus spec.within, else
// now plus 24 hours. A start sets it, and the plan route plans with it.
func jobDeadline(s core.BatchJobSpec, now time.Time) (time.Time, error) {
	switch {
	case s.Deadline != nil:
		return s.Deadline.UTC(), nil
	case s.Within != "":
		d, err := time.ParseDuration(s.Within)
		if err != nil { // checkSpec refuses it first; a stored spec never gets here
			return time.Time{}, core.Errorf(core.ErrInvalid, "spec.within must be a duration from 5m to 168h, like 24h")
		}
		return now.Add(d), nil
	}
	return now.Add(defaultWithin), nil
}

// checkSpec runs checks 1 to 13 of a create on s, in order, and answers the job's operation.
func checkSpec(snap *core.Snapshot, s core.BatchJobSpec, now time.Time) (core.OperationSpec, error) {
	bad := func(format string, args ...any) (core.OperationSpec, error) {
		return core.OperationSpec{}, core.Errorf(core.ErrInvalid, format, args...)
	}
	if s.Operation == "" {
		return bad("spec.operation is required")
	}
	op, err := registeredOp(snap, s.Operation)
	if err != nil {
		return core.OperationSpec{}, err
	}
	if t := opType(op); t != core.TypeChat && t != core.TypeEmbedding {
		return bad("operation %s is of type %s: a job runs chat or embedding operations", s.Operation, t)
	}
	if s.Within != "" && s.Deadline != nil {
		return bad("set spec.within or spec.deadline, not both")
	}
	if s.Within != "" {
		if d, err := time.ParseDuration(s.Within); err != nil || d < minWithin || d > maxWithin {
			return bad("spec.within must be a duration from 5m to 168h, like 24h")
		}
	}
	if s.Deadline != nil {
		if ahead := s.Deadline.Sub(now); ahead < minWithin || ahead > maxWithin {
			return bad("spec.deadline must be from 5 minutes to 168 hours ahead")
		}
	}
	for i, lane := range s.Lanes {
		switch lane {
		case core.LaneSync, core.LaneFlex, core.LaneBatch:
		default:
			return bad("spec.lanes[%d] must be sync, flex or batch, once each", i)
		}
		for _, before := range s.Lanes[:i] {
			if before == lane {
				return bad("spec.lanes[%d] must be sync, flex or batch, once each", i)
			}
		}
	}
	switch s.Escalate {
	case "", core.EscalateNever, core.EscalateAuto:
	default:
		return bad("spec.escalate must be never or auto")
	}
	if s.MaxCostUSD < 0 {
		return bad("spec.max_cost_usd must be >= 0")
	}
	if s.Escalate == core.EscalateAuto && s.MaxCostUSD <= 0 {
		return bad("escalate auto needs max_cost_usd")
	}
	if s.Confidence != 0 && (s.Confidence < 0.5 || s.Confidence > 0.999) {
		return bad("spec.confidence must be from 0.5 to 0.999")
	}
	for _, n := range []struct {
		name  string
		value int
	}{{"min_chunk_rows", s.MinChunkRows}, {"max_wait_s", s.MaxWaitS}, {"max_concurrency", s.MaxConcurrency}} {
		if n.value < 0 {
			return bad("spec.%s must be >= 0", n.name)
		}
	}
	if !s.Open && (s.MinChunkRows != 0 || s.MaxWaitS != 0) {
		return bad("spec.min_chunk_rows and spec.max_wait_s apply to open jobs only")
	}
	return op, nil
}

// currentOp is the current name of the operation a job names: a former name of a renamed operation is the
// operation it was renamed to, so a job created with it is stored, checked and run under the current name.
func currentOp(snap *core.Snapshot, name string) string {
	cur, _ := snap.CurrentName(core.KindOperation, name)
	return cur
}

// registeredOp is checks 2 and 3: the operation is registered and does not say no_batch.
func registeredOp(snap *core.Snapshot, name string) (core.OperationSpec, error) {
	op, ok := snap.Operations[name]
	if !ok {
		return core.OperationSpec{}, opMissing(name)
	}
	if op.NoBatch {
		return core.OperationSpec{}, opRefused(name)
	}
	op.Type = opType(op)
	return op, nil
}

func opMissing(name string) error {
	return core.Errorf(core.ErrNotFound, "operation %s does not exist: a job's operation must be registered", name)
}

func opRefused(name string) error {
	return core.Errorf(core.ErrBatchRefused, "operation %s refuses batch jobs (no_batch)", name)
}

// opType is the operation's type, chat when it names none.
func opType(op core.OperationSpec) core.OperationType {
	return cmp.Or(op.Type, core.TypeChat)
}

// checkRows runs the row checks of a create or an add; op and typ are the job's operation and its type.
func checkRows(op string, typ core.OperationType, rows []core.BatchRowIn) error {
	for i, r := range rows {
		if r.CustomID == "" || !isText(r.CustomID, maxTextField) {
			return core.Errorf(core.ErrInvalid, "rows[%d].custom_id must be 1 to 256 characters of text", i)
		}
		for _, f := range []struct{ name, value string }{{"tenant", r.Tenant}, {"entity", r.Entity}, {"unit", r.Unit}} {
			if !isText(f.value, maxTextField) {
				return core.Errorf(core.ErrInvalid, "rows[%d].%s must be at most 256 characters of text", i, f.name)
			}
		}
		// The labels are checked before the row keeps the header form: a comma inside one would become more items.
		if err := core.ValidatePrivacyNeed(r.Privacy); err != nil {
			return core.Errorf(core.ErrInvalid, "rows[%d]: %v", i, err)
		}
		if typ == core.TypeEmbedding {
			if r.Embed == nil || len(r.Embed.Input) == 0 || r.Request != nil {
				return core.Errorf(core.ErrInvalid, "rows[%d] needs an embed with at least one input, and no request: operation %s is embedding", i, op)
			}
			continue
		}
		if r.Request == nil || len(r.Request.Messages) == 0 || r.Embed != nil {
			return core.Errorf(core.ErrInvalid, "rows[%d] needs a request with at least one message, and no embed: operation %s is chat", i, op)
		}
	}
	return nil
}

// isText reports whether s is at most max bytes of valid UTF-8 with no control character.
func isText(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// projectCaps are the project's batch.max_running_jobs and batch.max_stored_bytes (check 17), which the store
// checks under the project's batch lock.
func projectCaps(snap *core.Snapshot) core.BatchCaps {
	set := snap.Settings.Batch.Effective()
	return core.BatchCaps{MaxRunningJobs: set.MaxRunningJobs, MaxStoredBytes: set.MaxStoredBytes}
}

// sealRows makes one stored row per row in: a new id, its text sealed for the job and that id, Bytes the
// length of the text as JSON before sealing, and EstInputTokens a quarter of that.
func (j *jobs) sealRows(jobID string, in []core.BatchRowIn) ([]core.BatchRow, error) {
	out := make([]core.BatchRow, len(in))
	for i, r := range in {
		text := RowText{Request: r.Request, Embed: r.Embed}
		plain, err := json.Marshal(text)
		if err != nil {
			return nil, core.Errorf(core.ErrInvalid, "rows[%d] does not encode", i)
		}
		id := core.NewID()
		sealed, err := j.e.SealText(jobID, id, text)
		if err != nil {
			return nil, err
		}
		out[i] = core.BatchRow{JobID: jobID, ID: id, CustomID: r.CustomID, State: core.RowQueued, Tenant: r.Tenant,
			Entity: r.Entity, Unit: r.Unit, Privacy: r.Privacy.String(), EstInputTokens: len(plain) / 4,
			Bytes: int64(len(plain)), Request: sealed}
	}
	return out, nil
}

// creator reports whether p created job.
func creator(p core.Principal, job *core.BatchJob) bool {
	return job.CreatedBy == p.Name && job.CreatedByKind == p.Kind
}

// visible reports whether p may see job: role read and above see every job of the project, a call key only
// its own.
func visible(p core.Principal, job *core.BatchJob) bool {
	return api.RoleAtLeast(p.Role, core.RoleRead) || creator(p, job)
}

// load reads a job p may see; one it may not see is not found, the same as one that does not exist.
func (j *jobs) load(ctx context.Context, p core.Principal, jobID string) (*core.BatchJob, error) {
	job, err := j.e.Store.GetBatchJob(ctx, p.Project, jobID)
	if err != nil {
		return nil, err
	}
	if !visible(p, job) {
		return nil, core.Errorf(core.ErrNotFound, "batch job %s does not exist", jobID)
	}
	return job, nil
}

// creatorOnly refuses an add, a start or a close by anyone but the job's creator.
func creatorOnly(p core.Principal, job *core.BatchJob) error {
	if !creator(p, job) {
		return core.Errorf(core.ErrNotCreator, "only the creator of batch job %s can add rows to it, start it or close it", job.ID)
	}
	return nil
}

// resultsExpire is when the results of a job ended at now expire: the project's results_days later.
func resultsExpire(snap *core.Snapshot, now time.Time) time.Time {
	return now.AddDate(0, 0, snap.Settings.Batch.Effective().ResultsDays)
}

// event appends one event to the job. An error is logged and never fails the request. It is written even when
// the client hangs up after the move it records committed: each move appends its event.
func (j *jobs) event(ctx context.Context, jobID, kind string, rows int, detail any) {
	ctx = context.WithoutCancel(ctx)
	var raw json.RawMessage
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			j.e.Log.Warn("batch: an event detail does not encode", "job", jobID, "kind", kind, "err", err)
		}
		raw = b
	}
	e := core.BatchEvent{JobID: jobID, At: j.e.Clock.Now().UTC(), Kind: kind, Rows: rows, Detail: raw}
	if err := j.e.Store.AddBatchEvent(ctx, e); err != nil {
		j.e.Log.Warn("batch: an event was not written", "job", jobID, "kind", kind, "err", err)
	}
}
