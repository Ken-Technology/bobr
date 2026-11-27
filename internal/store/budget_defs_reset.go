// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budgets: a count definition that a put brings back is counted again.

// resetBudgetDefs deletes, in the object write's transaction, the budget_defs rows a budget put leaves
// stale, so the recount job finds no row and counts that definition again from the ledger:
//   - a put that creates a budget, or changes its count definition: the rows of the new def_hash. A
//     definition that comes back after another one held, or a budget created again after a delete, was
//     counted once, but the rows stored in between counted only toward the definition then live.
//   - a delete: every row of the budget.
//
// A put that keeps the count definition (a limit, bucket_limits, alert or mode edit) keeps the rows, and
// the budget is not recounted. A dry run rolls the transaction back, and the rows with it.
func resetBudgetDefs(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	for _, p := range puts {
		if p.Kind != core.KindBudget {
			continue
		}
		if p.Delete {
			if _, err := tx.Exec(ctx, `DELETE FROM budget_defs WHERE project = $1 AND budget = $2`, p.Project, p.Name); err != nil {
				return err
			}
			continue
		}
		hash, ok := budgetCountHash(p.Spec)
		if !ok {
			continue // the object's own check refuses it
		}
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT spec FROM registry_objects WHERE project = $1 AND kind = $2 AND name = $3 AND NOT deleted`,
			p.Project, string(core.KindBudget), p.Name).Scan(&raw)
		switch {
		case err == nil:
			if stored, ok := budgetCountHash(raw); ok && stored == hash {
				continue
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM budget_defs WHERE project = $1 AND budget = $2 AND def_hash = $3`,
			p.Project, p.Name, hash); err != nil {
			return err
		}
	}
	return nil
}

// budgetCountHash is the def_hash of a budget spec, as the recount job computes it; false when the spec
// does not decode.
func budgetCountHash(spec []byte) (string, bool) {
	decoded, err := core.DecodeSpec(core.KindBudget, spec)
	b, ok := decoded.(*core.BudgetSpec)
	if err != nil || !ok {
		return "", false
	}
	return b.Defaults().CountHash(), true
}
