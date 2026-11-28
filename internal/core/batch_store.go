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
	BatchLateStore
	BatchExecStore
	BatchExplainStore
	BatchCacheStore
}

// BatchJobStore holds jobs, their rows and their events. Every method pins project in its predicate:
// a job of another project is ErrNotFound. Methods: task 02 (jobs).
type BatchJobStore interface {
	// CreateBatchJob inserts job (its ID, Project, Operation, Source, Spec, Sensitive, CreatedBy,
	// CreatedByKind set; State draft, Open true) with idempotencyKey, and rows as AddBatchRows inserts them, in one
	// transaction under the project's batch lock. When idempotencyKey is not "" and the same project and creator
	// already have a job with that key, it inserts nothing and answers that job with existing true, before any cap.
	// Otherwise the project at caps.MaxRunningJobs jobs in draft or running, or rows that would pass
	// caps.MaxStoredBytes, answer ErrConflict and nothing is stored.
	CreateBatchJob(ctx context.Context, job BatchJob, idempotencyKey string, rows []BatchRow, caps BatchCaps) (out *BatchJob, existing bool, err error)
	// GetBatchJobByKey is the job a creator made with idempotencyKey, or ErrNotFound.
	GetBatchJobByKey(ctx context.Context, project, createdByKind, createdBy, idempotencyKey string) (*BatchJob, error)
	// AddBatchRows adds rows (each with ID, CustomID, Tenant, Entity, Unit, EstInputTokens, Bytes,
	// Sensitive and the sealed Request set) to a job that takes rows: a draft, or a running job whose open is true;
	// else ErrConflict. It locks the job's row (FOR UPDATE), skips a row whose custom_id is in the job
	// or earlier in rows, gives the others the next sequence numbers (counts.total, +1 ...) with state
	// queued, and adds them to counts (total, queued) and bytes, in one transaction under the project's batch
	// lock. Past maxRows rows or maxBytes bytes in the job it stores nothing and answers ErrInvalid; rows kept
	// that would pass caps.MaxStoredBytes across the project store nothing and answer ErrConflict. Rows it skips
	// count toward no cap.
	AddBatchRows(ctx context.Context, project, jobID string, rows []BatchRow, maxRows, maxBytes int64, caps BatchCaps) (added, skipped int, err error)
	GetBatchJob(ctx context.Context, project, jobID string) (*BatchJob, error)
	// ListBatchJobs answers jobs newest first (id descending; ids are UUIDv7) and the cursor of the next
	// page ("" on the last). f.Limit 0 means 50.
	ListBatchJobs(ctx context.Context, project string, f JobFilter) ([]BatchJob, string, error)
	// MoveBatchJob moves a job from one state to another by compare-and-set and applies m in the same
	// statement. A job not in from answers ErrConflict "batch job <id> is <state>, not <from>". A move to
	// canceling or canceled also sets open false when m.Open is nil: a cancelled job takes no rows.
	MoveBatchJob(ctx context.Context, project, jobID string, from, to BatchJobState, m JobMove) (*BatchJob, error)
	// BatchResults answers a job's rows in sequence order after f.After, and the cursor of the next page.
	// f.State "" means every terminal state. f.Limit 0 means 1000. A sensitive row in a terminal state
	// is answered with its text once: the same call sets its request and result to NULL and takes the
	// request's bytes off the job's bytes, and a row whose text another read took first is answered with
	// Request and Result nil. open, when not nil, is called on each row of the page, in order, before the
	// call commits: an error from it rolls the deletes back and is answered, so no text goes unread.
	BatchResults(ctx context.Context, project, jobID string, f ResultFilter, open func(BatchRow) error) ([]BatchRow, string, error)
	// BatchSensitiveRows reports whether any row of the job is marked sensitive: one stored or planned while its
	// operation, tenant or project was sensitive, whose text a results read deletes.
	BatchSensitiveRows(ctx context.Context, project, jobID string) (bool, error)
	AddBatchEvent(ctx context.Context, e BatchEvent) error
	// ListBatchEvents answers a job's events in id order; a job of another project has none.
	ListBatchEvents(ctx context.Context, project, jobID string) ([]BatchEvent, error)
	// BatchUsage is the project's jobs in draft or running, and the bytes of row text its jobs store.
	BatchUsage(ctx context.Context, project string) (activeJobs int, storedBytes int64, err error)
}

