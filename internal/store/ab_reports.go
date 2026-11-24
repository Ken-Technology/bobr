// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's stored reports and their hourly history. Each method answers ErrNotBuilt until
// task 06 merges. Task 06 replaces each body; keep the exported signatures.

// SaveReport upserts r for its hour (task 06).
func (s *PG) SaveReport(ctx context.Context, project string, r *core.Report) error {
	return ErrNotBuilt
}

// LatestReport answers the newest stored report; experiment "" means any, phase 0 any (task 06).
func (s *PG) LatestReport(ctx context.Context, project, experiment string, phase int) (*core.Report, error) {
	return nil, ErrNotBuilt
}

// ReportHistory answers one metric's hourly points of a phase, oldest first (task 06).
func (s *PG) ReportHistory(ctx context.Context, project, experiment string, phase int, metric string) ([]core.ReportPoint, error) {
	return nil, ErrNotBuilt
}
