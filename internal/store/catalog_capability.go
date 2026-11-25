// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The input token percentile, which gate 50 of the planner compares with a candidate's context window.

// InputTokenP99 answers the 99th percentile of the input of the family's production calls since the time given:
// input tokens plus cache reads and writes, since every one of them fills the context window. Production calls
// are trusted gateway rows with no run tag that succeeded; every payer counts, since a tenant's call fails the
// same way. No rows answers 0, which means no limit. It reads only token counts.
func (s *PG) InputTokenP99(ctx context.Context, project, family string, since time.Time) (int64, error) {
	var p99 int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(percentile_disc(0.99) WITHIN GROUP (
			ORDER BY input_tokens + cache_read_tokens + cache_write_tokens + cache_write_long_tokens), 0)
		FROM calls
		WHERE project = $1 AND family = $2 AND started_at >= $3
			AND status = 'ok' AND source = $4 AND run = '' AND trusted`, project, family, since, core.SourceGateway).Scan(&p99)
	return p99, err
}