// BatchCaps are a project's caps that a create and an add check in the store, under the project's batch lock,
// so two at once never pass one together. A zero field checks nothing.
type BatchCaps struct {
	MaxRunningJobs int   // jobs in draft or running: batch.max_running_jobs
	MaxStoredBytes int64 // request text stored across the project's jobs: batch.max_stored_bytes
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

// BatchSchedulerStore holds what the scheduler moves: leases, chunks and row moves. Every move is a
// compare-and-set. Task 05 may add methods.
type BatchSchedulerStore interface {
	// TakeDueJobs leases up to limit jobs in running or canceling whose next_tick_at <= now and whose
	// lease lapsed (lease_until < now or null) or is node's: SELECT ... ORDER BY next_tick_at LIMIT ...
	// FOR UPDATE SKIP LOCKED, then lease_node = node, lease_until = now + lease, in one transaction.
	TakeDueJobs(ctx context.Context, node string, now time.Time, lease time.Duration, limit int) ([]LeasedJob, error)
	// RenewJobLease sets lease_until = now + lease and next_tick_at = next while node holds the lease;
	// false when another node holds it.
	RenewJobLease(ctx context.Context, jobID, node string, now time.Time, lease time.Duration, next time.Time) (bool, error)
	// QueuedRows answers up to limit queued rows of a job in seq order, without Request and Result.
	QueuedRows(ctx context.Context, jobID string, limit int) ([]BatchRow, error)
	// ChunkRows answers a chunk's rows in seq order, with their sealed Request.
	ChunkRows(ctx context.Context, chunkID string) ([]BatchRow, error)
	// CreateChunk inserts c in state planned and moves the rows seqs from queued to running with
	// chunk_id = c.ID and lane = c.Lane, by compare-and-set, updating the job's counts, in one
	// transaction. Rows no longer queued are left out; c.Rows is the number moved. When none moved it
	// inserts nothing and answers nil.
	CreateChunk(ctx context.Context, c BatchChunk, seqs []int64) (*BatchChunk, error)
	// MoveChunk moves a chunk by compare-and-set and applies m; ErrConflict when it is not in from, and
	// ErrNoBatchSlot when m.MaxActive finds no slot free.
	MoveChunk(ctx context.Context, chunkID string, from, to ChunkState, m ChunkMove) (*BatchChunk, error)
	// ListChunks answers a job's chunks in the given states (every state when none), oldest first.
	ListChunks(ctx context.Context, jobID string, states ...ChunkState) ([]BatchChunk, error)
	// TakePollableChunks takes up to limit batch-lane chunks of a job in running or canceling whose
	// next_poll_at <= now and whose poll lease lapsed, and sets poll_lease_until = now + lease. A chunk
	// canceling with error cancel_ahead or budget is not taken: it is escalation's (BatchLateStore.LateChunks).
	TakePollableChunks(ctx context.Context, jobID string, now time.Time, lease time.Duration, limit int) ([]BatchChunk, error)
	// SetChunkPoll sets next_poll_at and poll_every_s, and clears poll_lease_until.
	SetChunkPoll(ctx context.Context, chunkID string, next time.Time, everyS int) error
	// MoveRows applies each move by compare-and-set (WHERE job_id AND seq AND state = From) and updates
	// the job's counts and totals in the same transaction. It answers how many rows moved.
	MoveRows(ctx context.Context, jobID string, moves []RowMove) (int, error)
	// AppendAttempts applies moves as MoveRows does, except that a move whose Attempt is set applies only while
	// the row's attempts are below Attempt.Attempt, so no attempt is appended twice. It answers the seqs of the
	// rows that moved, in seq order. Task 05: the scheduler records each attempt of a batch row through it.
	AppendAttempts(ctx context.Context, jobID string, moves []RowMove) ([]int64, error)
	// AddJobTotals adds d to the job's totals and to totals.by_lane[lane]: money recorded with no row move.
	AddJobTotals(ctx context.Context, jobID, lane string, d LaneTotals) error
	// ActiveChunks counts the project's vendor batches (batch-lane chunks) in planned, submitting, running or
	// canceling, by vendor: a planned chunk is sent in the round that made it, so it holds a max_active slot.
	ActiveChunks(ctx context.Context, project string) (map[string]int, error)
}

// LeasedJob is a job this process now leases. From is the node whose lapsed lease it took over; ""
// when it held none, or held it itself.
type LeasedJob struct {
	Job  BatchJob
	From string
}

// ChunkMove is what a chunk move also writes. A nil field is left as it is.
type ChunkMove struct {
	VendorBatchID     *string
	VendorFiles       []string // nil leaves them
	SubmittedAt       *time.Time
	CancelRequestedAt *time.Time
	EndedAt           *time.Time
	NextPollAt        *time.Time
	PollEveryS        *int
	Counts            *RowCounts
	Error             *string
	// MaxActive, above 0, is the vendor's max_active: the move applies only while fewer of the project's vendor
	// batches on the chunk's vendor are submitting, running or canceling, counted under a lock per project and
	// vendor, so two processes that planned on the last free slot never both send. Else ErrNoBatchSlot, and the
	// chunk stays where it is.
	MaxActive int
}

// ErrNoBatchSlot is what a chunk move with ChunkMove.MaxActive answers when the vendor has no slot free. It is an
// ErrConflict.
var ErrNoBatchSlot = Errorf(ErrConflict, "the vendor has max_active vendor batches in flight")

// RowMove moves one row. Fields set to their zero value are left as they are, except where noted.
type RowMove struct {
	Seq          int64
	From, To     RowState
	FromChunk    string  // set: the move applies only while the row is in this chunk, a compare-and-set on its chunk too
	ChunkID      *string // "" clears it
	Lane         *string
	Exclude      string        // a TargetKey.String() appended to excluded
	Attempt      *BatchAttempt // appended to attempt_log (jsonb ||); attempts + 1; cost_usd + Attempt.CostUSD
	SyncEquivUSD float64       // added to the job's totals with the attempt
	UnpricedLane bool          // the attempt ran on a flex or batch entry with no price: its lane says unpriced_lane
	Result       []byte        // sealed answer; set when not nil
	ErrorKind    ErrorKind     // set, with ErrorMessage, when To is failed or canceled
	ErrorMessage string
	DropText     bool // request = NULL, and the job's bytes less the row's bytes
	Sensitive    bool // sets sensitive = true; false leaves it
}
