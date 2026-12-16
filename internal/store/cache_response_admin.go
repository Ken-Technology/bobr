// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The response cache's purge, expiry, size cap and stats. Entries write no change row, except a purge's,
// which is an audited write like a key's.

// expireBatch is the most entries one statement of DeleteExpiredCacheEntries deletes.
const expireBatch = 10000

// purgeWhere is the change row name and the WHERE clause, with its arguments, of the entries f selects in
// project. f must hold exactly one of operation, tenant and all. A tenant selects its own entries and the
// project-scope entries whose source call was the tenant's (source_tenant, kept on the entry, so a source call
// the ledger has not written yet is no gap), so none of its text is left.
func purgeWhere(project string, f core.CachePurgeFilter) (name, where string, args []any, err error) {
	set := 0
	for _, on := range []bool{f.Operation != "", f.Tenant != "", f.All} {
		if on {
			set++
		}
	}
	switch {
	case set != 1:
		return "", "", nil, core.Errorf(core.ErrInvalid, "a purge takes exactly one of operation, tenant or all")
	case f.Operation != "":
		return "operation:" + f.Operation, `project = $1 AND operation = $2`, []any{project, f.Operation}, nil
	case f.Tenant != "":
		return "tenant:" + f.Tenant, `project = $1 AND (scope = $2 OR (scope = '` + core.CacheSharedScope + `' AND source_tenant = $3))`,
			[]any{project, core.CacheScopeOfTenant(f.Tenant), f.Tenant}, nil
	}
	return "all", `project = $1`, []any{project}, nil
}

// heldBack takes the change lock of each project of entries shared (lockTextWrites), then reports which entries may
// not be stored: those of an operation the store holds as sensitive now, and those created at or before the newest
// purge that selects them (its change row's time). Purges and sensitive writes hold that lock exclusively, so an
// answer filled before either is never written after it, whichever process's write-behind buffer held it. The fill
// time is the bobr process's clock and the purge's is Postgres's, so this holds as far as the two clocks agree.
func heldBack(ctx context.Context, tx pgx.Tx, entries []core.CacheEntry) ([]bool, error) {
	projects, ops, tenants, ats := make([]string, len(entries)), make([]string, len(entries)), make([]string, len(entries)),
		make([]time.Time, len(entries))
	for i, e := range entries {
		projects[i], ops[i], tenants[i], ats[i] = e.Project, e.Operation, purgeTenant(e), e.CreatedAt
	}
	if err := lockTextWrites(ctx, tx, projects); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT e.i - 1 FROM unnest($1::text[], $2::text[], $3::text[], $4::timestamptz[]) WITH ORDINALITY AS e(project, operation, tenant, created_at, i)
		WHERE `+sensitiveIn("e.project", "e.operation")+`
			OR EXISTS (SELECT 1 FROM registry_changes p WHERE p.project = e.project AND p.kind = '`+string(core.KindCache)+`'
				AND p.name IN ('all', 'operation:' || e.operation, 'tenant:' || e.tenant) AND p.created_at >= e.created_at)`,
		projects, ops, tenants, ats)
	if err != nil {
		return nil, err
	}
	held := make([]bool, len(entries))
	var i int64
	_, err = pgx.ForEachRow(rows, []any{&i}, func() error {
		held[i] = true
		return nil
	})
	return held, err
}

// purgeTenant is the tenant whose purge selects e, as purgeWhere's tenant filter does: the tenant of its scope, or
// for a project-scope entry the tenant of its source call. "" when no tenant purge selects it.
func purgeTenant(e core.CacheEntry) string {
	if e.Scope == core.CacheSharedScope {
		return e.SourceTenant
	}
	if t, ok := strings.CutPrefix(e.Scope, core.CacheScopeOfTenant("")); ok {
		return t
	}
	return ""
}

// PurgeCacheEntries deletes the project's entries f selects and writes one change row of kind cache in the
// same transaction: its name is operation:<op>, tenant:<tenant> or all, and its after holds the filter and the
// count. A purge that deletes nothing still writes its row, whose time also keeps any process from writing an
// answer filled before it later (heldBack). With dryRun it only counts, and the change is nil.
// A filter that is not exactly one of the three, or an audit with no reason or actor, is ErrInvalid.
func (s *PG) PurgeCacheEntries(ctx context.Context, project string, f core.CachePurgeFilter, dryRun bool, a core.Audit) (deleted int64, change *core.Change, err error) {
	_, where, args, err := purgeWhere(project, f)
	if err != nil {
		return 0, nil, err
	}
	if err := checkAudit(a); err != nil {
		return 0, nil, err
	}
	if dryRun {
		err := s.pool.QueryRow(ctx, `SELECT count(*) FROM response_cache WHERE `+where, args...).Scan(&deleted)
		return deleted, nil, err
	}
	err = s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		deleted, change, err = purgeCacheTx(ctx, tx, project, f, a)
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	return deleted, change, nil
}

// purgeCacheTx is PurgeCacheEntries' write, in tx, which holds the project's change lock: it deletes the entries f
// selects and writes the cache change.
func purgeCacheTx(ctx context.Context, tx pgx.Tx, project string, f core.CachePurgeFilter, a core.Audit) (int64, *core.Change, error) {
	name, where, args, err := purgeWhere(project, f)
	if err != nil {
		return 0, nil, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM response_cache WHERE `+where, args...)
	if err != nil {
		return 0, nil, err
	}
	after, err := json.Marshal(struct {
		Filter  core.CachePurgeFilter `json:"filter"`
		Deleted int64                 `json:"deleted"`
	}{f, tag.RowsAffected()})
	if err != nil {
		return 0, nil, err
	}
	change, err := auditedChange(ctx, tx, project, core.KindCache, name, nil, after, a)
	return tag.RowsAffected(), change, err
}

