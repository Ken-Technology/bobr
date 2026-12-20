// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The inbox's stored items: what the catalog detected and applied, and the derived items a person dismissed.

const inboxColumns = `key, kind, state, item, change_ids, created_at, updated_at, resolved_by`

// inboxLimit is the most items one list answers.
const inboxLimit = 1000

// scanInbox reads one row: the item from its JSON, then the row's own fields over it.
func scanInbox(row pgx.Row) (core.InboxItem, error) {
	var it core.InboxItem
	var key, kind, state, by string
	var raw []byte
	var ids []int64
	var created, updated time.Time
	if err := row.Scan(&key, &kind, &state, &raw, &ids, &created, &updated, &by); err != nil {
		return core.InboxItem{}, err
	}
	if err := json.Unmarshal(raw, &it); err != nil {
		return core.InboxItem{}, fmt.Errorf("inbox item %q: %w", key, err)
	}
	it.ID, it.Kind, it.Group, it.State, it.ResolvedBy = key, kind, core.InboxGroupOf(kind), state, by
	it.ChangeIDs = ids
	if len(ids) == 0 {
		it.ChangeIDs = nil
	}
	it.CreatedAt, it.UpdatedAt = created.UTC(), updated.UTC()
	if it.Touches == nil {
		it.Touches = []core.InboxRef{}
	}
	if it.Actions == nil {
		it.Actions = []string{}
	}
	return it, nil
}

// inboxBody is the JSON stored in item: the item without the fields the row keeps in its own columns.
func inboxBody(it core.InboxItem) ([]byte, error) {
	it.ID, it.Kind, it.Group, it.State, it.ResolvedBy = "", "", "", "", ""
	it.ChangeIDs = nil
	it.CreatedAt, it.UpdatedAt = time.Time{}, time.Time{}
	return json.Marshal(it)
}

// nonNilIDs is ids, or an empty slice for a bigint[] column that takes no null.
func nonNilIDs(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

func (s *PG) AddInboxItem(ctx context.Context, project string, it core.InboxItem) (core.InboxItem, bool, error) {
	if it.ID == "" || it.Title == "" || !slices.Contains(core.InboxKinds, it.Kind) {
		return core.InboxItem{}, false, core.Errorf(core.ErrInvalid, "inbox item %q: needs an id, a title and a known kind (got %q)", it.ID, it.Kind)
	}
	state := it.State
	if state == "" {
		state = core.InboxOpen
	}
	if !slices.Contains(core.InboxStates, state) {
		return core.InboxItem{}, false, core.Errorf(core.ErrInvalid, "inbox item %q: unknown state %q", it.ID, state)
	}
	at := it.CreatedAt
	if at.IsZero() {
		at = time.Now()
	}
	body, err := inboxBody(it)
	if err != nil {
		return core.InboxItem{}, false, err
	}
	for try := 0; try < 3; try++ {
		got, err := scanInbox(s.pool.QueryRow(ctx, `INSERT INTO inbox_items (project, key, kind, state, item, change_ids, created_at, updated_at, resolved_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8)
			ON CONFLICT (project, key) DO NOTHING
			RETURNING `+inboxColumns, project, it.ID, it.Kind, state, body, nonNilIDs(it.ChangeIDs), at.UTC(), it.ResolvedBy))
		if err == nil {
			return got, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return core.InboxItem{}, false, err
		}
		got, err = scanInbox(s.pool.QueryRow(ctx, `SELECT `+inboxColumns+` FROM inbox_items WHERE project = $1 AND key = $2`, project, it.ID))
		if err == nil {
			return got, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return core.InboxItem{}, false, err
		}
		// The row was deleted between the two statements: try again.
	}
	return core.InboxItem{}, false, fmt.Errorf("inbox item %q: the row kept changing; try again", it.ID)
}

func (s *PG) ListInboxItems(ctx context.Context, q core.InboxQuery) ([]core.InboxItem, error) {
	limit := q.Limit
	if limit <= 0 || limit > inboxLimit {
		limit = inboxLimit
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+inboxColumns+` FROM inbox_items
		WHERE project = $1 AND (cardinality($2::text[]) = 0 OR state = ANY($2))
		  AND (cardinality($3::text[]) = 0 OR kind = ANY($3)) AND (cardinality($4::text[]) = 0 OR key = ANY($4))
		  AND updated_at >= $5 AND ($7::text = '' OR item->>'model' = $7) AND ($8::text = '' OR item->>'vendor' = $8)
		ORDER BY updated_at DESC, id DESC LIMIT $6`,
		q.Project, nonNil(q.States), nonNil(q.Kinds), nonNil(q.Keys), q.Since, limit, q.Model, q.Vendor)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.InboxItem, error) { return scanInbox(row) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.InboxItem{}
	}
	return out, nil
}

