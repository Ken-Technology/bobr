// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The OpenAI batch methods of the Files part: POST /v1/batches and the routes after it. A batch is a job of source
// openai: its create starts the draft job an upload made, and every read maps the job to OpenAI's batch object.
// The batch id is the job id. Metadata is checked and never stored: the object answers only the operation back.

// The limits and fixed texts of the batch routes.
const (
	defaultBatchList   = 20
	maxBatchList       = 100
	maxMetadataKeys    = 16
	maxMetadataKey     = 64  // characters
	maxMetadataValue   = 512 // characters
	metaOperation      = "bobr_operation"
	reasonOpenAICancel = "cancelled through the OpenAI batch API"
	msgWindow          = "completion_window must be 24h, or <n>m or <n>h from 5m to 168h"
)

// The OpenAI batch statuses.
const (
	statusValidating = "validating"
	statusInProgress = "in_progress"
	statusFinalizing = "finalizing"
	statusCompleted  = "completed"
	statusExpired    = "expired"
	statusCancelling = "cancelling"
	statusCancelled  = "cancelled"
)

// CreateBatch starts the draft job of an uploaded file as an OpenAI batch. The operation is operation (the
// X-Bobr-Operation header), else metadata.bobr_operation, else the draft's; one that differs from the draft's is
// checked as a job's is before anything changes. The draft's operation and deadline are written while it is still
// the draft this create read, then the jobs part starts it with its own checks. A create that finds the draft written
// by another since its read, or the job started, answers that the file already has its batch.
func (f *files) CreateBatch(ctx context.Context, p core.Principal, in core.OpenAIBatchCreate, operation string) (*core.OpenAIBatch, error) {
	jobs := f.parts.Jobs
	if jobs == nil {
		return nil, store.ErrNotBuilt
	}
	if in.InputFileID == "" {
		return nil, core.Errorf(core.ErrInvalid, "input_file_id is required")
	}
	if in.Endpoint != urlChat && in.Endpoint != urlEmbeddings {
		return nil, core.Errorf(core.ErrInvalid, "endpoint must be %s or %s", urlChat, urlEmbeddings)
	}
	window, err := parseWindow(in.CompletionWindow)
	if err != nil {
		return nil, err
	}
	if err := checkMetadata(in.Metadata); err != nil {
		return nil, err
	}
	file, err := f.inputFile(ctx, p, in.InputFileID)
	if errors.Is(err, core.ErrNotFound) {
		return nil, core.Errorf(core.ErrNotFound, "No such File object: %s", in.InputFileID)
	}
	if err != nil {
		return nil, err
	}
	if file.JobID == "" {
		return nil, core.Errorf(core.ErrConflict, "file %s has no job left to start: upload it again", file.ID)
	}
	job, err := jobs.Get(ctx, p, file.JobID)
	if err != nil {
		return nil, err
	}
	if job.State != core.JobDraft {
		return nil, alreadyStarted(file.ID, job.ID)
	}
	if err := creatorOnly(p, job); err != nil {
		return nil, err
	}
	snap, err := f.e.Registry.Snapshot(p.Project)
	if err != nil {
		return nil, err
	}
	name, op, err := batchOperation(snap, job, operation, in.Metadata[metaOperation])
	if err != nil {
		return nil, err
	}
	if want := endpointOf(op.Type); in.Endpoint != want {
		return nil, core.Errorf(core.ErrInvalid, "endpoint %s does not match operation %s, which is %s: its batches use %s",
			in.Endpoint, name, op.Type, want)
	}
	now := f.e.Clock.Now().UTC()
	deadline := now.Add(window)
	draft := *job
	draft.Operation = name
	draft.Spec.Operation = name
	draft.Spec.Within, draft.Spec.Deadline = formatWindow(window), nil
	draft.DeadlineAt = &deadline
	draft.Sensitive = job.Sensitive || op.Sensitive
	if err := f.e.Store.UpdateDraftJob(ctx, p.Project, *job, draft); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return nil, alreadyStarted(file.ID, job.ID)
		}
		return nil, err
	}
	started, err := jobs.Start(ctx, p, job.ID)
	if errors.Is(err, core.ErrConflict) { // the job left draft since the write: another create started it
		return nil, alreadyStarted(file.ID, job.ID)
	}
	if err != nil {
		return nil, err
	}
	return f.batchObject(ctx, p, *started)
}

// batchOperation picks the operation of a batch over job: header, else meta, else the draft's; a former name of a
// renamed operation is its current name. A changed one must be registered, must not say no_batch, and must be of
// the draft's type, since the rows were decoded for it. It answers the name and the operation, its Type filled.
func batchOperation(snap *core.Snapshot, job *core.BatchJob, header, meta string) (string, core.OperationSpec, error) {
	name := strings.TrimSpace(header)
	if name == "" {
		name = strings.TrimSpace(meta)
	}
	name = currentOp(snap, name)
	if name == "" || name == job.Operation {
		// The draft's own: the start checks again that it takes batch jobs, and cancels a draft whose operation
		// turned no_batch.
		op, ok := snap.Operations[job.Operation]
		if !ok {
			return "", core.OperationSpec{}, opMissing(job.Operation)
		}
		op.Type = opType(op)
		return job.Operation, op, nil
	}
	op, err := registeredOp(snap, name)
	if err != nil {
		return "", core.OperationSpec{}, err
	}
	was, ok := snap.Operations[job.Operation]
	if !ok {
		return "", core.OperationSpec{}, core.Errorf(core.ErrConflict,
			"operation %s, which the file's lines were read for, is no longer registered: upload the file again for %s",
			job.Operation, name)
	}
	if typ := opType(was); op.Type != typ {
		return "", core.OperationSpec{}, core.Errorf(core.ErrInvalid,
			"operation %s is %s, but the file's lines were read for %s, which is %s", name, op.Type, job.Operation, typ)
	}
	return name, op, nil
}

