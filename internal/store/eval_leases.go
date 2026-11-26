// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Run leases: a running server run belongs to the process named in its owner while that process renews
// heartbeat_at. Each method is one conditional update, so two processes never both hold a run.

// ClaimRun makes owner the owner of the project's running server run when another owner holds it and
// its heartbeat is older than staleAfter or missing, on the database's clock. claimed is true when it did.
func (s *PG) ClaimRun(ctx context.Context, project, id, owner string, staleAfter time.Duration) (claimed bool, err error) {
	if !core.ValidID(id) {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE eval_runs SET owner = $3, heartbeat_at = now()
		WHERE project = $1 AND id = $2 AND status = 'running' AND executor = 'server' AND owner <> $3
		AND (heartbeat_at IS NULL OR heartbeat_at < now() - make_interval(secs => $4))`,
		project, id, owner, staleAfter.Seconds())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// HeartbeatRun renews owner's lease of the project's running run. held is false when the run is not
// running or another process owns it.
func (s *PG) HeartbeatRun(ctx context.Context, project, id, owner string) (held bool, err error) {
	if !core.ValidID(id) {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE eval_runs SET heartbeat_at = now()
		WHERE project = $1 AND id = $2 AND owner = $3 AND status = 'running'`, project, id, owner)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
