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
// open each again under the new name beside them. Deleted, each that the next run finds again opens under the new
// name. A vendor's open new_model items move to its new name instead (moveNewModelItems), since the vendors check
// opens one only for an id first listed since its last run. An item in any other state is history and keeps the
// name it was written with: a dismissed row is kept, not made, since a stored key blocks the same key from opening
// again. The field comes only from renameInboxFields, never from a request.
func dropRenamedInbox(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, from, to string) error {
	field, ok := renameInboxFields[kind]
	if !ok {
		return nil
	}
	if kind == core.KindVendor {
		if err := moveNewModelItems(ctx, tx, project, from, to); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM inbox_items WHERE project = $1 AND state = $2 AND item->>'%s' = $3`, field),
		project, core.InboxOpen, from); err != nil {
		return fmt.Errorf("drop inbox items of %s %s: %w", kind, from, err)
	}
	return nil
}

// moveNewModelItems moves the open new_model items of vendor from to vendor to: the key new_model:<from>/<id>
// becomes new_model:<to>/<id>, and the item's vendor, its subject and the vendor's name that starts its title take
// the new name, so Add model reads the listing that moved with the vendor. An item whose new key is stored already
// stays, and dropRenamedInbox deletes it: the stored row holds the decision for that id.
func moveNewModelItems(ctx context.Context, tx pgx.Tx, project, from, to string) error {
	oldPrefix, newPrefix := "new_model:"+from+"/", "new_model:"+to+"/"
	if _, err := tx.Exec(ctx, `UPDATE inbox_items n SET key = $5 || substr(n.key, length($4) + 1),
			item = jsonb_set(jsonb_set(jsonb_set(n.item, '{vendor}', to_jsonb($3::text)), '{subject,name}', to_jsonb($3::text)),
				'{title}', to_jsonb(CASE WHEN left(n.item->>'title', length($2) + 1) = $2 || ' '
					THEN $3 || substr(n.item->>'title', length($2) + 1) ELSE n.item->>'title' END))
		WHERE n.project = $1 AND n.kind = $6 AND n.state = $7 AND n.item->>'vendor' = $2 AND left(n.key, length($4)) = $4
			AND NOT EXISTS (SELECT 1 FROM inbox_items o WHERE o.project = $1 AND o.key = $5 || substr(n.key, length($4) + 1))`,
		project, from, to, oldPrefix, newPrefix, core.InboxNewModel, core.InboxOpen); err != nil {
		return fmt.Errorf("move new_model items of vendor %s: %w", from, err)
	}
	return nil
}
