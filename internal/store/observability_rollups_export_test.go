// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
)

// SetRefreshTimeout sets the statement timeout of each hour's refresh until the returned func restores it.
func SetRefreshTimeout(d time.Duration) (restore func()) {
	old := refreshTimeout
	refreshTimeout = d
	return func() { refreshTimeout = old }
}

// QueryRunner is the Runner of one query of s, the one Query passes analytics.Run, and done, which ends its
// transaction.
func QueryRunner(ctx context.Context, s *PG) (run analytics.Runner, done func()) {
	return s.queryRunner(ctx)
}
