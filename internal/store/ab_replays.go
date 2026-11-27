// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's replays of a phase: one row per eval run that replayed a phase.

// SaveReplay records that run runID replayed a phase (task 18). The table sets started_at.
func (s *PG) SaveReplay(ctx context.Context, project, experiment string, phase int, runID, dataset string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO ab_replays (project, experiment, phase, run_id, dataset) VALUES ($1, $2, $3, $4, $5)`,
		project, experiment, phase, runID, dataset)
	return pgError(err, "", fmt.Sprintf("run %s already replayed a phase", runID))
}

// LatestReplay answers the newest replay of a phase that started at or after since, the phase's start (task 18):
// its run, dataset, start and phase. A replay from before since is one of an earlier experiment of the same name,
// deleted and created again. None answers an error wrapping core.ErrNotFound.
func (s *PG) LatestReplay(ctx context.Context, project, experiment string, phase int, since time.Time) (*core.ReplaySummary, error) {
	var name string
	var r core.ReplaySummary
	err := s.pool.QueryRow(ctx, `SELECT experiment, phase, run_id, dataset, started_at FROM ab_replays
		WHERE project = $1 AND experiment = $2 AND phase = $3 AND started_at >= $4 ORDER BY started_at DESC LIMIT 1`,
		project, experiment, phase, since).
		Scan(&name, &r.Phase, &r.RunID, &r.Dataset, &r.StartedAt)
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("phase %d of experiment %s has no replay", phase, experiment), "")
	}
	return &r, nil
}