func (s *PG) MoveInboxItems(ctx context.Context, m core.InboxMove) ([]core.InboxItem, error) {
	if !slices.Contains(core.InboxStates, m.To) {
		return nil, core.Errorf(core.ErrInvalid, "inbox move: unknown state %q", m.To)
	}
	at := m.At
	if at.IsZero() {
		at = time.Now()
	}
	keys := nonNil(m.Keys)
	var moved []core.InboxItem
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Lock the rows in key order, so two moves of overlapping keys wait for each other instead of deadlocking.
		rows, _ := tx.Query(ctx, `SELECT key, state FROM inbox_items WHERE project = $1 AND key = ANY($2)
			ORDER BY key FOR UPDATE`, m.Project, keys)
		states := map[string]string{}
		var key, state string
		if _, err := pgx.ForEachRow(rows, []any{&key, &state}, func() error { states[key] = state; return nil }); err != nil {
			return err
		}
		for _, k := range keys {
			st, ok := states[k]
			if !ok {
				return core.Errorf(core.ErrNotFound, "no inbox item %q", k)
			}
			if m.From != nil && !slices.Contains(m.From, st) {
				return core.Errorf(core.ErrConflict, "inbox item %q is %s", k, st)
			}
		}
		rows, _ = tx.Query(ctx, `UPDATE inbox_items SET state = $3, updated_at = $4, resolved_by = $5,
			change_ids = CASE WHEN $6::boolean THEN $7::bigint[] ELSE change_ids END,
			item = CASE WHEN $8::text = '' THEN item ELSE jsonb_set(item, '{new_model}', to_jsonb($8::text)) END
			WHERE project = $1 AND key = ANY($2)
			RETURNING `+inboxColumns,
			m.Project, keys, m.To, at.UTC(), m.By, m.ChangeIDs != nil, nonNilIDs(m.ChangeIDs), m.NewModel)
		got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.InboxItem, error) { return scanInbox(row) })
		if err != nil {
			return err
		}
		byKey := make(map[string]core.InboxItem, len(got))
		for _, it := range got {
			byKey[it.ID] = it
		}
		moved = make([]core.InboxItem, 0, len(keys))
		for _, k := range keys {
			moved = append(moved, byKey[k])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
}

