// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The prompt archive's import. The registry, its snapshot and the call path never read prompt_archive.

const promptArchiveChunk = 1000 // lines per transaction of an import

// promptArchiveNewestSQL answers, for each (tenant, name) of a chunk the archive holds, its newest version and that
// version's origin_at: one backward step on the primary key per name.
const promptArchiveNewestSQL = `SELECT k.tenant, k.name, n.version, n.origin_at
FROM unnest($2::text[], $3::text[]) AS k(tenant, name)
CROSS JOIN LATERAL (SELECT a.version, a.origin_at FROM prompt_archive a
  WHERE a.project = $1 AND a.tenant = k.tenant AND a.name = k.name ORDER BY a.version DESC LIMIT 1) n`

const promptArchiveInsertSQL = `INSERT INTO prompt_archive (project, tenant, name, version, spec, source, origin_at, origin_by,
  meta, external_id, imported_by)
SELECT $1, u.tenant, u.name, u.version, u.spec::jsonb, u.source, u.origin_at, u.origin_by, u.meta::jsonb, u.external_id, $2
FROM unnest($3::text[], $4::text[], $5::bigint[], $6::text[], $7::text[], $8::timestamptz[], $9::text[], $10::text[], $11::text[])
  AS u(tenant, name, version, spec, source, origin_at, origin_by, meta, external_id)
ON CONFLICT (project, external_id) DO NOTHING`

// ImportPromptArchive appends lines to the project's prompt archive as by, 1,000 per transaction. Chunks committed
// before a failed one stay; their lines are skipped by external_id when the import runs again.
func (s *PG) ImportPromptArchive(ctx context.Context, project, by string, lines []core.ArchivedPrompt, dryRun bool) (core.PromptArchiveResult, error) {
	res := core.PromptArchiveResult{DryRun: dryRun}
	if dryRun {
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			for chunk := range slices.Chunk(lines, promptArchiveChunk) {
				if err := promptArchiveWriteChunk(ctx, tx, project, by, chunk, &res); err != nil {
					return err
				}
			}
			return errDryRun
		})
		return res, err
	}
	for chunk := range slices.Chunk(lines, promptArchiveChunk) {
		if err := s.writeTx(ctx, nil, func(tx pgx.Tx) error { return promptArchiveWriteChunk(ctx, tx, project, by, chunk, &res) }); err != nil {
			return res, err
		}
	}
	return res, nil
}

// promptArchiveWriteChunk appends one chunk under the project's archive lock, which every import of the project
// takes before it reads the newest versions, so two imports never number the same version.
func promptArchiveWriteChunk(ctx context.Context, tx pgx.Tx, project, by string, chunk []core.ArchivedPrompt, res *core.PromptArchiveResult) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bobr.prompt_archive'), hashtext($1))", project); err != nil {
		return err
	}
	ids := make([]string, len(chunk))
	for i, l := range chunk {
		ids[i] = l.ExternalID
	}
	rows, _ := tx.Query(ctx, `SELECT external_id FROM prompt_archive WHERE project = $1 AND external_id = ANY($2)`, project, ids)
	stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	skip := map[string]bool{}
	for _, id := range stored {
		skip[id] = true
	}

	type key struct{ tenant, name string }
	type newest struct {
		version int64
		at      time.Time
	}
	var tenants, names []string
	last := map[key]newest{}
	for _, l := range chunk {
		if _, ok := last[key{l.Tenant, l.Name}]; !ok {
			last[key{l.Tenant, l.Name}] = newest{}
			tenants, names = append(tenants, l.Tenant), append(names, l.Name)
		}
	}
	rows, _ = tx.Query(ctx, promptArchiveNewestSQL, project, tenants, names)
	var k key
	var n newest
	if _, err := pgx.ForEachRow(rows, []any{&k.tenant, &k.name, &n.version, &n.at}, func() error {
		last[k] = n
		return nil
	}); err != nil {
		return err
	}

	var add []core.ArchivedPrompt
	var versions []int64
	for _, l := range chunk {
		if skip[l.ExternalID] {
			res.Skipped++
			continue
		}
		skip[l.ExternalID] = true // a later line with this external_id is a repeat
		k := key{l.Tenant, l.Name}
		prev := last[k]
		if prev.version > 0 && l.OriginAt.Before(prev.at) {
			res.OutOfOrder++
		}
		last[k] = newest{prev.version + 1, l.OriginAt}
		add, versions = append(add, l), append(versions, prev.version+1)
	}
	if len(add) == 0 {
		return nil
	}
	m := len(add)
	ts, ns, specs, sources, bys, metas, externals := make([]string, m), make([]string, m), make([]string, m), make([]string, m),
		make([]string, m), make([]string, m), make([]string, m)
	ats := make([]time.Time, m)
	for i, l := range add {
		spec, err := json.Marshal(l.Spec)
		if err != nil {
			return err
		}
		ts[i], ns[i], specs[i], sources[i], bys[i], externals[i], ats[i] = l.Tenant, l.Name, string(spec), l.Source, l.OriginBy, l.ExternalID, l.OriginAt
		metas[i] = "{}"
		if t := bytes.TrimSpace(l.Meta); len(t) > 0 && string(t) != "null" {
			metas[i] = string(t)
		}
	}
	tag, err := tx.Exec(ctx, promptArchiveInsertSQL, project, by, ts, ns, versions, specs, sources, ats, bys, metas, externals)
	if err != nil {
		return pgError(err, "", "")
	}
	res.Inserted += tag.RowsAffected()
	return nil
}
