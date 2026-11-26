// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The response cache's reads for explain (cache task 19).

const (
	explainNearestDefault = 50  // NearestCacheEntries' limit of 0 or less
	explainNearestMax     = 500 // the most entries one read gives
)

// NearestCacheEntries reads up to limit entries of one scope, operation and variant, newest first, without their
// answers: limit 0 or less is 50, above 500 is 500. An entry whose component hashes do not decode is skipped.
func (s *PG) NearestCacheEntries(ctx context.Context, project, scope, operation, variant string, limit int) ([]core.CacheEntry, error) {
	switch {
	case limit <= 0:
		limit = explainNearestDefault
	case limit > explainNearestMax:
		limit = explainNearestMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT key, base_key, project, scope, operation, variant, parts, size_bytes, source_call_id::text,
			vendor, vendor_model, cost_usd, tokens, latency_ms, created_at, expires_at, hits, last_hit_at
		FROM response_cache
		WHERE project = $1 AND scope = $2 AND operation = $3 AND variant = $4
		ORDER BY created_at DESC
		LIMIT $5`, project, scope, operation, variant, limit)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.CacheEntry{}
	for rows.Next() {
		var e core.CacheEntry
		var parts []byte
		if err := rows.Scan(&e.Key, &e.BaseKey, &e.Project, &e.Scope, &e.Operation, &e.Variant, &parts, &e.SizeBytes,
			&e.SourceCallID, &e.Vendor, &e.VendorModel, &e.CostUSD, &e.Tokens, &e.LatencyMS, &e.CreatedAt, &e.ExpiresAt,
			&e.Hits, &e.LastHitAt); err != nil {
			return nil, pgError(err, "", "")
		}
		if e.Parts, err = core.ParseComponentHashes(parts); err != nil {
			continue
		}
		e.CreatedAt, e.ExpiresAt = e.CreatedAt.UTC(), e.ExpiresAt.UTC()
		if e.LastHitAt != nil {
			at := e.LastHitAt.UTC()
			e.LastHitAt = &at
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}