// checkMetadata checks a create's metadata: at most 16 keys, each at most 64 characters, each value at most 512.
func checkMetadata(m map[string]string) error {
	if len(m) > maxMetadataKeys {
		return core.Errorf(core.ErrInvalid, "metadata holds at most %d keys", maxMetadataKeys)
	}
	for k, v := range m {
		if utf8.RuneCountInString(k) > maxMetadataKey {
			return core.Errorf(core.ErrInvalid, "metadata keys are at most %d characters", maxMetadataKey)
		}
		if utf8.RuneCountInString(v) > maxMetadataValue {
			return core.Errorf(core.ErrInvalid, "metadata values are at most %d characters", maxMetadataValue)
		}
	}
	return nil
}

func alreadyStarted(fileID, jobID string) error {
	return core.Errorf(core.ErrConflict, "file %s already has batch %s", fileID, jobID)
}

// GetBatch answers the batch object of a job of source openai p may see.
func (f *files) GetBatch(ctx context.Context, p core.Principal, batchID string) (*core.OpenAIBatch, error) {
	job, err := f.openAIJob(ctx, p, batchID)
	if err != nil {
		return nil, err
	}
	return f.batchObject(ctx, p, *job)
}

// ListBatches lists the batches p may see, newest first: a call key's own, every one of the project for read and
// above. Drafts are not listed. limit 0 means 20.
func (f *files) ListBatches(ctx context.Context, p core.Principal, after string, limit int) (core.OpenAIBatchList, error) {
	if limit == 0 {
		limit = defaultBatchList
	}
	if limit < 1 || limit > maxBatchList {
		return core.OpenAIBatchList{}, core.Errorf(core.ErrInvalid, "limit must be a whole number from 1 to %d", maxBatchList)
	}
	if after != "" && !core.ValidID(after) {
		return core.OpenAIBatchList{}, core.Errorf(core.ErrInvalid, "after must be a batch id")
	}
	by, kind := "", ""
	if !api.RoleAtLeast(p.Role, core.RoleRead) {
		by, kind = p.Name, p.Kind
	}
	jobs, err := f.e.Store.ListOpenAIJobs(ctx, p.Project, by, kind, after, limit+1)
	if err != nil {
		return core.OpenAIBatchList{}, err
	}
	snap, err := f.e.Registry.Snapshot(p.Project)
	if err != nil {
		return core.OpenAIBatchList{}, err
	}
	out := core.OpenAIBatchList{Object: "list", Data: make([]core.OpenAIBatch, 0, min(len(jobs), limit)), HasMore: len(jobs) > limit}
	for _, j := range jobs[:min(len(jobs), limit)] {
		status, err := openAIStatus(j.Job, func() (bool, error) { return j.Expired, nil })
		if err != nil {
			return core.OpenAIBatchList{}, err
		}
		out.Data = append(out.Data, *batchOf(snap, j.Job, status, j.InputFileID))
	}
	if n := len(out.Data); n > 0 {
		first, last := out.Data[0].ID, out.Data[n-1].ID
		out.FirstID, out.LastID = &first, &last
	}
	return out, nil
}

// CancelBatch cancels the job of a batch through the jobs part and answers the batch as it is after the cancel.
func (f *files) CancelBatch(ctx context.Context, p core.Principal, batchID string) (*core.OpenAIBatch, error) {
	job, err := f.openAIJob(ctx, p, batchID)
	if err != nil {
		return nil, err
	}
	moved, err := f.parts.Jobs.Cancel(ctx, p, job.ID, reasonOpenAICancel)
	if err != nil {
		return nil, err
	}
	return f.batchObject(ctx, p, *moved)
}

// openAIJob reads the job of a batch id: a job of source openai p may see. Any other id, a malformed one or a
// native job's included, is not found.
func (f *files) openAIJob(ctx context.Context, p core.Principal, batchID string) (*core.BatchJob, error) {
	jobs := f.parts.Jobs
	if jobs == nil {
		return nil, store.ErrNotBuilt
	}
	job, err := jobs.Get(ctx, p, batchID)
	if errors.Is(err, core.ErrNotFound) || err == nil && job.Source != core.JobSourceOpenAI {
		return nil, core.Errorf(core.ErrNotFound, "No such Batch object: %s", batchID)
	}
	if err != nil {
		return nil, err
	}
	return job, nil
}

