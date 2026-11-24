// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// loadTenancy reads the project's live tenant keys, sealed bytes included, and its stored picks into snap, inside
// LoadSnapshot's read-only transaction, so a call reads neither from the database. It sets the three maps, empty
// when there is nothing. A key's privacy that does not decode is left nil: no claim, which meets no requirement.
func loadTenancy(ctx context.Context, tx pgx.Tx, snap *core.Snapshot) error {
	snap.TenantKeys, snap.TenantKeyIDs, snap.Picks = map[string]core.TenantKey{}, map[string]string{}, map[string]core.Pick{}

	rows, _ := tx.Query(ctx, `SELECT id, project, tenant, vendor, sealed, hint, privacy, verified, mode, created_at, created_by
		FROM tenant_keys WHERE project = $1 AND revoked_at IS NULL`, snap.Project)
	var k core.TenantKey
	var sealed, privacy []byte
	var mode string
	if _, err := pgx.ForEachRow(rows, []any{&k.ID, &k.Project, &k.Tenant, &k.Vendor, &sealed, &k.Hint, &privacy,
		&k.Verified, &mode, &k.CreatedAt, &k.CreatedBy}, func() error {
		key := k
		key.Sealed, key.Mode, key.CreatedAt = slices.Clone(sealed), core.TenantKeyMode(mode), k.CreatedAt.UTC()
		if privacy != nil {
			var p core.VendorPrivacy
			if json.Unmarshal(privacy, &p) == nil {
				key.Privacy = &p
			}
		}
		snap.TenantKeys[key.ID] = key
		snap.TenantKeyIDs[key.Tenant+"\x00"+key.Vendor] = key.ID
		return nil
	}); err != nil {
		return err
	}

	rows, _ = tx.Query(ctx, `SELECT project, operation, group_name, tenant, entity, model, set_at, set_by
		FROM picks WHERE project = $1`, snap.Project)
	var p core.Pick
	if _, err := pgx.ForEachRow(rows, []any{&p.Project, &p.Operation, &p.Group, &p.Tenant, &p.Entity, &p.Model,
		&p.SetAt, &p.SetBy}, func() error {
		pick := p
		pick.SetAt = p.SetAt.UTC()
		snap.Picks[core.PickKey(pick.Operation, pick.Group, pick.Tenant, pick.Entity)] = pick
		return nil
	}); err != nil {
		return err
	}
	return nil
}
