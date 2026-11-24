// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BatchStore is every store method of the batch workstream. core.Store embeds it under its batch slot,
// so every part reaches these methods through the wrapped store, with no type assertion. Each embedded
// interface belongs to one task, which adds its methods and implements them on *store.PG in its own
// file under internal/store/. A type that implements core.Store in full gets a stub answering
// store.ErrNotBuilt for each method added.
type BatchStore interface {
	BatchJobStore
	BatchSchedulerStore
	BatchStatsStore
	BatchFileStore
	BatchRecoveryStore
	BatchSweepStore
}

// BatchJobStore holds jobs, their rows and their events. Every method pins project in its predicate:
// a job of another project is ErrNotFound. Methods: task 02 (jobs).
type BatchJobStore interface {
	// CreateBatchJob inserts job (its ID, Project, Operation, Source, Spec, Sensitive, CreatedBy,
	// CreatedByKind set; State draft, Open true) with idempotencyKey, and rows as AddBatchRows inserts them, in one
	// transaction. When idempotencyKey is not "" and the same project and creator already have a job
	// with that key, it inserts nothing and answers that job with existing true.
	CreateBatchJob(ctx context.Context, job BatchJob, idempotencyKey string, rows []BatchRow) (out *BatchJob, existing bool, err error)
	// GetBatchJobByKey is the job a creator made with idempotencyKey, or ErrNotFound.
	GetBatchJobByKey(ctx context.Context, project, createdByKind, createdBy, idempotencyKey string) (*BatchJob, error)
	// AddBatchRows adds rows (each with ID, CustomID, Tenant, Entity, Unit, EstInputTokens, Bytes,
	// Sensitive and the sealed Request set) to a job that takes rows: a draft, or a running job whose open is true;
	// else ErrConflict. It locks the job's row (FOR UPDATE), skips a row whose custom_id is in the job
	// or earlier in rows, gives the others the next sequence numbers (counts.total, +1 ...) with state
	// queued, and adds them to counts (total, queued) and bytes, in one transaction. Past maxRows rows
	// or maxBytes bytes in the job it stores nothing and answers ErrInvalid.
	AddBatchRows(ctx context.Context, project, jobID string, rows []BatchRow, maxRows, maxBytes int64) (added, skipped int, err error)
	GetBatchJob(ctx context.Context, project, jobID string) (*BatchJob, error)
	// ListBatchJobs answers jobs newest first (id descending; ids are UUIDv7) and the cursor of the next
	// page ("" on the last). f.Limit 0 means 50.
	ListBatchJobs(ctx context.Context, project string, f JobFilter) ([]BatchJob, string, error)
	// MoveBatchJob moves a job from one state to another by compare-and-set and applies m in the same
	// statement. A job not in from answers ErrConflict "batch job <id> is <state>, not <from>".
	MoveBatchJob(ctx context.Context, project, jobID string, from, to BatchJobState, m JobMove) (*BatchJob, error)
	// BatchResults answers a job's rows in sequence order after f.After, and the cursor of the next page.
	// f.State "" means every terminal state. f.Limit 0 means 1000. A sensitive row in a terminal state
	// is answered with its text once: the same call sets its request and result to NULL, and a row
	// whose text another read took first is answered with Request and Result nil.
	BatchResults(ctx context.Context, project, jobID string, f ResultFilter) ([]BatchRow, string, error)
	AddBatchEvent(ctx context.Context, e BatchEvent) error
	// ListBatchEvents answers a job's events in id order; a job of another project has none.
	ListBatchEvents(ctx context.Context, project, jobID string) ([]BatchEvent, error)
	// BatchUsage is the project's jobs in draft or running, and the bytes of row text its jobs store.
	BatchUsage(ctx context.Context, project string) (activeJobs int, storedBytes int64, err error)
}

// JobMove is what a job state move also writes. A nil field is left as it is.
type JobMove struct {
	Open            *bool
	StartedAt       *time.Time
	EndedAt         *time.Time
	DeadlineAt      *time.Time
	NextTickAt      *time.Time
	ResultsExpireAt *time.Time
	CancelReason    *string
	// CancelRows moves every queued and running row of the job to canceled (error kind canceled,
	// message "the job was canceled") and moves their count to counts.canceled, in the same transaction.
	CancelRows bool
	// DropText sets every row's request to NULL and the job's bytes to 0, in the same transaction.
	DropText bool
}

// BatchSchedulerStore holds what the scheduler moves: leases, chunks and row moves. Methods: task 04
// (scheduler); task 05 (submit and ingest) may add.
type BatchSchedulerStore interface{}