func (s *PG) ApplyInboxDismissal(ctx context.Context, project string, d core.InboxDismissal) ([]core.InboxItem, error) {
	if !slices.Contains(core.InboxStates, d.From) || !slices.Contains(core.InboxStates, d.To) {
		return nil, core.Errorf(core.ErrInvalid, "inbox dismissal: unknown state %q or %q", d.From, d.To)
	}
	at := d.At
	if at.IsZero() {
		at = time.Now()
	}
	// The copies are stored in key order too, so two dismissals that store one key wait for each other.
	add := slices.SortedFunc(slices.Values(d.Add), func(a, b core.InboxItem) int { return strings.Compare(a.ID, b.ID) })
	stamp := slices.Clone(d.Move) // the rows the update stamps: the moves, then the copies
	for _, it := range add {
		if it.ID == "" || it.Title == "" || !slices.Contains(core.InboxKinds, it.Kind) {
			return nil, core.Errorf(core.ErrInvalid, "inbox item %q: needs an id, a title and a known kind (got %q)", it.ID, it.Kind)
		}
		stamp = append(stamp, it.ID)
	}
	var out []core.InboxItem
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Lock the rows there are in key order, as MoveInboxItems does.
		rows, _ := tx.Query(ctx, `SELECT key, state FROM inbox_items WHERE project = $1 AND key = ANY($2)
			ORDER BY key FOR UPDATE`, project, nonNil(append(slices.Clone(stamp), d.Delete...)))
		states := map[string]string{}
		var key, state string
		if _, err := pgx.ForEachRow(rows, []any{&key, &state}, func() error { states[key] = state; return nil }); err != nil {
			return err
		}
		for _, k := range append(slices.Clone(d.Move), d.Delete...) {
			st, ok := states[k]
			if !ok {
				return core.Errorf(core.ErrNotFound, "no inbox item %q", k)
			}
			if st != d.From {
				return core.Errorf(core.ErrConflict, "inbox item %q is %s, not %s", k, st, d.From)
			}
		}
		for _, it := range add {
			if st, ok := states[it.ID]; ok {
				if st != d.To {
					return core.Errorf(core.ErrConflict, "inbox item %q is %s, not %s", it.ID, st, d.To)
				}
				continue // stored meanwhile in To: the update below stamps it
			}
			body, err := inboxBody(it)
			if err != nil {
				return err
			}
			created := it.CreatedAt
			if created.IsZero() {
				created = at
			}
			// A plain insert: the inbox lock keeps every other writer of a derived key out, and a key stored anyway
			// breaks the unique key, which rolls the whole dismissal back.
			if _, err := tx.Exec(ctx, `INSERT INTO inbox_items (project, key, kind, state, item, change_ids, created_at, updated_at, resolved_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $7, '')`, project, it.ID, it.Kind, d.To, body, nonNilIDs(it.ChangeIDs), created.UTC()); err != nil {
				return err
			}
		}
		rows, _ = tx.Query(ctx, `UPDATE inbox_items SET state = $3, updated_at = $4, resolved_by = $5
			WHERE project = $1 AND key = ANY($2) RETURNING `+inboxColumns, project, nonNil(stamp), d.To, at.UTC(), d.By)
		moved, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.InboxItem, error) { return scanInbox(row) })
		if err != nil {
			return err
		}
		rows, _ = tx.Query(ctx, `DELETE FROM inbox_items WHERE project = $1 AND key = ANY($2) RETURNING `+inboxColumns,
			project, nonNil(d.Delete))
		gone, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.InboxItem, error) { return scanInbox(row) })
		if err != nil {
			return err
		}
		out = append(moved, gone...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PG) DeleteInboxItems(ctx context.Context, project string, keys []string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM inbox_items WHERE project = $1 AND key = ANY($2)`, project, nonNil(keys))
	return err
}

func (s *PG) CountInboxItems(ctx context.Context, project string, since time.Time) (map[string]map[string]int, error) {
	return s.countInbox(ctx, `SELECT kind, state, count(*) FROM inbox_items WHERE project = $1 AND updated_at >= $2
		GROUP BY kind, state`, project, since)
}

func (s *PG) CountInboxOutcomes(ctx context.Context, project string, since time.Time) (map[string]map[string]int, error) {
	return s.countInbox(ctx, `SELECT kind, CASE WHEN state = $3 AND resolved_by = '' THEN $4::text ELSE state END, count(*)
		FROM inbox_items WHERE project = $1 AND updated_at >= $2 GROUP BY 1, 2`, project, since, core.InboxDismissed, core.InboxClosedByBobr)
}

// countInbox runs a (kind, state, count) query into counts by kind, then state.
func (s *PG) countInbox(ctx context.Context, sql string, args ...any) (map[string]map[string]int, error) {
	rows, _ := s.pool.Query(ctx, sql, args...)
	out := map[string]map[string]int{}
	var kind, state string
	var n int
	_, err := pgx.ForEachRow(rows, []any{&kind, &state, &n}, func() error {
		if out[kind] == nil {
			out[kind] = map[string]int{}
		}
		out[kind][state] = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PG) LatestVendorChanges(ctx context.Context, project string, kinds []string) ([]core.UpstreamVendorSeen, error) {
	rows, _ := s.pool.Query(ctx, `SELECT DISTINCT ON (item->>'vendor') item->>'vendor', kind, state, coalesce(item->>'title', ''), resolved_by, created_at
		FROM inbox_items WHERE project = $1 AND kind = ANY($2) AND coalesce(item->>'vendor', '') <> ''
		ORDER BY item->>'vendor', created_at DESC, id DESC`, project, nonNil(kinds))
	out := []core.UpstreamVendorSeen{}
	var seen core.UpstreamVendorSeen
	_, err := pgx.ForEachRow(rows, []any{&seen.Vendor, &seen.LastChangeKind, &seen.LastChangeState, &seen.LastChangeTitle,
		&seen.LastChangeResolvedBy, &seen.LastChangeAt}, func() error {
		seen.LastChangeAt = seen.LastChangeAt.UTC()
		out = append(out, seen)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
