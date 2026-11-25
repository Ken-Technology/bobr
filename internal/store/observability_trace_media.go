// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Trace media: the sealed media items of spans' text. Observability task 44 fills them.

// PutMedia stores a media item, or answers the project's copy with the same SHA-256.
func (s *PG) PutMedia(ctx context.Context, m core.TraceMedia, sealed []byte) (string, bool, error) {
	return "", false, ErrNotBuilt
}

// GetMedia answers a media item and its sealed bytes.
func (s *PG) GetMedia(ctx context.Context, project, id string) (core.TraceMedia, []byte, error) {
	return core.TraceMedia{}, nil, ErrNotBuilt
}

// MarkMediaUploaded stores an uploaded media item's sealed bytes and upload time.
func (s *PG) MarkMediaUploaded(ctx context.Context, project, id string, sealed []byte, at time.Time) error {
	return ErrNotBuilt
}
