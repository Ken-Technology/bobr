// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Captures. A later task replaces this file whole.

// PutCapture is not built yet.
func (s *PG) PutCapture(ctx context.Context, c core.Capture, ciphertextRequest, ciphertextResponse []byte) error {
	return ErrNotBuilt
}

// GetCapture is not built yet.
func (s *PG) GetCapture(ctx context.Context, project, callID string) ([]byte, []byte, error) {
	return nil, nil, ErrNotBuilt
}

// DeleteExpiredCaptures is not built yet.
func (s *PG) DeleteExpiredCaptures(ctx context.Context, now time.Time) (int64, error) {
	return 0, ErrNotBuilt
}
