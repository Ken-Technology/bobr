// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"io"
)

// The batch workstream's handler parts, and the OpenAI file and batch objects. Each method acts for p: a
// call principal sees only the jobs and files it created (another one's answers an error wrapping
// ErrNotFound); read and above see every job of the project.

// Jobs is the native job API.
type Jobs interface {
	Create(ctx context.Context, p Principal, in BatchJobCreate, o CreateOptions) (job *BatchJob, created bool, err error)
	AddRows(ctx context.Context, p Principal, jobID string, rows []BatchRowIn) (BatchRowsAdded, error)
	Start(ctx context.Context, p Principal, jobID string) (*BatchJob, error)
	Close(ctx context.Context, p Principal, jobID string) (*BatchJob, error)
	Cancel(ctx context.Context, p Principal, jobID, reason string) (*BatchJob, error)
	Get(ctx context.Context, p Principal, jobID string) (*BatchJob, error)
	List(ctx context.Context, p Principal, f JobFilter) (BatchJobPage, error)
	Results(ctx context.Context, p Principal, jobID string, f ResultFilter) (BatchResultPage, error)
}

// CreateOptions are what a create takes besides its body.
type CreateOptions struct {
	IdempotencyKey string // Idempotency-Key; "" for none
	Source         string // JobSourceNative or JobSourceOpenAI; "" means native
}

// JobPlanner answers POST /v1/batch/plan: the plan for rows that are not stored.
type JobPlanner interface {
	Plan(ctx context.Context, p Principal, in BatchJobCreate) (*BatchPlan, error)
}

// JobExplainer answers GET /admin/v1/batch/jobs/{id}/explain.
type JobExplainer interface {
	Explain(ctx context.Context, p Principal, jobID, customID string) (*BatchExplain, error)
}

// BatchTargets answers GET /admin/v1/batch/targets.
type BatchTargets interface {
	Targets(ctx context.Context, project string, f TargetFilter) ([]TargetView, error)
}

// BatchFiles is the OpenAI-compatible surface: files and batches over jobs.
type BatchFiles interface {
	UploadFile(ctx context.Context, p Principal, in FileUpload) (*BatchFile, error)
	GetFile(ctx context.Context, p Principal, fileID string) (*BatchFile, error)
	FileContent(ctx context.Context, p Principal, fileID string, w io.Writer) error
	DeleteFile(ctx context.Context, p Principal, fileID string) error
	CreateBatch(ctx context.Context, p Principal, in OpenAIBatchCreate, operation string) (*OpenAIBatch, error)
	GetBatch(ctx context.Context, p Principal, batchID string) (*OpenAIBatch, error)
	ListBatches(ctx context.Context, p Principal, after string, limit int) (OpenAIBatchList, error)
	CancelBatch(ctx context.Context, p Principal, batchID string) (*OpenAIBatch, error)
}

// FileUpload is one POST /v1/files.
type FileUpload struct {
	Purpose   string // must be "batch"
	Filename  string
	Operation string    // X-Bobr-Operation; "" means the chat route's rule
	Body      io.Reader // the file's bytes, read once, line by line
}

// BatchFile is an OpenAI file object.
type BatchFile struct {
	ID        string `json:"id"`
	Object    string `json:"object"` // "file"
	Bytes     int64  `json:"bytes"`
	CreatedAt int64  `json:"created_at"` // unix seconds
	ExpiresAt *int64 `json:"expires_at,omitempty"`
	Filename  string `json:"filename"`
	Purpose   string `json:"purpose"` // "batch", or "batch_output" for an output or error file
}

// OpenAIBatchCreate is the body of POST /v1/batches.
type OpenAIBatchCreate struct {
	InputFileID      string            `json:"input_file_id"`
	Endpoint         string            `json:"endpoint"`          // "/v1/chat/completions" | "/v1/embeddings"
	CompletionWindow string            `json:"completion_window"` // "24h", or <n>m or <n>h from 5 minutes to 168 hours
	Metadata         map[string]string `json:"metadata,omitempty"`
}

// OpenAIRequestCounts are an OpenAI batch's rows.
type OpenAIRequestCounts struct {
	Total     int64 `json:"total"`
	Completed int64 `json:"completed"`
	Failed    int64 `json:"failed"`
}

// OpenAIBatchBobr is what bobr adds to an OpenAI batch object; the OpenAI client ignores it.
type OpenAIBatchBobr struct {
	JobID         string                `json:"job_id"`
	ByLane        map[string]LaneTotals `json:"by_lane"`
	CostUSD       float64               `json:"cost_usd"`
	SavingsUSD    float64               `json:"savings_usd"`
	SupersededUSD float64               `json:"superseded_usd"`
}

// OpenAIBatch is an OpenAI batch object over a job. Times are unix seconds; null until they happen.
type OpenAIBatch struct {
	ID               string              `json:"id"`     // the job id
	Object           string              `json:"object"` // "batch"
	Endpoint         string              `json:"endpoint"`
	InputFileID      string              `json:"input_file_id"`
	CompletionWindow string              `json:"completion_window"`
	Status           string              `json:"status"` // validating | in_progress | finalizing | completed | expired | cancelling | cancelled
	OutputFileID     *string             `json:"output_file_id"`
	ErrorFileID      *string             `json:"error_file_id"`
	CreatedAt        int64               `json:"created_at"`
	InProgressAt     *int64              `json:"in_progress_at"`
	ExpiresAt        *int64              `json:"expires_at"`
	FinalizingAt     *int64              `json:"finalizing_at"`
	CompletedAt      *int64              `json:"completed_at"`
	FailedAt         *int64              `json:"failed_at"`
	ExpiredAt        *int64              `json:"expired_at"`
	CancellingAt     *int64              `json:"cancelling_at"`
	CancelledAt      *int64              `json:"cancelled_at"`
	RequestCounts    OpenAIRequestCounts `json:"request_counts"`
	Metadata         map[string]string   `json:"metadata"`
	Bobr             OpenAIBatchBobr     `json:"bobr"`
}

// OpenAIBatchList is GET /v1/batches.
type OpenAIBatchList struct {
	Object  string        `json:"object"` // "list"
	Data    []OpenAIBatch `json:"data"`
	FirstID *string       `json:"first_id"`
	LastID  *string       `json:"last_id"`
	HasMore bool          `json:"has_more"`
}
