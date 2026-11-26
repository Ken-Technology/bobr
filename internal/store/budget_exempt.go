// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budgets: an exempt entry must end in the future when it is written.

// checkExemptUntil refuses a budget put with an exempt entry whose until is at or before now, unless the
// stored live budget holds the same entry (same until, same models in any order).
func (s *PG) checkExemptUntil(ctx context.Context, tx pgx.Tx, puts []core.PutObject, now time.Time) error {
	for _, p := range puts {
		if p.Kind != core.KindBudget || p.Delete {
			continue
		}
		decoded, err := core.DecodeSpec(core.KindBudget, p.Spec)
		if err != nil {
			continue // the object's own check refuses it
		}
		spec, ok := decoded.(*core.BudgetSpec)
		if !ok {
			continue
		}
		var stored *core.BudgetSpec
		for i, e := range spec.Exempt {
			if e.Until.After(now) {
				continue
			}
			if stored == nil {
				if stored, err = storedBudget(ctx, tx, p.Project, p.Name); err != nil {
					return err
				}
			}
			if !stored.HoldsExemption(e) {
				return core.Errorf(core.ErrInvalid, "budget %s: exempt[%d].until %s has passed; an entry must end in the future when it is written",
					p.Name, i, e.Until.UTC().Format(time.RFC3339Nano))
			}
		}
	}
	return nil
}

// storedBudget reads the live spec of a budget in tx, or an empty spec when there is none. A stored spec is
// read without validation: only its exempt entries are compared.
func storedBudget(ctx context.Context, tx pgx.Tx, project, name string) (*core.BudgetSpec, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT spec FROM registry_objects WHERE project = $1 AND kind = $2 AND name = $3 AND NOT deleted`,
		project, string(core.KindBudget), name).Scan(&raw)
	spec := &core.BudgetSpec{}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return spec, nil
	case err != nil:
		return nil, fmt.Errorf("read budget %s: %w", name, err)
	}
	if json.Unmarshal(raw, spec) != nil {
		return &core.BudgetSpec{}, nil
	}
	return spec, nil
}
