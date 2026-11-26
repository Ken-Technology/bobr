// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Notice delivery: the deliverer takes due notices with a lease and records what each channel answered.

// noticeLease is how long NextNotices holds a notice it took: nobody takes it again until the lease ends, unless
// MarkNotice records it first. A process that stops between taking a notice and recording it delays it at most this long.
const noticeLease = 5 * time.Minute

// NextNotices takes at most limit due notices across every project and leases them until now plus noticeLease, in one
// statement. A notice is due when its delivery is pending and its next attempt is unset or at or before now; the
// earliest come first. Rows another transaction holds are skipped, so two processes never take one notice. limit is 1
// to 100. The notices come back by id.
func (s *PG) NextNotices(ctx context.Context, now time.Time, limit int) ([]core.Notice, error) {
	if limit < 1 || limit > 100 {
		return nil, core.Errorf(core.ErrInvalid, "NextNotices takes a limit of 1 to 100, got %d", limit)
	}
	rows, _ := s.pool.Query(ctx, `UPDATE notices SET next_attempt_at = $2
		WHERE id IN (
			SELECT id FROM notices
			WHERE delivery = 'pending' AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
			ORDER BY next_attempt_at NULLS FIRST, id
			LIMIT $3
			FOR UPDATE SKIP LOCKED)
		RETURNING `+noticeColumns, now, now.Add(noticeLease), limit)
	notices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Notice, error) { return scanNotice(row) })
	if err != nil {
		return nil, err
	}
	slices.SortFunc(notices, func(a, b core.Notice) int { return cmp.Compare(a.ID, b.ID) })
	return notices, nil
}

// MarkNotice records a notice's delivery: its delivery, every channel's delivery (nil is {}) and its next attempt (a
// zero one is null), on the row with n.ID of n.Project. It writes nothing else. A notice that does not exist answers
// an error wrapping ErrNotFound.
func (s *PG) MarkNotice(ctx context.Context, n core.Notice) error {
	deliveries := n.Deliveries
	if deliveries == nil {
		deliveries = map[string]core.NoticeDelivery{}
	}
	raw, err := json.Marshal(deliveries)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE notices SET delivery = $3, deliveries = $4, next_attempt_at = $5
		WHERE project = $1 AND id = $2`, n.Project, n.ID, n.Delivery, raw, timeOrNull(n.NextAttemptAt))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.Errorf(core.ErrNotFound, "notice %d does not exist", n.ID)
	}
	return nil
}
