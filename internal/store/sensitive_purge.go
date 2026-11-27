// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// purgeSensitive deletes the text already stored for an operation that pl marks sensitive: its captures (found
// through its calls) and its response cache entries, in tx, so they go with the write that sets the flag. It runs
// when the operation was not sensitive before, a new or re-created one included; clearing the flag later brings
// nothing back. Any other write deletes nothing.
func purgeSensitive(ctx context.Context, tx pgx.Tx, pl *planned) error {
	obj := pl.obj
	if obj.Kind != core.KindOperation || obj.Deleted || !specSensitive(obj.Spec) || specSensitive(pl.change.Before) {
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM captures WHERE project = $1 AND call_id IN (
		SELECT call_id FROM calls WHERE project = $1 AND operation = $2)`, obj.Project, obj.Name); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM response_cache WHERE project = $1 AND operation = $2`, obj.Project, obj.Name)
	return err
}

// specSensitive reports whether an operation spec has sensitive true. No spec, or one that does not decode, is not.
func specSensitive(spec []byte) bool {
	var op struct {
		Sensitive bool `json:"sensitive"`
	}
	return len(spec) > 0 && json.Unmarshal(spec, &op) == nil && op.Sensitive
}
