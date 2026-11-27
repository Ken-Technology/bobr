// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BatchFileRow is one uploaded OpenAI batch input file as stored (a batch_files row). It is never JSON:
// the API answers core.BatchFile. Output and error files are not stored: they are built from the job's
// rows when read.
type BatchFileRow struct {
	ID            string
	Project       string
	CreatedBy     string // key name or user email
	CreatedByKind string // "key" or "user"
	Purpose       string // "batch"
	Filename      string
	Bytes         int64
	JobID         string // the draft job the upload made; "" once that job is deleted
	CreatedAt     time.Time
	ExpiresAt     time.Time
}

// BatchFileStore holds the OpenAI file objects over jobs (the batch_files table), and the job reads and
// writes the OpenAI batch routes need. Every method pins project in its predicate. Methods: task 14
// (OpenAI files).
type BatchFileStore interface {
	// PutBatchFile inserts f.
	PutBatchFile(ctx context.Context, f BatchFileRow) error
	// GetBatchFile and BatchFileByJob answer ErrNotFound for no such file in project.
	GetBatchFile(ctx context.Context, project, id string) (*BatchFileRow, error)
	BatchFileByJob(ctx context.Context, project, jobID string) (*BatchFileRow, error)
	// DeleteBatchFile deletes one file row. ErrNotFound when there is none.
	DeleteBatchFile(ctx context.Context, project, id string) error
	// DeleteDraftJob deletes a draft job with its rows, events and any file naming it, in one transaction.
	// ErrNotFound when there is no such job, ErrConflict when it is no longer a draft (nothing is deleted).
	DeleteDraftJob(ctx context.Context, project, jobID string) error
	// UpdateDraftJob writes job's Operation, Spec, DeadlineAt and Sensitive onto the stored job (job.ID)
	// while it is a draft that still holds read's Operation and DeadlineAt, read being the job as the caller
	// read it (compare-and-set on state and on those two); with Sensitive true it marks every row of the job
	// sensitive in the same transaction. ErrConflict when it is no longer a draft, or another write changed it
	// since read (nothing is written). For task 15.
	UpdateDraftJob(ctx context.Context, project string, read, job BatchJob) error
	// ListOpenAIJobs lists the project's jobs of source "openai" that are not drafts, newest first (by id,
	// a UUID v7), with id below after when after is not "", at most limit. createdBy and createdByKind,
	// when not "", keep only that creator's jobs. Each comes with its input file and expired flag, read in
	// the same query. For task 15.
	ListOpenAIJobs(ctx context.Context, project, createdBy, createdByKind, after string, limit int) ([]OpenAIJob, error)
	// JobHasExpiredRows reports whether any row of a job of project failed with kind expired: one
	// EXISTS query, never a scan of the rows into Go. For task 15.
	JobHasExpiredRows(ctx context.Context, project, jobID string) (bool, error)
}

// OpenAIJob is one job of ListOpenAIJobs with what its batch object needs beside it.
type OpenAIJob struct {
	Job         BatchJob
	InputFileID string // the newest file naming the job, as BatchFileByJob answers it; "" for none
	Expired     bool   // the job is completed and JobHasExpiredRows holds for it
}
