// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Stored picks: the core.PickStore methods. A pick lives in its own table, not in the registry; each write has a
// change row of kind pick, which is audited and not revertible.

const pickColumns = `project, operation, group_name, tenant, entity, model, set_at, set_by`

// maxPickText is the most bytes a pick's tenant or entity may have, as X-Bobr-Tenant and X-Bobr-Entity.
const maxPickText = 256

// defaultPickLimit and maxPickLimit bound one page of ListPicks.
const (
	defaultPickLimit = 100
	maxPickLimit     = 500
)

func scanPick(row pgx.Row) (core.Pick, error) {
	var p core.Pick
	err := row.Scan(&p.Project, &p.Operation, &p.Group, &p.Tenant, &p.Entity, &p.Model, &p.SetAt, &p.SetBy)
	p.SetAt = p.SetAt.UTC()
	return p, err
}

// pickName is a pick's change row name: "operation=support.pickable tenant=t2 entity=e9", or "group=support ...";
// the parts that are empty are left out. It is a label: the change's JSON holds the exact values.
func pickName(p core.Pick) string {
	var parts []string
	for _, f := range [][2]string{{"operation", p.Operation}, {"group", p.Group}, {"tenant", p.Tenant}, {"entity", p.Entity}} {
		if f[1] != "" {
			parts = append(parts, f[0]+"="+f[1])
		}
	}
	return strings.Join(parts, " ")
}

// pickJSON is what a pick's change row holds: {"operation","group","tenant","entity","model"}, empty ones left out.
func pickJSON(p core.Pick) []byte {
	b, _ := json.Marshal(struct {
		Operation string `json:"operation,omitempty"`
		Group     string `json:"group,omitempty"`
		Tenant    string `json:"tenant,omitempty"`
		Entity    string `json:"entity,omitempty"`
		Model     string `json:"model,omitempty"`
	}{p.Operation, p.Group, p.Tenant, p.Entity, p.Model})
	return b
}

// checkPick refuses a pick the table must never hold, each with core.Errorf(core.ErrInvalid, ...): checkPickScope,
// a tenant or entity no call can carry (core.ValidTenant), a model that is not a name. DeletePick checks only the
// scope, so a pick stored before the ValidTenant rule can still be deleted.
func checkPick(p core.Pick) error {
	if err := checkPickScope(p); err != nil {
		return err
	}
	for _, f := range [][2]string{{"tenant", p.Tenant}, {"entity", p.Entity}} {
		if !core.ValidTenant(f[1]) {
			return core.Errorf(core.ErrInvalid, "%s must be at most %d bytes of plain text, with no space at either end", f[0], maxPickText)
		}
	}
	if !core.ValidName(p.Model) {
		return invalidName("model", p.Model)
	}
	return nil
}

// checkPickScope is checkPick without the model: exactly one of operation and group, a valid name, and a tenant,
// an entity or both, each plain text of at most 256 bytes. DeletePick needs only this.
func checkPickScope(p core.Pick) error {
	switch {
	case p.Operation != "" && p.Group != "":
		return core.Errorf(core.ErrInvalid, "a pick names an operation or a group, not both")
	case p.Operation == "" && p.Group == "":
		return core.Errorf(core.ErrInvalid, "a pick names an operation or a group")
	case p.Operation != "" && !core.ValidName(p.Operation):
		return invalidName("operation", p.Operation)
	case p.Group != "" && !core.ValidName(p.Group):
		return invalidName("group", p.Group)
	case p.Tenant == "" && p.Entity == "":
		return core.Errorf(core.ErrInvalid, "a pick names a tenant, an entity or both")
	}
	for _, f := range [][2]string{{"tenant", p.Tenant}, {"entity", p.Entity}} {
		if !pickText(f[1]) {
			return core.Errorf(core.ErrInvalid, "%s must be at most %d bytes of plain text", f[0], maxPickText)
		}
	}
	return nil
}

