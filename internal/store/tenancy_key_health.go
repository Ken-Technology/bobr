// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxHealthIDs is the most key ids one TenantKeyHealth reads.
const maxHealthIDs = 500

// keyHealthSQL reads, for each id in $2, its calls in project $1 since $3: the last successful call and the count
// in one lateral, the last error in another. Each lateral is a range scan of the partial index calls_tenant_key
// (project, tenant_key_id, started_at DESC), which holds only rows with a tenant key id; the term that says the
// id is not empty matches the index's predicate, which is what lets the planner use it, so keep it.
const keyHealthSQL = `
SELECT k.id, h.last_ok, h.calls, e.started_at, e.error_kind
FROM unnest($2::text[]) AS k(id)
LEFT JOIN LATERAL (
    SELECT max(started_at) FILTER (WHERE status = 'ok') AS last_ok, count(*) AS calls
    FROM calls
    WHERE project = $1 AND tenant_key_id = k.id AND tenant_key_id <> '' AND started_at >= $3
) h ON true
LEFT JOIN LATERAL (
    SELECT started_at, error_kind
    FROM calls
    WHERE project = $1 AND tenant_key_id = k.id AND tenant_key_id <> '' AND status = 'error' AND started_at >= $3
    ORDER BY started_at DESC
    LIMIT 1
) e ON true`

// TenantKeyHealth answers what the ledger says about each tenant key in ids: the last successful call, the last
// error (its time and kind; a refused row is not an error) and the number of calls, each over the window from
// since. Every number is over the window, the last success too: unbounded, the last success of a key that never
// succeeded would scan its whole history, while over the window each is a bounded range scan of the partial
// index calls_tenant_key. It is one query over the ids (unnest of a text[] argument). Every id asked gets an
// entry, with Calls30d 0 and nil times when it has no row; a duplicated id gives one. Times are UTC. No ids
// answer an empty map without a query, and more than 500 an ErrInvalid. Nothing on the call path calls it.
func (s *PG) TenantKeyHealth(ctx context.Context, project string, ids []string, since time.Time) (map[string]core.KeyHealth, error) {
	if len(ids) == 0 {
		return map[string]core.KeyHealth{}, nil
	}
	if len(ids) > maxHealthIDs {
		return nil, core.Errorf(core.ErrInvalid, "at most %d key ids at once, not %d", maxHealthIDs, len(ids))
	}
	uniq := slices.Clone(ids)
	slices.Sort(uniq)
	uniq = slices.Compact(uniq)

	out := make(map[string]core.KeyHealth, len(uniq))
	rows, _ := s.pool.Query(ctx, keyHealthSQL, project, uniq, since)
	var (
		id              string
		lastOK, lastErr *time.Time
		calls           int64
		lastErrKind     *string
	)
	_, err := pgx.ForEachRow(rows, []any{&id, &lastOK, &calls, &lastErr, &lastErrKind}, func() error {
		var h core.KeyHealth
		h.Calls30d = calls
		if lastOK != nil {
			t := lastOK.UTC()
			h.LastOKAt = &t
		}
		if lastErr != nil {
			t := lastErr.UTC()
			h.LastErrorAt = &t
		}
		if lastErrKind != nil {
			h.LastErrorKind = core.ErrorKind(*lastErrKind)
		}
		out[id] = h
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
