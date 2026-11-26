// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The OpenAI batch methods of the Files part: POST /v1/batches and the routes after it start a job from an
// uploaded file. Task 15 (OpenAI batches) fills these bodies; until then each answers store.ErrNotBuilt.

// CreateBatch starts the draft job of an uploaded file as an OpenAI batch. Task 15 fills it.
func (f *files) CreateBatch(ctx context.Context, p core.Principal, in core.OpenAIBatchCreate, operation string) (*core.OpenAIBatch, error) {
	return nil, store.ErrNotBuilt
}

// GetBatch answers one OpenAI batch. Task 15 fills it.
func (f *files) GetBatch(ctx context.Context, p core.Principal, batchID string) (*core.OpenAIBatch, error) {
	return nil, store.ErrNotBuilt
}

// ListBatches lists OpenAI batches newest first. Task 15 fills it.
func (f *files) ListBatches(ctx context.Context, p core.Principal, after string, limit int) (core.OpenAIBatchList, error) {
	return core.OpenAIBatchList{}, store.ErrNotBuilt
}

// CancelBatch cancels one OpenAI batch. Task 15 fills it.
func (f *files) CancelBatch(ctx context.Context, p core.Principal, batchID string) (*core.OpenAIBatch, error) {
	return nil, store.ErrNotBuilt
}
