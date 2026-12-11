// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B archive's reads. They read only the three archive tables.

// CountABArchive answers how many experiments the project's A/B archive holds.
func (s *PG) CountABArchive(ctx context.Context, project string) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ab_archive_experiments WHERE project = $1`, project).Scan(&n)
	return n, err
}

// ListABArchive answers one page of the project's A/B archive, newest origin_at first, then by name, with each
// experiment's readout and assignment counts. Limit 0 means 50; a page holds at most 500.
func (s *PG) ListABArchive(ctx context.Context, project string, f core.ABArchiveFilter) (core.ABArchivePage, error) {
	page := core.ABArchivePage{Experiments: []core.ABArchiveSummary{}}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	var after time.Time
	var afterName string
	if f.Cursor != "" {
		var err error
		if after, afterName, err = abArchiveCursorRead(f.Cursor); err != nil {
			return page, err
		}
	}
	where, args := []string{"e.project = $1"}, []any{project}
	cond := func(sql string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	if f.Tenant != "" {
		cond("e.tenant = $%d", f.Tenant)
	}
	if f.Kind != "" {
		cond("e.kind = $%d", f.Kind)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ab_archive_experiments e WHERE `+strings.Join(where, " AND "), args...).
		Scan(&page.Total); err != nil {
		return page, err
	}
	if f.Cursor != "" {
		args = append(args, after, afterName)
		where = append(where, fmt.Sprintf("(e.origin_at < $%d OR (e.origin_at = $%d AND e.name > $%d))", len(args)-1, len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, _ := s.pool.Query(ctx, `SELECT e.name, e.tenant, e.kind, e.title, e.status, e.primary_metric, jsonb_array_length(e.arms),
		e.started_at, e.ended_at, e.origin_at, e.origin_by,
		(SELECT count(*) FROM ab_archive_readouts r WHERE r.project = e.project AND r.experiment = e.name),
		(SELECT count(*) FROM ab_archive_assignments a WHERE a.project = e.project AND a.experiment = e.name)
		FROM ab_archive_experiments e WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY e.origin_at DESC, e.name LIMIT $%d`, len(args)), args...)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.ABArchiveSummary, error) {
		x := core.ABArchiveSummary{ReadOnly: true}
		err := row.Scan(&x.Name, &x.Tenant, &x.Kind, &x.Title, &x.Status, &x.PrimaryMetric, &x.Arms, &x.StartedAt, &x.EndedAt,
			&x.OriginAt, &x.OriginBy, &x.Readouts, &x.Assignments)
		x.StartedAt, x.EndedAt, x.OriginAt = utcPtr(x.StartedAt), utcPtr(x.EndedAt), x.OriginAt.UTC()
		return x, err
	})
	if err != nil {
		return page, err
	}
	if len(out) > limit {
		out = out[:limit]
		page.NextCursor = ABArchiveCursor(out[limit-1])
	}
	if out != nil {
		page.Experiments = out
	}
	return page, nil
}

// ABArchiveCursor is the cursor of the list page that starts after e: base64url of "<origin_at RFC 3339 with
// nanoseconds>|<name>". A route that cuts a page short sets it from the last experiment it keeps.
func ABArchiveCursor(e core.ABArchiveSummary) string {
	return base64.RawURLEncoding.EncodeToString([]byte(e.OriginAt.Format(time.RFC3339Nano) + "|" + e.Name))
}

// abArchiveCursorRead reads a cursor ABArchiveCursor wrote.
func abArchiveCursorRead(c string) (time.Time, string, error) {
	bad := core.Errorf(core.ErrInvalid, "the cursor is not one this server returned")
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", bad
	}
	ts, name, ok := strings.Cut(string(b), "|")
	at, err := time.Parse(time.RFC3339Nano, ts)
	if !ok || err != nil || !core.ValidPromptName(name) {
		return time.Time{}, "", bad
	}
	return at, name, nil
}

// utcPtr is t in UTC, or nil when t is nil.
func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// GetABArchive answers one archived experiment, its oldest readouts past after (nil for the first), at most
// maxReadouts holding at most maxPayload bytes of payloads as stored and always the first, and its assignments per
// arm.
func (s *PG) GetABArchive(ctx context.Context, project, name string, after *core.ABArchiveReadoutKey, maxReadouts, maxPayload int) (*core.ABArchiveDetail, error) {
	d := core.ABArchiveDetail{ReadOnly: true, AssignmentsByArm: map[string]int64{}}
	e := &d.ABArchiveExperiment
	var arms, decision, meta []byte
	err := s.pool.QueryRow(ctx, `SELECT name, tenant, kind, title, hypothesis, primary_metric, arms, status, decision, started_at,
		ended_at, origin_at, origin_by, meta, external_id, imported_at, imported_by
		FROM ab_archive_experiments WHERE project = $1 AND name = $2`, project, name).Scan(&e.Name, &e.Tenant, &e.Kind, &e.Title,
		&e.Hypothesis, &e.PrimaryMetric, &arms, &e.Status, &decision, &e.StartedAt, &e.EndedAt, &e.OriginAt, &e.OriginBy, &meta,
		&e.ExternalID, &d.ImportedAt, &d.ImportedBy)
	if err != nil {
		return nil, pgError(err, "the archive holds no experiment "+name, "")
	}
	if err := json.Unmarshal(arms, &e.Arms); err != nil {
		return nil, err
	}
	e.Decision, e.Meta = decision, meta
	e.StartedAt, e.EndedAt, e.OriginAt, d.ImportedAt = utcPtr(e.StartedAt), utcPtr(e.EndedAt), e.OriginAt.UTC(), d.ImportedAt.UTC()

	// Rows are read one at a time and the read stops at the budget, so memory holds the budget, not every payload.
	// A page past after starts at its key: at first, then external_id, as the readouts sort.
	where, args := "project = $1 AND experiment = $2", []any{project, name, maxReadouts + 1}
	if after != nil {
		where += " AND at >= $4 AND (at, external_id) > ($4, $5)"
		args = append(args, after.At, after.ExternalID)
	}
	rows, _ := s.pool.Query(ctx, `SELECT experiment, at, payload, external_id FROM ab_archive_readouts
		WHERE `+where+` ORDER BY at, external_id LIMIT $3`, args...)
	d.Readouts = []core.ABArchiveReadout{}
	size := 0
	for rows.Next() {
		var r core.ABArchiveReadout
		var payload []byte
		if err := rows.Scan(&r.Experiment, &r.At, &payload, &r.ExternalID); err != nil {
			rows.Close()
			return nil, err
		}
		if size += len(payload); len(d.Readouts) == maxReadouts || (len(d.Readouts) > 0 && size > maxPayload) {
			d.ReadoutsTruncated = true
			break
		}
		r.At, r.Payload = r.At.UTC(), payload
		d.Readouts = append(d.Readouts, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, _ = s.pool.Query(ctx, `SELECT arm, count(*) FROM ab_archive_assignments WHERE project = $1 AND experiment = $2 GROUP BY arm`,
		project, name)
	var arm string
	var n int64
	if _, err := pgx.ForEachRow(rows, []any{&arm, &n}, func() error {
		d.AssignmentsByArm[arm] = n
		return nil
	}); err != nil {
		return nil, err
	}
	return &d, nil
}