// pickText reports whether v is at most 256 bytes of valid UTF-8 with no control characters.
func pickText(v string) bool {
	return len(v) <= maxPickText && utf8.ValidString(v) && !strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// PutPick upserts p and writes one change row of kind pick. An unchanged pick writes nothing and answers a nil
// Change. A new pick past core.MaxPicks is ErrConflict; replacing one at the cap works. The project's write lock,
// which writeTx takes first, makes the count and the upsert hold under concurrent writes. set_by is a.Actor:
// p.SetBy and p.SetAt are ignored.
func (s *PG) PutPick(ctx context.Context, p core.Pick, a core.Audit) (*core.Pick, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	if err := checkPick(p); err != nil {
		return nil, nil, err
	}
	var stored core.Pick
	var ch *core.Change
	err := s.writeTx(ctx, []string{p.Project}, func(tx pgx.Tx) error {
		old, err := scanPick(tx.QueryRow(ctx, `SELECT `+pickColumns+` FROM picks
			WHERE project = $1 AND operation = $2 AND group_name = $3 AND tenant = $4 AND entity = $5`,
			p.Project, p.Operation, p.Group, p.Tenant, p.Entity))
		var before []byte
		switch {
		case err == nil && old.Model == p.Model:
			stored = old
			return nil
		case err == nil:
			before = pickJSON(old)
		case errors.Is(err, pgx.ErrNoRows):
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM picks WHERE project = $1`, p.Project).Scan(&n); err != nil {
				return err
			}
			if n >= core.MaxPicks {
				return core.Errorf(core.ErrConflict, "the project has %d stored picks, the most it may have", core.MaxPicks)
			}
		default:
			return err
		}
		stored, err = scanPick(tx.QueryRow(ctx, `INSERT INTO picks (project, operation, group_name, tenant, entity, model, set_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (project, operation, group_name, tenant, entity)
			DO UPDATE SET model = excluded.model, set_at = now(), set_by = excluded.set_by
			RETURNING `+pickColumns, p.Project, p.Operation, p.Group, p.Tenant, p.Entity, p.Model, a.Actor))
		if err != nil {
			return pgError(err, "", "")
		}
		ch, err = auditedChange(ctx, tx, p.Project, core.KindPick, pickName(stored), before, pickJSON(stored), a)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &stored, ch, nil
}

// DeletePick deletes the pick with p's project, operation, group, tenant and entity, with one change row. p.Model is
// not read. No such pick is ErrNotFound.
func (s *PG) DeletePick(ctx context.Context, p core.Pick, a core.Audit) (*core.Pick, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	if err := checkPickScope(p); err != nil {
		return nil, nil, err
	}
	var gone core.Pick
	var ch *core.Change
	err := s.writeTx(ctx, []string{p.Project}, func(tx pgx.Tx) error {
		var err error
		gone, err = scanPick(tx.QueryRow(ctx, `DELETE FROM picks
			WHERE project = $1 AND operation = $2 AND group_name = $3 AND tenant = $4 AND entity = $5
			RETURNING `+pickColumns, p.Project, p.Operation, p.Group, p.Tenant, p.Entity))
		if err != nil {
			return pgError(err, "there is no stored pick for this scope", "")
		}
		ch, err = auditedChange(ctx, tx, p.Project, core.KindPick, pickName(gone), pickJSON(gone), nil, a)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &gone, ch, nil
}

// ListPicks answers the project's picks that match f, ordered bytewise by operation, group, tenant and entity, and
// the cursor of the next page ("" for none). Limit 0 is 100; it must be from 1 to 500. The cursor is the base64url
// (no padding) of the page's last pick's four values joined with "\x00".
func (s *PG) ListPicks(ctx context.Context, project string, f core.PickFilter) ([]core.Pick, string, error) {
	limit := f.Limit
	switch {
	case limit == 0:
		limit = defaultPickLimit
	case limit < 0 || limit > maxPickLimit:
		return nil, "", core.Errorf(core.ErrInvalid, "limit must be from 1 to %d, not %d", maxPickLimit, f.Limit)
	}
	where, args := []string{"project = $1"}, []any{project}
	for _, eq := range [][2]string{{"operation", f.Operation}, {"group_name", f.Group}, {"tenant", f.Tenant}, {"entity", f.Entity}} {
		if eq[1] != "" {
			args = append(args, eq[1])
			where = append(where, fmt.Sprintf("%s = $%d", eq[0], len(args)))
		}
	}
	const key = `(operation COLLATE "C", group_name COLLATE "C", tenant COLLATE "C", entity COLLATE "C")`
	if f.Cursor != "" {
		after, err := decodePickCursor(f.Cursor)
		if err != nil {
			return nil, "", err
		}
		n := len(args)
		args = append(args, after[0], after[1], after[2], after[3])
		where = append(where, fmt.Sprintf(`%s > ($%d, $%d, $%d, $%d)`, key, n+1, n+2, n+3, n+4))
	}
	args = append(args, limit+1)
	rows, _ := s.pool.Query(ctx, `SELECT `+pickColumns+` FROM picks WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY operation COLLATE "C", group_name COLLATE "C", tenant COLLATE "C", entity COLLATE "C" LIMIT $%d`, len(args)),
		args...)
	picks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Pick, error) { return scanPick(row) })
	if err != nil {
		return nil, "", err
	}
	if picks == nil {
		picks = []core.Pick{}
	}
	next := ""
	if len(picks) > limit {
		picks = picks[:limit]
		last := picks[limit-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{last.Operation, last.Group, last.Tenant, last.Entity}, "\x00")))
	}
	return picks, next, nil
}

// decodePickCursor reads a cursor ListPicks gave: the four values of the last pick of the page before. A
// forged cursor that is not UTF-8 is refused here: Postgres would refuse it as text, a 500, not this 400.
func decodePickCursor(c string) ([]string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	parts := strings.Split(string(b), "\x00")
	if err != nil || len(parts) != 4 || !utf8.Valid(b) {
		return nil, core.Errorf(core.ErrInvalid, "the cursor is not one this route gave")
	}
	return parts, nil
}
