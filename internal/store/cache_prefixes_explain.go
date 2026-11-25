// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 19 replaces these stubs.

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// GetFingerprint is a stub: it answers ErrNotBuilt until cache task 19 merges.
func (s *PG) GetFingerprint(ctx context.Context, project, callID string) (*core.PrefixCall, error) {
	return nil, ErrNotBuilt
}

// PreviousPrefixCalls is a stub: it answers ErrNotBuilt until cache task 19 merges.
func (s *PG) PreviousPrefixCalls(ctx context.Context, project, operation string, before time.Time, limit int) ([]core.PrefixCall, error) {
	return nil, ErrNotBuilt
}
