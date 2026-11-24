// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// GetObjectVersions returns the change rows that wrote the given versions of objects of one kind, in one query,
// sorted by name and version. Version N of an object is read back from the change row that wrote it, its after. A
// version that was a delete, or was never written, is left out, and a version asked twice comes back once. No refs
// give nil.
func (s *PG) GetObjectVersions(ctx context.Context, project string, kind core.Kind, refs []core.ObjectVersionRef) ([]core.Change, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	names := make([]string, len(refs))
	versions := make([]int64, len(refs))
	for i, r := range refs {
		names[i], versions[i] = r.Name, r.Version
	}
	// A delete's after is SQL NULL. A JSON null is left out too, should one ever be written.
	rows, _ := s.pool.Query(ctx, `SELECT `+changeColumns+` FROM registry_changes
		WHERE project = $1 AND kind = $2 AND after IS NOT NULL AND after <> 'null'::jsonb
		  AND (name, version) IN (SELECT * FROM unnest($3::text[], $4::bigint[]))
		ORDER BY name COLLATE "C", version`, project, string(kind), names, versions)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Change, error) { return scanChange(row) })
}
