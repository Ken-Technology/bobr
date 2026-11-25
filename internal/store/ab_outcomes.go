// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's outcomes, the business results apps report per unit.

// callSubjects reads the first ledger row of each call in ids, in one project: its unit, tenant and entity.
// The ids are lowercase UUIDs.
const callSubjects = `SELECT call_id::text, unit_key, tenant, entity FROM (
	SELECT call_id, unit_key, tenant, entity,
	       row_number() OVER (PARTITION BY call_id ORDER BY attempt, started_at) AS n
	FROM calls WHERE project = $1 AND call_id = ANY($2::uuid[])) c
WHERE n = 1`

const insertOutcomes = `INSERT INTO ab_outcomes (id, project, name, unit_key, tenant, entity, call_id, value, occurred_at, external_id)
SELECT u.id, $1, u.name, u.unit_key, u.tenant, u.entity, u.call_id, u.value, u.occurred_at, NULLIF(u.external_id, '')
FROM unnest($2::uuid[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::float8[], $9::timestamptz[], $10::text[])
  AS u(id, name, unit_key, tenant, entity, call_id, value, occurred_at, external_id)
ON CONFLICT (project, external_id) WHERE external_id IS NOT NULL DO NOTHING`

// InsertOutcomes writes outcomes, skipping repeats of an external id. Within the batch the first outcome of
// an external id wins and each later one counts as a duplicate. An outcome whose only subject is a call id
// that is a UUID takes the unit, tenant and entity of that call's first ledger row in the project; a call id
// the project has no row for is stored as given. An outcome with no name, no subject or a value that is not
// finite fails the whole batch with ErrInvalid; nothing is stored then. A zero At is now.
func (s *PG) InsertOutcomes(ctx context.Context, project string, outcomes []core.Outcome) (inserted, duplicates int64, err error) {
	if len(outcomes) == 0 {
		return 0, 0, nil
	}
	now := time.Now().UTC()
	seen := map[string]bool{}
	var outs []core.Outcome
	var lookup []string // the call ids to read the subject of
	for i, o := range outcomes {
		switch {
		case !core.ValidName(o.Name):
			return 0, 0, core.Errorf(core.ErrInvalid, "outcomes[%d]: name must be 1 to 128 of a-z, 0-9, '.', '_' and '-'", i)
		case o.Unit == "" && o.Tenant == "" && o.Entity == "" && o.CallID == "":
			return 0, 0, core.Errorf(core.ErrInvalid, "outcomes[%d]: set one of unit, tenant, entity and call_id", i)
		case math.IsNaN(o.Value) || math.IsInf(o.Value, 0):
			return 0, 0, core.Errorf(core.ErrInvalid, "outcomes[%d]: value must be a finite number", i)
		}
		if o.ExternalID != "" {
			if seen[o.ExternalID] {
				duplicates++
				continue
			}
			seen[o.ExternalID] = true
		}
		if o.At.IsZero() {
			o.At = now
		}
		if core.ValidID(o.CallID) {
			// One spelling of a UUID, so a call id matches the ledger's however the app wrote it.
			o.CallID = strings.ToLower(o.CallID)
			if o.Unit == "" && o.Tenant == "" && o.Entity == "" {
				lookup = append(lookup, o.CallID)
			}
		}
		outs = append(outs, o)
	}

	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if len(lookup) > 0 {
			type subject struct{ unit, tenant, entity string }
			rows, _ := tx.Query(ctx, callSubjects, project, lookup)
			found := map[string]subject{}
			var id string
			var sub subject
			if _, err := pgx.ForEachRow(rows, []any{&id, &sub.unit, &sub.tenant, &sub.entity}, func() error {
				found[id] = sub
				return nil
			}); err != nil {
				return err
			}
			for i, o := range outs {
				if sub, ok := found[o.CallID]; ok && o.Unit == "" && o.Tenant == "" && o.Entity == "" {
					outs[i].Unit, outs[i].Tenant, outs[i].Entity = sub.unit, sub.tenant, sub.entity
				}
			}
		}
		n := len(outs)
		ids, names, units, tenants, entities, calls := make([]string, n), make([]string, n), make([]string, n),
			make([]string, n), make([]string, n), make([]string, n)
		values, ats, externals := make([]float64, n), make([]time.Time, n), make([]string, n)
		for i, o := range outs {
			ids[i], names[i], units[i], tenants[i], entities[i], calls[i] = core.NewID(), o.Name, o.Unit, o.Tenant, o.Entity, o.CallID
			values[i], ats[i], externals[i] = o.Value, o.At, o.ExternalID
		}
		tag, err := tx.Exec(ctx, insertOutcomes, project, ids, names, units, tenants, entities, calls, values, ats, externals)
		if err != nil {
			return pgError(err, "", "")
		}
		inserted = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return inserted, duplicates + int64(len(outs)) - inserted, nil
}

// ListOutcomes answers one page of outcomes, newest first by when they happened, and the next cursor: ""
// on the last page. Limit 0 means 100, and a page holds at most 500. A cursor this did not return is ErrInvalid.
func (s *PG) ListOutcomes(ctx context.Context, project string, f core.OutcomeFilter) ([]core.Outcome, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 500)
	where, args := []string{"project = $1"}, []any{project}
	cond := func(sql string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	for _, eq := range []struct{ col, v string }{{"name", f.Name}, {"unit_key", f.Unit}, {"tenant", f.Tenant}, {"entity", f.Entity}} {
		if eq.v != "" {
			cond(eq.col+" = $%d", eq.v)
		}
	}
	if !f.Since.IsZero() {
		cond("occurred_at >= $%d", f.Since)
	}
	if f.Cursor != "" {
		at, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return nil, "", err
		}
		args = append(args, at, id)
		where = append(where, fmt.Sprintf("(occurred_at, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, _ := s.pool.Query(ctx, `SELECT id::text, name, unit_key, tenant, entity, call_id, value, occurred_at, external_id, received_at
		FROM ab_outcomes WHERE `+strings.Join(where, " AND ")+fmt.Sprintf(` ORDER BY occurred_at DESC, id DESC LIMIT $%d`, len(args)), args...)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Outcome, error) {
		var o core.Outcome
		var external *string
		err := row.Scan(&o.ID, &o.Name, &o.Unit, &o.Tenant, &o.Entity, &o.CallID, &o.Value, &o.At, &external, &o.ReceivedAt)
		if external != nil {
			o.ExternalID = *external
		}
		o.At, o.ReceivedAt = o.At.UTC(), o.ReceivedAt.UTC()
		return o, err
	})
	if err != nil {
		return nil, "", err
	}
	if out == nil {
		out = []core.Outcome{}
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.At.Format(time.RFC3339Nano) + "|" + last.ID))
	}
	return out, next, nil
}
