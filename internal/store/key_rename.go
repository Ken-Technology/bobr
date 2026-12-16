// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keys: a key's name is the caller of its calls. A rename moves its history, records the former name, and rewrites
// the budgets and the quota that name it, so they keep counting the calls made under the old name.

// formerKeyOf is the current name of the key that name is a former name of, when that key still exists.
func formerKeyOf(ctx context.Context, tx pgx.Tx, project, name string) (string, bool, error) {
	var cur string
	err := tx.QueryRow(ctx, `SELECT f.name FROM registry_former_names f
		JOIN api_keys k ON k.project = f.project AND k.name = f.name
		WHERE f.project = $1 AND f.kind = $2 AND f.former = $3`, project, string(core.KindKey), name).Scan(&cur)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return cur, err == nil, err
}

// formerKeyName refuses name when it is a former name of a key other than self ("" for none): that key's budgets
// count the calls made under it.
func formerKeyName(ctx context.Context, tx pgx.Tx, project, name, self string) error {
	cur, ok, err := formerKeyOf(ctx, tx, project, name)
	switch {
	case err != nil:
		return err
	case ok && cur != self:
		return core.FormerKeyNameError(name, cur)
	}
	return nil
}

// RenameKey renames a key; see core.Store.
func (s *PG) RenameKey(ctx context.Context, project, id, to string, a core.Audit, dryRun bool) (*core.ChangeSet, *core.APIKey, []core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, nil, err
	}
	// The rule key create follows: a renamed key never takes a name no key could be created with, such as a
	// person's email, which is that person's caller.
	if !core.ValidName(to) {
		return nil, nil, nil, core.Errorf(core.ErrInvalid, "%s", core.KeyNameRule)
	}
	if core.OwnCaller(to) {
		return nil, nil, nil, core.OwnCallerError(to)
	}
	var set *core.ChangeSet
	var key core.APIKey
	changes := []core.Change{}
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		locked, err := lockKeys(ctx, tx, project, []string{id})
		if err != nil {
			return err
		}
		old := locked[0]
		from := old.Name
		switch {
		case from == to:
			return core.Errorf(core.ErrInvalid, "key %s is already named %s", from, to)
		case old.RevokedAt != nil:
			return core.Errorf(core.ErrInvalid, "key %s is revoked; a revoked key keeps its name", from)
		}
		if err := formerKeyName(ctx, tx, project, to, from); err != nil {
			return err
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM api_keys WHERE project = $1 AND name = $2)`, project, to).Scan(&taken); err != nil {
			return err
		}
		if taken { // revoked keys too: a key name is never reused in a project
			return core.Errorf(core.ErrConflict, "key %s already exists", to)
		}
		key, err = scanKey(tx.QueryRow(ctx, `UPDATE api_keys SET name = $3 WHERE project = $1 AND id = $2 RETURNING `+keyColumns, project, id, to))
		if err != nil {
			return pgError(err, "", "key "+to+" already exists")
		}
		// The key's history moves with it, so its versions continue under the new name.
		if _, err := tx.Exec(ctx, `UPDATE registry_changes SET name = $4 WHERE project = $1 AND kind = $2 AND name = $3`,
			project, string(core.KindKey), from, to); err != nil {
			return err
		}
		if err := recordRename(ctx, tx, project, core.KindKey, from, to); err != nil {
			return err
		}
		ch, err := auditedChange(ctx, tx, project, core.KindKey, to, keyJSON(old), keyJSON(key), a)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE registry_changes SET renamed_from = $3 WHERE project = $1 AND id = $2`, project, ch.ID, from); err != nil {
			return err
		}
		ch.RenamedFrom = from
		changes = append(changes, *ch)

		puts, err := keyRenameBudgets(ctx, tx, project, from, to, a)
		if err != nil {
			return err
		}
		for _, p := range puts {
			_, bch, err := s.put(ctx, tx, p)
			if err != nil {
				return named(p.Kind, p.Name, err)
			}
			changes = append(changes, *bch)
		}

		set, err = stampChangeSet(ctx, tx, project, core.ChangeSetInput{Title: "Rename key " + from + " to " + to, Note: a.Reason,
			Actor: a.Actor, ActorKind: a.ActorKind, OnBehalfOf: a.OnBehalfOf}, changes, dryRun)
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
	return set, &key, changes, nil
}

// keyRenameBudgets are the budget writes a key rename needs, in name order: each live budget whose match or exclude
// names from as a caller, rewritten to name to and to count from's calls as to's (former_names.caller); and from's
// quota, deleted and written again under to's quota name, the delete right before the create. A budget that cannot
// be read is refused, naming it, rather than left counting a caller that no longer exists.
func keyRenameBudgets(ctx context.Context, tx pgx.Tx, project, from, to string, a core.Audit) ([]core.PutObject, error) {
	rows, _ := tx.Query(ctx, `SELECT name, spec FROM registry_objects WHERE project = $1 AND kind = $2 AND NOT deleted
		ORDER BY name COLLATE "C"`, project, string(core.KindBudget))
	type budget struct {
		Name string
		Spec []byte
	}
	budgets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[budget])
	if err != nil {
		return nil, err
	}
	// The rename route is admin only, as budgets are.
	base := core.PutObject{Project: project, Kind: core.KindBudget, Reason: a.Reason, Actor: a.Actor, ActorKind: a.ActorKind,
		ActorRole: core.RoleAdmin, OnBehalfOf: a.OnBehalfOf}
	var puts []core.PutObject
	for _, b := range budgets {
		var loose core.BudgetSpec
		if json.Unmarshal(b.Spec, &loose) != nil || !loose.Counts("caller", from) {
			continue
		}
		decoded, err := core.DecodeSpec(core.KindBudget, b.Spec)
		if err != nil {
			return nil, named(core.KindBudget, b.Name, core.Errorf(core.ErrInvalid, "%s", err.Error()))
		}
		spec := *decoded.(*core.BudgetSpec)
		q, isQuota := core.QuotaOf(b.Name, spec)
		isQuota = isQuota && q.Caller == from
		spec.Match.Caller, spec.Exclude.Caller = renameCaller(spec.Match.Caller, from, to), renameCaller(spec.Exclude.Caller, from, to)
		spec.AddFormerName("caller", from, to)
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, err
		}
		put := base
		put.Name, put.Spec = b.Name, raw
		if isQuota {
			del := base
			del.Name, del.Delete = b.Name, true
			// A live budget under the new quota name is someone's own: the create refuses to overwrite it.
			put.Name, put.ExpectedVersion = core.QuotaBudgetName("caller", to), new(int64)
			puts = append(puts, del)
		}
		puts = append(puts, put)
	}
	return puts, nil
}

// renameCaller is list with from replaced by to, in place, and to kept once.
func renameCaller(list []string, from, to string) []string {
	if !slices.Contains(list, from) {
		return list
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v == from {
			v = to
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