// DeleteExpiredCacheEntries deletes every entry whose expires_at is before now, in batches of 10,000 so no
// statement holds many rows at once, and returns how many it deleted (on an error, how many before it).
func (s *PG) DeleteExpiredCacheEntries(ctx context.Context, now time.Time) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx, `
			DELETE FROM response_cache WHERE key IN (SELECT key FROM response_cache WHERE expires_at < $1 LIMIT $2)`,
			now, expireBatch)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < expireBatch {
			return total, nil
		}
	}
}

// CacheBytesByProject sums size_bytes per project; a project with no entries is not in the map.
func (s *PG) CacheBytesByProject(ctx context.Context) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT project, sum(size_bytes)::bigint FROM response_cache GROUP BY project`)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	var project string
	var n int64
	_, err = pgx.ForEachRow(rows, []any{&project, &n}, func() error {
		out[project] = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EvictCacheEntries keeps the project's most recently used entries (by last_hit_at, else created_at) whose
// running total of bytes stays within target, and deletes the rest, in one statement. It returns how many
// it deleted.
func (s *PG) EvictCacheEntries(ctx context.Context, project string, target int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH ranked AS (
			SELECT key, sum(size_bytes) OVER (ORDER BY coalesce(last_hit_at, created_at) DESC, key) AS running
			FROM response_cache WHERE project = $1
		)
		DELETE FROM response_cache r USING ranked WHERE r.key = ranked.key AND ranked.running > $2`, project, target)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CacheEntryStats sums the project's entries and bytes per operation, by operation name ("" means every
// operation). It reads what the table holds now, expired entries the sweep has not reached included.
func (s *PG) CacheEntryStats(ctx context.Context, project, operation string) ([]core.CacheEntryStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT operation, count(*), coalesce(sum(size_bytes), 0)::bigint FROM response_cache
		WHERE project = $1 AND ($2::text = '' OR operation = $2)
		GROUP BY operation ORDER BY operation`, project, operation)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CacheEntryStat, error) {
		var e core.CacheEntryStat
		err := row.Scan(&e.Operation, &e.Entries, &e.Bytes)
		return e, err
	})
}

// uuidPattern is the shape of a call id as cache_hit_of holds it. The stats cast cache_hit_of to uuid only
// when it matches, inside a CASE, so Postgres never casts the empty string of a row that is not a hit.
const uuidPattern = `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`

// CacheCallStats counts the project's calls that started in [since, until) by operation, cache status and
// reason, ordered by the three ("" operation means every operation). A call with no operation (refused before
// it named one) is left out: it has no row to show. A call counts once, however many
// attempts it has. On hits it sums saved_usd, and the time saved: the latency of the newest ok attempt of the
// source call minus the hit's own, never below 0 (0 when the source call is not in the ledger).
func (s *PG) CacheCallStats(ctx context.Context, project, operation string, since, until time.Time) ([]core.CacheCallStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.operation, c.cache_status, c.cache_reason,
			count(DISTINCT c.call_id),
			coalesce(sum(c.saved_usd), 0)::float8,
			coalesce(sum(GREATEST(s.latency_ms - c.latency_ms, 0)), 0)::bigint
		FROM calls c
		LEFT JOIN LATERAL (
			SELECT s.latency_ms FROM calls s
			WHERE s.call_id = CASE WHEN c.cache_hit_of ~ '`+uuidPattern+`' THEN c.cache_hit_of::uuid END
				AND s.project = c.project AND s.status = 'ok'
			ORDER BY s.attempt DESC LIMIT 1
		) s ON c.cache_status = 'hit'
		WHERE c.project = $1 AND c.operation <> '' AND ($2::text = '' OR c.operation = $2) AND c.started_at >= $3 AND c.started_at < $4
		GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`, project, operation, since, until)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CacheCallStat, error) {
		var c core.CacheCallStat
		err := row.Scan(&c.Operation, &c.Status, &c.Reason, &c.Calls, &c.SavedUSD, &c.SavedMS)
		return c, err
	})
}
