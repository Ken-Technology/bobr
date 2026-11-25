// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Billing holds: a vendor key that answered that its account has no money is skipped until held_until.
// The gateway sets a hold as runtime state, with no change row; an admin's release is an audited change
// of kind hold.

// maxHoldKeyID is the longest key id a hold takes.
const maxHoldKeyID = core.MaxBucketValue

const holdColumns = `project, vendor, key_id, reason, held_until, set_at`

func scanHold(row pgx.Row) (core.VendorHold, error) {
	var h core.VendorHold
	err := row.Scan(&h.Project, &h.Vendor, &h.KeyID, &h.Reason, &h.HeldUntil, &h.SetAt)
	return h, err
}

// SetHold inserts or replaces the hold of (h.Project, h.Vendor, h.KeyID) with h's reason and held_until.
// SetAt zero means now(). It writes no change row: a hold the gateway sets is runtime state.
func (s *PG) SetHold(ctx context.Context, h core.VendorHold) error {
	switch {
	case h.Project == "":
		return core.Errorf(core.ErrInvalid, "a hold needs a project")
	case h.Vendor == "":
		return core.Errorf(core.ErrInvalid, "a hold needs a vendor")
	case utf8.RuneCountInString(h.KeyID) > maxHoldKeyID:
		return core.Errorf(core.ErrInvalid, "a hold's key id must be at most %d characters", maxHoldKeyID)
	case h.HeldUntil.IsZero():
		return core.Errorf(core.ErrInvalid, "a hold needs held_until")
	}
	var setAt any
	if !h.SetAt.IsZero() {
		setAt = h.SetAt
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO vendor_holds (`+holdColumns+`)
		VALUES ($1, $2, $3, $4, $5, coalesce($6, now()))
		ON CONFLICT (project, vendor, key_id) DO UPDATE
		SET reason = EXCLUDED.reason, held_until = EXCLUDED.held_until, set_at = EXCLUDED.set_at`,
		h.Project, h.Vendor, h.KeyID, h.Reason, h.HeldUntil, setAt)
	return err
}

// Holds answers every project's holds whose held_until is after now(), sorted by project, vendor, key id.
func (s *PG) Holds(ctx context.Context) ([]core.VendorHold, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+holdColumns+` FROM vendor_holds
		WHERE held_until > now() ORDER BY project COLLATE "C", vendor COLLATE "C", key_id COLLATE "C"`)
	holds, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.VendorHold, error) { return scanHold(row) })
	if err != nil {
		return nil, err
	}
	if holds == nil {
		holds = []core.VendorHold{}
	}
	return holds, nil
}

// ReleaseHold deletes the live hold of exactly (project, r.Vendor, r.KeyID) and writes one change row of
// kind hold, named r.Vendor, with the hold in Before. No live hold answers core.ErrNotFound. A dry run
// answers the change with ID 0 and deletes nothing.
func (s *PG) ReleaseHold(ctx context.Context, project string, r core.HoldRelease, a core.Audit, dryRun bool) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	if r.Vendor == "" {
		return nil, core.Errorf(core.ErrInvalid, "a release needs a vendor")
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		h, err := scanHold(tx.QueryRow(ctx, `DELETE FROM vendor_holds
			WHERE project = $1 AND vendor = $2 AND key_id = $3 AND held_until > now()
			RETURNING `+holdColumns, project, r.Vendor, r.KeyID))
		if errors.Is(err, pgx.ErrNoRows) {
			if r.KeyID != "" {
				return core.Errorf(core.ErrNotFound, "vendor %s is not held for key %s", r.Vendor, r.KeyID)
			}
			return core.Errorf(core.ErrNotFound, "vendor %s is not held", r.Vendor)
		}
		if err != nil {
			return err
		}
		before, err := json.Marshal(h)
		if err != nil {
			return err
		}
		if ch, err = auditedChange(ctx, tx, project, core.KindHold, r.Vendor, before, nil, a); err != nil {
			return err
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if dryRun {
		ch.ID = 0
	}
	return ch, nil
}
