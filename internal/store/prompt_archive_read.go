// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Reading the prompt archive. Lists and counts follow prompt_archive_names: tenant, then name in byte order.

// promptArchiveWhere is the WHERE of a list or count and its arguments: the project, the tenant, and the name
// prefix as the byte range [prefix, prefix with its last byte plus one).
func promptArchiveWhere(project string, f core.PromptArchiveFilter) (string, []any) {
	where, args := "project = $1", []any{project}
	if f.ByTenant {
		args = append(args, f.Tenant)
		where += " AND tenant = $" + strconv.Itoa(len(args))
	}
	if f.Prefix != "" {
		end := []byte(f.Prefix)
		end[len(end)-1]++ // a prefix is of the prompt-name alphabet, so its last byte is far below 0xff
		args = append(args, f.Prefix, string(end))
		where += fmt.Sprintf(` AND name COLLATE "C" >= $%d AND name COLLATE "C" < $%d`, len(args)-1, len(args))
	}
	return where, args
}

// ListPromptArchive answers up to f.Limit archived prompts matching f after f.After.
func (s *PG) ListPromptArchive(ctx context.Context, project string, f core.PromptArchiveFilter) ([]core.ArchivedPromptSummary, error) {
	where, args := promptArchiveWhere(project, f)
	if f.After != nil {
		args = append(args, f.After.Tenant, f.After.Name)
		where += fmt.Sprintf(` AND (tenant, name COLLATE "C") > ($%d, $%d)`, len(args)-1, len(args))
	}
	args = append(args, f.Limit)
	rows, _ := s.pool.Query(ctx, `SELECT tenant, name COLLATE "C", count(*), min(origin_at), max(origin_at),
		(array_agg(source ORDER BY version DESC))[1]
		FROM prompt_archive WHERE `+where+`
		GROUP BY 1, 2 ORDER BY 1, 2 LIMIT $`+strconv.Itoa(len(args)), args...)
	out := []core.ArchivedPromptSummary{}
	var p core.ArchivedPromptSummary
	_, err := pgx.ForEachRow(rows, []any{&p.Tenant, &p.Name, &p.Versions, &p.OldestAt, &p.NewestAt, &p.Source}, func() error {
		p.ReadOnly = true
		out = append(out, p)
		return nil
	})
	return out, err
}

// CountPromptArchive answers how many archived prompts and tenants f matches, from prompt_archive_names alone.
func (s *PG) CountPromptArchive(ctx context.Context, project string, f core.PromptArchiveFilter) (core.PromptArchiveCount, error) {
	where, args := promptArchiveWhere(project, f)
	var c core.PromptArchiveCount
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT tenant)
		FROM (SELECT DISTINCT tenant, name COLLATE "C" FROM prompt_archive WHERE `+where+`) n`, args...).Scan(&c.Prompts, &c.Tenants)
	return c, err
}

// ListArchivedPromptVersions answers up to limit versions of (tenant, name) above after, oldest first, holding at
// most maxStored bytes of spec and meta as stored and always the first, and whether it stopped at maxStored with more
// versions left. Rows are read one at a time and the read stops at the budget, so memory holds the budget, not limit
// versions of up to about 1.5 MiB each.
func (s *PG) ListArchivedPromptVersions(ctx context.Context, project, tenant, name string, after int64, limit, maxStored int) ([]core.ArchivedPromptVersion, bool, error) {
	rows, _ := s.pool.Query(ctx, `SELECT version, spec, source, origin_at, origin_by, meta, external_id, imported_at, imported_by
		FROM prompt_archive WHERE project = $1 AND tenant = $2 AND name = $3 AND version > $4 ORDER BY version LIMIT $5`,
		project, tenant, name, after, limit)
	defer rows.Close()
	out := []core.ArchivedPromptVersion{}
	size := 0
	for rows.Next() {
		var v core.ArchivedPromptVersion
		if err := rows.Scan(&v.Version, &v.Spec, &v.Source, &v.OriginAt, &v.OriginBy, &v.Meta, &v.ExternalID, &v.ImportedAt,
			&v.ImportedBy); err != nil {
			return nil, false, err
		}
		if size += len(v.Spec) + len(v.Meta); len(out) > 0 && size > maxStored {
			return out, true, nil
		}
		out = append(out, v)
	}
	return out, false, rows.Err()
}
