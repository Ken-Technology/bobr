// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The response cache's entries (response_cache, an unlogged table). Answers are sealed by the caller; the
// store never sees their text.

// GetCacheEntry reads one entry by key, pinned to its project and scope; ErrNotFound when there is none, and
// ErrInvalid when its component hashes do not decode (the cache deletes such an entry).
func (s *PG) GetCacheEntry(ctx context.Context, project, scope string, key []byte) (*core.CacheEntry, error) {
	var e core.CacheEntry
	var parts []byte
	err := s.pool.QueryRow(ctx, `
		SELECT key, base_key, project, scope, operation, variant, parts, answer, size_bytes, source_call_id::text,
			source_tenant, vendor, vendor_model, cost_usd, tokens, latency_ms, created_at, expires_at, hits, last_hit_at
		FROM response_cache WHERE project = $1 AND scope = $2 AND key = $3`, project, scope, key).Scan(
		&e.Key, &e.BaseKey, &e.Project, &e.Scope, &e.Operation, &e.Variant, &parts, &e.Answer, &e.SizeBytes, &e.SourceCallID,
		&e.SourceTenant, &e.Vendor, &e.VendorModel, &e.CostUSD, &e.Tokens, &e.LatencyMS, &e.CreatedAt, &e.ExpiresAt, &e.Hits, &e.LastHitAt)
	if err != nil {
		return nil, pgError(err, "no cache entry under this key", "")
	}
	if e.Parts, err = core.ParseComponentHashes(parts); err != nil {
		return nil, err
	}
	e.CreatedAt, e.ExpiresAt = e.CreatedAt.UTC(), e.ExpiresAt.UTC()
	if e.LastHitAt != nil {
		at := e.LastHitAt.UTC()
		e.LastHitAt = &at
	}
	return &e, nil
}

// PutCacheEntries inserts or replaces entries by key in one transaction; a replaced entry starts its hits again.
// A sensitive entry is left out, and the error then wraps ErrInvalid and says how many were. An entry the store
// holds back (heldBack: its operation is sensitive now, or a purge that selects it came after it was filled) is left
// out with no error.
func (s *PG) PutCacheEntries(ctx context.Context, entries []core.CacheEntry) error {
	var keep []core.CacheEntry
	left := 0
	for _, e := range entries {
		if e.Sensitive {
			left++
			continue
		}
		keep = append(keep, e)
	}
	if len(keep) > 0 {
		// The projects' locks are taken shared: an entry writes no change row, and it only waits for a registry
		// write or a purge in progress.
		if err := s.writeTx(ctx, nil, func(tx pgx.Tx) error { return putCacheEntries(ctx, tx, keep) }); err != nil {
			return err
		}
	}
	if left > 0 {
		return core.Errorf(core.ErrInvalid, "%d sensitive entries were left out: a sensitive answer is never stored", left)
	}
	return nil
}

// putCacheEntries upserts the entries heldBack lets through, in tx, in one batch.
func putCacheEntries(ctx context.Context, tx pgx.Tx, entries []core.CacheEntry) error {
	held, err := heldBack(ctx, tx, entries)
	if err != nil {
		return err
	}
	b := &pgx.Batch{}
	for i, e := range entries {
		if held[i] {
			continue
		}
		b.Queue(`
			INSERT INTO response_cache (key, base_key, project, scope, operation, variant, parts, answer, size_bytes,
				source_call_id, vendor, vendor_model, cost_usd, tokens, latency_ms, created_at, expires_at, hits, last_hit_at,
				source_tenant)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, 0, NULL, $18)
			ON CONFLICT (key) DO UPDATE SET base_key = EXCLUDED.base_key, project = EXCLUDED.project,
				scope = EXCLUDED.scope, operation = EXCLUDED.operation, variant = EXCLUDED.variant, parts = EXCLUDED.parts,
				answer = EXCLUDED.answer, size_bytes = EXCLUDED.size_bytes, source_call_id = EXCLUDED.source_call_id,
				source_tenant = EXCLUDED.source_tenant, vendor = EXCLUDED.vendor, vendor_model = EXCLUDED.vendor_model, cost_usd = EXCLUDED.cost_usd,
				tokens = EXCLUDED.tokens, latency_ms = EXCLUDED.latency_ms, created_at = EXCLUDED.created_at,
				expires_at = EXCLUDED.expires_at, hits = 0, last_hit_at = NULL`,
			e.Key, e.BaseKey, e.Project, e.Scope, e.Operation, e.Variant, e.Parts.Bytes(), e.Answer, e.SizeBytes,
			e.SourceCallID, e.Vendor, e.VendorModel, e.CostUSD, e.Tokens, e.LatencyMS, e.CreatedAt, e.ExpiresAt, e.SourceTenant)
	}
	if b.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, b).Close()
}

// DeleteCacheEntry deletes one entry of a project; one that is not there is no error. With createdAt set, it deletes
// the entry only while its created_at is createdAt: an answer written over that row since (an upsert sets a new
// created_at) stays.
func (s *PG) DeleteCacheEntry(ctx context.Context, project string, key []byte, createdAt time.Time) error {
	if createdAt.IsZero() {
		_, err := s.pool.Exec(ctx, `DELETE FROM response_cache WHERE project = $1 AND key = $2`, project, key)
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM response_cache WHERE project = $1 AND key = $2 AND created_at = $3`,
		project, key, createdAt)
	return err
}

// AddCacheHits adds hit counts and moves last_hit_at forward, never back, in one statement. A key that is not
// stored is skipped.
func (s *PG) AddCacheHits(ctx context.Context, hits []core.CacheHitCount) error {
	if len(hits) == 0 {
		return nil
	}
	keys, counts, ats := make([][]byte, len(hits)), make([]int64, len(hits)), make([]time.Time, len(hits))
	for i, h := range hits {
		keys[i], counts[i], ats[i] = h.Key, h.Hits, h.LastHitAt
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE response_cache r SET hits = r.hits + v.hits, last_hit_at = GREATEST(COALESCE(r.last_hit_at, v.at), v.at)
		FROM unnest($1::bytea[], $2::bigint[], $3::timestamptz[]) AS v(key, hits, at)
		WHERE r.key = v.key`, keys, counts, ats)
	return err
}
