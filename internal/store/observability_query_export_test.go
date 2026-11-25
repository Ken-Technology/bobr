// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/analytics"
)

// QueryRunner is (*PG).queryRunner, for the store_test tests of the query's transaction.
func (s *PG) QueryRunner(ctx context.Context) (analytics.Runner, func()) { return s.queryRunner(ctx) }
