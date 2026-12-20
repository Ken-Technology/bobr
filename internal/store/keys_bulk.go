// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keys: revoke many and change the role of many, in one transaction and one change set.

// checkKeyIDs refuses an empty or oversized batch and an id named twice.
func checkKeyIDs(ids []string) error {
	if len(ids) == 0 || len(ids) > core.MaxChangeSetWrites {
		return core.Errorf(core.ErrInvalid, "ids must name 1 to %d keys", core.MaxChangeSetWrites)
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return core.Errorf(core.ErrInvalid, "key %s is named twice", id)
		}
		seen[id] = true
	}
	return nil
}

// lockKeys reads the keys of ids in project, locked for the write in id order, as TouchKeys locks them, so two
// writes over the same keys never wait on each other; answered in the order of ids. An id the project does not have
// is ErrNotFound: a key of another project too.
func lockKeys(ctx context.Context, tx pgx.Tx, project string, ids []string) ([]core.APIKey, error) {
	rows, _ := tx.Query(ctx, `SELECT `+keyColumns+` FROM api_keys WHERE project = $1 AND id = ANY($2) ORDER BY id FOR UPDATE`, project, ids)
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.APIKey, error) { return scanKey(row) })
	if err != nil {
		return nil, err
	}
	byID := make(map[string]core.APIKey, len(found))
	for _, k := range found {
		byID[k.ID] = k
	}
	out := make([]core.APIKey, len(ids))
	for i, id := range ids {
		k, ok := byID[id]
		if !ok {
			return nil, core.Errorf(core.ErrNotFound, "key %s does not exist", id)
		}
		out[i] = k
	}
	return out, nil
}

// checkAdminLeft refuses a write that leaves the project with no live admin key. It runs after the batch's writes, in
// their transaction, under the project's write lock, so two batches at once cannot both pass.
func checkAdminLeft(ctx context.Context, tx pgx.Tx, project string) error {
	var live int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM api_keys WHERE project = $1 AND role = 'admin' AND revoked_at IS NULL`,
		project).Scan(&live); err != nil {
		return err
	}
	if live == 0 {
		return core.Errorf(core.ErrConflict, "this would leave the project with no admin key")
	}
	return nil
}

// stampChangeSet writes the set of changes already written in tx and stamps each of them with it, in the rows and in
// changes: nil for fewer than two changes. A dry run writes no set and answers one with ID 0. It is the key batches'
// counterpart of (*PG).stampChangeSet, which PutMany calls before it writes its changes.
func stampChangeSet(ctx context.Context, tx pgx.Tx, project string, in core.ChangeSetInput, changes []core.Change, dryRun bool) (*core.ChangeSet, error) {
	if len(changes) < 2 {
		return nil, nil
	}
	set, err := insertChangeSet(ctx, tx, project, in, changes, dryRun)
	if err != nil || dryRun {
		return set, err
	}
	ids := make([]int64, len(changes))
	for i := range changes {
		ids[i] = changes[i].ID
		changes[i].ChangeSet = &set.ID
	}
	_, err = tx.Exec(ctx, `UPDATE registry_changes SET change_set = $3 WHERE project = $1 AND id = ANY($2)`, project, ids, set.ID)
	return set, err
}

// keyBatch runs one key batch: lock the keys, apply each, check an admin key is left, and write the set titled
// title(number of changes).
func (s *PG) keyBatch(ctx context.Context, project string, ids []string, a core.Audit, dryRun bool, title func(n int) string,
	apply func(tx pgx.Tx, k core.APIKey) (core.APIKey, *core.Change, error)) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, nil, err
	}
	if err := checkKeyIDs(ids); err != nil {
		return nil, nil, nil, err
	}
	var set *core.ChangeSet
	var keys []core.APIKey
	changes := []core.Change{}
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		locked, err := lockKeys(ctx, tx, project, ids)
		if err != nil {
			return err
		}
		keys = make([]core.APIKey, len(locked))
		for i, k := range locked {
			after, ch, err := apply(tx, k)
			if err != nil {
				return err
			}
			keys[i] = after
			if ch != nil {
				changes = append(changes, *ch)
			}
		}
		if err := checkAdminLeft(ctx, tx, project); err != nil {
			return err
		}
		set, err = stampChangeSet(ctx, tx, project, core.ChangeSetInput{Title: title(len(changes)), Note: a.Reason, Actor: a.Actor,
			ActorKind: a.ActorKind, OnBehalfOf: a.OnBehalfOf}, changes, dryRun)
		if err != nil {
			return err
		}
		if dryRun {
			for i := range changes {
				changes[i].ID = 0
			}
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return set, keys, changes, nil
}

// RevokeKeys revokes every live key of ids; see core.Store.
func (s *PG) RevokeKeys(ctx context.Context, project string, ids []string, a core.Audit, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	return s.keyBatch(ctx, project, ids, a, dryRun, func(n int) string { return fmt.Sprintf("Revoke %d keys", n) },
		func(tx pgx.Tx, k core.APIKey) (core.APIKey, *core.Change, error) {
			if k.RevokedAt != nil {
				return k, nil, nil
			}
			after, err := scanKey(tx.QueryRow(ctx, `UPDATE api_keys SET revoked_at = now() WHERE project = $1 AND id = $2 RETURNING `+keyColumns,
				project, k.ID))
			if err != nil {
				return k, nil, err
			}
			ch, err := auditedChange(ctx, tx, project, core.KindKey, k.Name, keyJSON(k), nil, a)
			return after, ch, err
		})
}

// UpdateKeyRoles sets role on every key of ids; see core.Store.
func (s *PG) UpdateKeyRoles(ctx context.Context, project string, ids []string, role core.Role4Key, a core.Audit, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	if !validRole(role) {
		return nil, nil, nil, core.Errorf(core.ErrInvalid, "role must be call, read, change or admin, not %q", role)
	}
	return s.keyBatch(ctx, project, ids, a, dryRun, func(n int) string { return fmt.Sprintf("Set the role of %d keys to %s", n, role) },
		func(tx pgx.Tx, k core.APIKey) (core.APIKey, *core.Change, error) {
			switch {
			case k.RevokedAt != nil:
				return k, nil, core.Errorf(core.ErrInvalid, "key %s is revoked; a revoked key keeps its role", k.Name)
			case k.Role == role:
				return k, nil, nil
			}
			next := k
			next.Role = role
			if err := checkKeyBinding(next); err != nil {
				return k, nil, fmt.Errorf("key %s: %w", k.Name, err)
			}
			after, err := scanKey(tx.QueryRow(ctx, `UPDATE api_keys SET role = $3 WHERE project = $1 AND id = $2 RETURNING `+keyColumns,
				project, k.ID, string(role)))
			if err != nil {
				return k, nil, err
			}
			ch, err := auditedChange(ctx, tx, project, core.KindKey, k.Name, keyJSON(k), keyJSON(after), a)
			return after, ch, err
		})
}
