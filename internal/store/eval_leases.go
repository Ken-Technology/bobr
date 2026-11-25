// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// Run leases, built by evals task 11.

// ClaimRun is built by evals task 11.
func (s *PG) ClaimRun(ctx context.Context, project, id, owner string, staleAfter time.Duration) (claimed bool, err error) {
	return false, ErrNotBuilt
}

// HeartbeatRun is built by evals task 11.
func (s *PG) HeartbeatRun(ctx context.Context, project, id, owner string) (held bool, err error) {
	return false, ErrNotBuilt
}
