// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TenantKeyStates answers, for each of these tenant key ids that exists, whether it is still live, and for a revoked
// one the live key of the same project, tenant and vendor (a replace's new key), sealed value included, as
// loadTenancy reads it. It is one query: the primary key finds each id, and the partial unique index tenant_keys_live
// finds a revoked key's successor; a live key reads no sealed value. It runs on the key check's own connections
// (keyCheckConns), never the pool's, so ledger writes and slow queries on a small pool never delay a call's check,
// and the check never holds a connection they need.
func (s *PG) TenantKeyStates(ctx context.Context, ids []string) (map[string]core.TenantKeyState, error) {
	rows, _ := s.keys.Query(ctx, `SELECT o.id, o.revoked_at IS NULL,
		n.id, n.project, n.tenant, n.vendor, n.sealed, n.hint, n.privacy, n.verified, n.mode, n.created_at, n.created_by
		FROM tenant_keys o
		LEFT JOIN tenant_keys n ON o.revoked_at IS NOT NULL AND n.revoked_at IS NULL
			AND n.project = o.project AND n.tenant = o.tenant AND n.vendor = o.vendor
		WHERE o.id = ANY($1)`, ids)
	defer rows.Close()
	states := make(map[string]core.TenantKeyState, len(ids))
	for rows.Next() {
		var id string
		var live bool
		var nID, nProject, nTenant, nVendor, nHint, nVerified, nMode, nCreatedBy *string
		var nSealed, nPrivacy []byte
		var nCreatedAt *time.Time
		if err := rows.Scan(&id, &live, &nID, &nProject, &nTenant, &nVendor, &nSealed, &nHint, &nPrivacy, &nVerified,
			&nMode, &nCreatedAt, &nCreatedBy); err != nil {
			return nil, err
		}
		st := core.TenantKeyState{Live: live}
		if nID != nil && len(nSealed) > 0 {
			k := &core.TenantKey{ID: *nID, Project: *nProject, Tenant: *nTenant, Vendor: *nVendor, Sealed: nSealed,
				Hint: *nHint, Verified: *nVerified, Mode: core.TenantKeyMode(*nMode), CreatedAt: nCreatedAt.UTC(), CreatedBy: *nCreatedBy}
			if nPrivacy != nil {
				var p core.VendorPrivacy
				if json.Unmarshal(nPrivacy, &p) == nil {
					k.Privacy = &p
				}
			}
			st.Next = k
		}
		states[id] = st
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return states, nil
}
