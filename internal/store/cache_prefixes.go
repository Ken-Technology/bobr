// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 07 replaces these stubs.

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PutFingerprints is a stub: it answers ErrNotBuilt until cache task 07 merges.
func (s *PG) PutFingerprints(ctx context.Context, fps []core.Fingerprint) error {
	return ErrNotBuilt
}

// PrefixCalls is a stub: it answers ErrNotBuilt until cache task 07 merges.
func (s *PG) PrefixCalls(ctx context.Context, q core.PrefixQuery) ([]core.PrefixCall, error) {
	return nil, ErrNotBuilt
}

// DeleteFingerprintsBefore is a stub: it answers ErrNotBuilt until cache task 07 merges.
func (s *PG) DeleteFingerprintsBefore(ctx context.Context, project string, before time.Time) (int64, error) {
	return 0, ErrNotBuilt
}

// PromptTokenRatios is a stub: it answers ErrNotBuilt until cache task 07 merges.
func (s *PG) PromptTokenRatios(ctx context.Context, project string, since time.Time) ([]core.PromptTokenRatio, error) {
	return nil, ErrNotBuilt
}
