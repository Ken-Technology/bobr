// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// renameInboxFields is, by kind, the field of a stored inbox item that names an object of that kind.
var renameInboxFields = map[core.Kind]string{core.KindModel: "model", core.KindVendor: "vendor"}

// dropRenamedInbox deletes the open stored inbox items about the object of kind once called from. Their keys and
// actions carry the old name, so they could never be applied or settled, and the next catalog or vendors run would
// open each again under the new name beside them. Deleted, each that the next run finds again opens under the new
// name. A vendor's open new_model items move to its new name instead (moveNewModelItems), since the vendors check
// opens one only for an id first listed since its last run, and a model's open price and limits items to its new name
// (moveModelItems), since the catalog run opens one only for a change it sees in that run. An item in any other state
// is history and keeps the name it was written with: a dismissed row is kept, not made, since a stored key blocks the
// same key from opening again. The field comes only from renameInboxFields, never from a request.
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
	if kind == core.KindModel {
		if err := moveModelItems(ctx, tx, project, from, to); err != nil {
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

// renameMovedKinds are the kinds of open item about a model that move to its new name: a price change (a price set by
// hand included) and a limits or features change. The next catalog run never opens one again, as it opens one only
// for a change it sees in that run.
var renameMovedKinds = []string{core.InboxPriceChange, core.InboxLimitsChange}

// moveModelItems moves the open price and limits items of model from to model to, before dropRenamedInbox deletes the
// rest: the key <kind>:<from>:<rest> becomes <kind>:<to>:<rest> (rest is the vendor and the fingerprint, which never
// name the model), and the item's model, its subject and each whole use of the name in its title take the new name. An
// item whose new key is stored already stays, and is deleted with the rest: the stored row holds that decision.
func moveModelItems(ctx context.Context, tx pgx.Tx, project, from, to string) error {
	rows, err := tx.Query(ctx, `SELECT key, kind, item->>'title' FROM inbox_items
		WHERE project = $1 AND state = $2 AND kind = ANY($3) AND item->>'model' = $4`, project, core.InboxOpen, renameMovedKinds, from)
	if err != nil {
		return fmt.Errorf("read the inbox items of model %s: %w", from, err)
	}
	type move struct{ key, next, title string }
	var moves []move
	// The name as a word: after a space or at the start, before a space, the end, or a colon or period that ends it.
	name := regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(from) + `([:.]?(?:\s|$))`)
	for rows.Next() {
		var key, kind, title string
		if err := rows.Scan(&key, &kind, &title); err != nil {
			rows.Close()
			return err
		}
		if prefix := kind + ":" + from + ":"; strings.HasPrefix(key, prefix) {
			moves = append(moves, move{key, kind + ":" + to + ":" + key[len(prefix):], name.ReplaceAllString(title, "${1}"+to+"${2}")})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range moves {
		if _, err := tx.Exec(ctx, `UPDATE inbox_items n SET key = $3,
				item = jsonb_set(jsonb_set(jsonb_set(n.item, '{model}', to_jsonb($4::text)), '{subject,name}', to_jsonb($4::text)),
					'{title}', to_jsonb($5::text))
			WHERE n.project = $1 AND n.key = $2
				AND NOT EXISTS (SELECT 1 FROM inbox_items o WHERE o.project = $1 AND o.key = $3)`,
			project, m.key, m.next, to, m.title); err != nil {
			return fmt.Errorf("move inbox item %s: %w", m.key, err)
		}
	}
	return nil
}
