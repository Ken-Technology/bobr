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

// purgeSensitive deletes the text already stored for an operation that pl marks sensitive: its captures (by their
// operation, and through its calls for captures stored before captures had one) and its response cache entries, in
// tx, so they go with the write that sets the flag. It runs when the operation was not sensitive before, a new or
// re-created one included; a rename deletes the text stored under its old name too. Clearing the flag later brings
// nothing back. Any other write deletes nothing. A capture or cache entry written after it checks the flag in its
// own transaction (lockTextWrites, sensitiveIn), so a call still running, or one another process resolved on an
// older snapshot, stores nothing either.
func purgeSensitive(ctx context.Context, tx pgx.Tx, pl *planned) error {
	obj := pl.obj
	if obj.Kind != core.KindOperation || obj.Deleted || !specSensitive(obj.Spec) || specSensitive(pl.change.Before) {
		return nil
	}
	names := []string{obj.Name}
	if pl.renameFrom != "" {
		names = append(names, pl.renameFrom) // a rename's text was stored under the name it leaves
	}
	if _, err := tx.Exec(ctx, `DELETE FROM captures WHERE project = $1 AND operation = ANY($2)`, obj.Project, names); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM captures WHERE project = $1 AND call_id IN (
		SELECT call_id FROM calls WHERE project = $1 AND operation = ANY($2))`, obj.Project, names); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM response_cache WHERE project = $1 AND operation = ANY($2)`, obj.Project, names)
	return err
}

// specSensitive reports whether an operation spec has sensitive true. No spec, or one that does not decode, is not.
func specSensitive(spec []byte) bool {
	var op struct {
		Sensitive bool `json:"sensitive"`
	}
	return len(spec) > 0 && json.Unmarshal(spec, &op) == nil && op.Sensitive
}

// lockTextWrites takes the change lock of each project in shared mode, in tx, sorted and once each, for a write
// that stores a call's text: a capture or response cache entries. Registry writes and cache purges hold the same
// lock exclusively (lockProjectWrites), so the text write waits for one in progress to commit, and one that starts
// later waits for the text write. Each then sees what the other wrote: a text stored first is deleted by the purge
// or the sensitive write, and a purge or a sensitive flag written first is seen by the text write's checks.
func lockTextWrites(ctx context.Context, tx pgx.Tx, projects []string) error {
	projects = slices.Clone(projects)
	slices.Sort(projects)
	for _, p := range slices.Compact(projects) {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('bobr.changes'), hashtext($1))", p); err != nil {
			return err
		}
	}
	return nil
}

// sensitiveIn is a SQL condition: true when the store holds operation op of project p now, not deleted, with
// sensitive true. p and op are SQL expressions. A text write checks it after lockTextWrites, so it reads the flag as
// the last registry write committed it, not as a process's snapshot of up to 2 seconds before.
func sensitiveIn(p, op string) string {
	return `EXISTS (SELECT 1 FROM registry_objects o WHERE o.project = ` + p + ` AND o.kind = '` + string(core.KindOperation) +
		`' AND o.name = ` + op + ` AND NOT o.deleted AND o.spec @> '{"sensitive": true}')`
}
