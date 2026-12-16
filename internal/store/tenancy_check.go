// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The tenancy store methods are all on *PG, so the sets stay complete as tasks fill them.
var (
	_ core.TenantKeyStore = (*PG)(nil)
	_ core.PickStore      = (*PG)(nil)
)

// checkTenancy runs the tenancy checks of a registry write inside its transaction, beside checkRefs: for each
// project of puts, it reads the live objects in tx, applies that project's puts in memory, and answers the first
// error of checkPrivacyWrite (who may change a privacy claim or requirement) and then checkPickList (allow-lists
// name models that exist and serve the operation).
func (s *PG) checkTenancy(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	var projects []string
	for _, p := range puts {
		if !slices.Contains(projects, p.Project) {
			projects = append(projects, p.Project)
		}
	}
	for _, project := range projects {
		before, err := liveObjects(ctx, tx, project)
		if err != nil {
			return err
		}
		after := maps.Clone(before)
		var changed []core.PutObject
		for _, p := range puts {
			if p.Project != project {
				continue
			}
			changed = append(changed, p)
			k := objKey{p.Kind, p.Name}
			if p.Delete {
				delete(after, k)
			} else {
				after[k] = p.Spec
			}
		}
		was := movedBefore(before, changed) // a rename is the same object under a new name, not a delete and a create
		if err := checkPrivacyWrite(was, after, changed); err != nil {
			return err
		}
		if err := checkPickList(after, changed); err != nil {
			return err
		}
		// evals: an operation's eval_gate lowered through its group or the project defaults
		if err := checkEvalGateWrite(was, after, changed); err != nil {
			return err
		}
	}
	return nil
}
