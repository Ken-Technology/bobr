// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListCacheSlots reads the entries under one base key, pinned to its project and scope, without their answers:
// the slots of an operation that keeps several answers per key. A row whose component hashes do not decode is
// left out of slots and returned in broken, with its key and created_at and without its component hashes: its slot
// reads as free, and the cache counts the row and deletes it as it was listed.
func (s *PG) ListCacheSlots(ctx context.Context, project, scope string, baseKey []byte) (slots, broken []core.CacheEntry, err error) {
	rows, err := s.pool.Query(ctx, `
		SELECT key, base_key, project, scope, operation, variant, parts, size_bytes, source_call_id::text,
			vendor, vendor_model, cost_usd, tokens, latency_ms, created_at, expires_at, hits, last_hit_at
		FROM response_cache WHERE project = $1 AND scope = $2 AND base_key = $3`, project, scope, baseKey)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e core.CacheEntry
		var parts []byte
		if err := rows.Scan(&e.Key, &e.BaseKey, &e.Project, &e.Scope, &e.Operation, &e.Variant, &parts, &e.SizeBytes,
			&e.SourceCallID, &e.Vendor, &e.VendorModel, &e.CostUSD, &e.Tokens, &e.LatencyMS, &e.CreatedAt, &e.ExpiresAt,
			&e.Hits, &e.LastHitAt); err != nil {
			return nil, nil, err
		}
		e.CreatedAt, e.ExpiresAt = e.CreatedAt.UTC(), e.ExpiresAt.UTC()
		if e.LastHitAt != nil {
			at := e.LastHitAt.UTC()
			e.LastHitAt = &at
		}
		if e.Parts, err = core.ParseComponentHashes(parts); err != nil {
			broken = append(broken, e)
			continue
		}
		slots = append(slots, e)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return slots, broken, nil
}
