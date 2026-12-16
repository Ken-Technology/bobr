// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// renameInboxFields is, by kind, the field of a stored inbox item that names an object of that kind.
var renameInboxFields = map[core.Kind]string{core.KindModel: "model", core.KindVendor: "vendor"}

// dropRenamedInbox deletes the open stored inbox items about the object of kind once called from. Their keys and
// actions carry the old name, so they could never be applied or settled, and the next catalog or vendors run would
// open each again under the new name beside them. Deleted, each that still applies opens again under the new name.
// An item in any other state is history and keeps the name it was written with: a dismissed row is kept, not made,
// since a stored key blocks the same key from opening again. The field comes only from renameInboxFields, never from
// a request.
func dropRenamedInbox(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, from string) error {
	field, ok := renameInboxFields[kind]
	if !ok {
		return nil
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM inbox_items WHERE project = $1 AND state = $2 AND item->>'%s' = $3`, field),
		project, core.InboxOpen, from); err != nil {
		return fmt.Errorf("drop inbox items of %s %s: %w", kind, from, err)
	}
	return nil
}
