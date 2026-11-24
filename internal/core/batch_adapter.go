// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BatchItem is one row in a vendor batch.
type BatchItem struct {
	CustomID string        // bobr's own id: "r" + base-36 sequence + "-" + attempt
	Type     OperationType // chat or embedding
	Request  *Request      // chat
	Embed    *EmbedRequest // embedding
}

// BatchResult is one row of a vendor batch's results.
type BatchResult struct {
	CustomID string
	Status   string         // "succeeded" | "errored" | "expired" | "canceled"
	Response *Response      // chat, when succeeded
	Embed    *EmbedResponse // embedding, when succeeded
	Err      *VendorError   // set unless succeeded, classified like a live answer
	Usage    Usage          // what the vendor billed for the row; zero when it billed nothing
}

// VendorBatchRef is a vendor batch: its id and the vendor files it holds.
type VendorBatchRef struct {
	ID    string
	Files []string
}

// VendorBatchStatus is a vendor batch's state.
type VendorBatchStatus struct {
	State               string // "validating" | "running" | "ending" | "ended" | "failed" | "canceling" | "canceled" | "expired"
	Total, Done, Failed int
	Message             string // the vendor's, never request text
}

// BatchAdapter makes the vendor calls of one batch API. Target is a core.Target with APIKey set by the
// scheduler. Every error is a *VendorError, classified like a live answer.
type BatchAdapter interface {
	Name() string           // "openai" | "anthropic"
	Defaults() VendorBatch  // the API's own limits: MaxRows, MaxBytes, WindowHours
	Types() []OperationType // the operation types its encoder table holds
	Submit(ctx context.Context, t Target, vb VendorBatch, chunkID string, items []BatchItem) (VendorBatchRef, error)
	Status(ctx context.Context, t Target, ref VendorBatchRef) (VendorBatchStatus, error)
	Results(ctx context.Context, t Target, ref VendorBatchRef, each func(BatchResult) error) error
	Cancel(ctx context.Context, t Target, ref VendorBatchRef) error
	Find(ctx context.Context, t Target, chunkID string, since time.Time, rows int) (*VendorBatchRef, error)
	Delete(ctx context.Context, t Target, ref VendorBatchRef) error
}
