// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
)

// QueryRunner is (*PG).queryRunner, for the store_test tests of the query's transaction.
func (s *PG) QueryRunner(ctx context.Context) (analytics.Runner, func()) { return s.queryRunner(ctx) }

// QueryGate is (*PG).queryGate, for the store_test test of the queries at once.
func (s *PG) QueryGate() *analytics.Gate { return s.queryGate() }

// SetQueryTimeout sets the statement timeout of queries to d until t ends.
func SetQueryTimeout(t *testing.T, d time.Duration) {
	old := queryTimeout
	queryTimeout = d
	t.Cleanup(func() { queryTimeout = old })
}
