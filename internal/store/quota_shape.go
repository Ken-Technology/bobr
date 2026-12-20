// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budgets: a budget named as a quota keeps a quota's shape.

// quotaShape is why a budget named as a quota is refused, after its name.
const quotaShape = "is named as a quota, so it keeps a quota's shape: one caller or tenant, a limit in USD per day " +
	"or month, at most one alert point, and at the limit it blocks, switches to a cheaper model or only alerts."

// quotaShapeStored ends the refusal of a budget the project has; quotaShapeNew of one it does not have yet, such as
// one in an exported file applied to a new project.
const (
	quotaShapeStored = " Change it with Set quota on Keys or Tenants (PUT /admin/v1/quotas), or delete it"
	quotaShapeNew    = ` To bring it in, rename it to a name that does not start with "quota.", or give it a quota's shape`
)

// checkQuotaShape refuses a budget put whose name starts with core.QuotaPrefix and whose spec is not a quota's
// (core.QuotaOf): the quota routes and the Keys and Tenants screens would stop showing it while it still counted
// and blocked. A budget stored under such a name before this rule, already out of shape, may still be written as
// it is, so a key rename can carry it. A delete is always allowed.
func checkQuotaShape(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	for _, p := range puts {
		if p.Kind != core.KindBudget || p.Delete || !strings.HasPrefix(p.Name, core.QuotaPrefix) {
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
		if _, ok := core.QuotaOf(p.Name, *spec); ok {
			continue
		}
		var raw []byte
		err = tx.QueryRow(ctx, `SELECT spec FROM registry_objects WHERE project = $1 AND kind = $2 AND name = $3 AND NOT deleted`,
			p.Project, string(core.KindBudget), p.Name).Scan(&raw)
		tail := quotaShapeStored
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			tail = quotaShapeNew
		case err != nil:
			return fmt.Errorf("read budget %s: %w", p.Name, err)
		default:
			var stored core.BudgetSpec
			if json.Unmarshal(raw, &stored) == nil {
				if _, inShape := core.QuotaOf(p.Name, stored); !inShape {
					continue // out of shape before the rule
				}
			}
		}
		return core.Errorf(core.ErrInvalid, "budget %s %s%s", p.Name, quotaShape, tail)
	}
	return nil
}