// batchObject builds the batch object of a job, reading its status and its input file. The list reads both in its
// own query instead.
func (f *files) batchObject(ctx context.Context, p core.Principal, job core.BatchJob) (*core.OpenAIBatch, error) {
	snap, err := f.e.Registry.Snapshot(p.Project)
	if err != nil {
		return nil, err
	}
	status, err := openAIStatus(job, func() (bool, error) { return f.e.Store.JobHasExpiredRows(ctx, p.Project, job.ID) })
	if err != nil {
		return nil, err
	}
	input := ""
	file, err := f.e.Store.BatchFileByJob(ctx, p.Project, job.ID)
	switch {
	case err == nil:
		input = file.ID
	case !errors.Is(err, core.ErrNotFound):
		return nil, err
	}
	return batchOf(snap, job, status, input), nil
}

// batchOf is the batch object of job, given its OpenAI status and its input file id ("" for none).
func batchOf(snap *core.Snapshot, job core.BatchJob, status, input string) *core.OpenAIBatch {
	output, errs := batchOutputFiles(job)
	byLane := job.ByLane
	if byLane == nil {
		byLane = map[string]core.LaneTotals{}
	}
	b := &core.OpenAIBatch{ID: job.ID, Object: "batch", Endpoint: endpointOf(opType(snap.Operations[job.Operation])),
		InputFileID: input, CompletionWindow: windowOf(job), Status: status, OutputFileID: textOrNull(output),
		ErrorFileID: textOrNull(errs), CreatedAt: job.CreatedAt.Unix(), InProgressAt: unixOrNull(job.StartedAt),
		ExpiresAt:     unixOrNull(job.DeadlineAt),
		RequestCounts: core.OpenAIRequestCounts{Total: job.Counts.Total, Completed: job.Counts.Succeeded, Failed: job.Counts.Failed},
		Metadata:      map[string]string{metaOperation: job.Operation},
		Bobr: core.OpenAIBatchBobr{JobID: job.ID, ByLane: byLane, CostUSD: job.CostUSD, SavingsUSD: job.SavingsUSD,
			SupersededUSD: job.SupersededUSD}}
	switch status {
	case statusCompleted:
		b.CompletedAt = unixOrNull(job.EndedAt)
	case statusExpired:
		b.ExpiredAt = unixOrNull(job.EndedAt)
	case statusCancelled:
		b.CancelledAt = unixOrNull(job.EndedAt)
	}
	return b
}

// parseWindow reads completion_window: "24h", or "<n>m" or "<n>h", n a whole number, 5 minutes to 168 hours.
func parseWindow(s string) (time.Duration, error) {
	bad := core.Errorf(core.ErrInvalid, msgWindow)
	if len(s) < 2 || len(s) > 8 {
		return 0, bad
	}
	digits, unit := s[:len(s)-1], time.Minute
	switch s[len(s)-1] {
	case 'm':
	case 'h':
		unit = time.Hour
	default:
		return 0, bad
	}
	if strings.ContainsFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) {
		return 0, bad
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, bad
	}
	d := time.Duration(n) * unit
	if d < minWithin || d > maxWithin {
		return 0, bad
	}
	return d, nil
}

// windowOf is the completion_window of a job: its deadline minus its start (or its creation, for a draft),
// rounded to the minute, as "<h>h" when a whole number of hours, else "<m>m"; "24h" without a deadline.
func windowOf(job core.BatchJob) string {
	if job.DeadlineAt == nil {
		return formatWindow(defaultWithin)
	}
	from := job.CreatedAt
	if job.StartedAt != nil {
		from = *job.StartedAt
	}
	return formatWindow(job.DeadlineAt.Sub(from).Round(time.Minute))
}

// formatWindow writes a window of whole minutes as "<h>h" when it is a whole number of hours, else "<m>m".
func formatWindow(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

// endpointOf is the batch line url of an operation type: "/v1/embeddings" for embedding, else
// "/v1/chat/completions".
func endpointOf(t core.OperationType) string {
	if t == core.TypeEmbedding {
		return urlEmbeddings
	}
	return urlChat
}

// openAIStatus maps a job to an OpenAI batch status. expired reports whether any row failed with kind
// expired; it is asked only for a completed job.
func openAIStatus(job core.BatchJob, expired func() (bool, error)) (string, error) {
	switch job.State {
	case core.JobDraft:
		return statusValidating, nil
	case core.JobRunning:
		c := job.Counts
		if c.Succeeded+c.Failed+c.Canceled >= c.Total {
			return statusFinalizing, nil
		}
		return statusInProgress, nil
	case core.JobCanceling:
		return statusCancelling, nil
	case core.JobCompleted:
		yes, err := expired()
		if err != nil {
			return "", err
		}
		if yes {
			return statusExpired, nil
		}
		return statusCompleted, nil
	case core.JobCanceled:
		return statusCancelled, nil
	}
	return "", fmt.Errorf("batch job %s is %q, which has no OpenAI batch status", job.ID, job.State)
}

// textOrNull is s, or nil for "".
func textOrNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// unixOrNull is t in unix seconds, or nil for none.
func unixOrNull(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	u := t.Unix()
	return &u
}
