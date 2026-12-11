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

// The A/B archive's import. Nothing on the call path or in the snapshot reads these tables.

const abArchiveChunk = 1000 // rows per transaction of an import

// abArchiveUpsertSQL upserts experiments by external_id and returns, for each row it inserted or changed, whether it
// inserted it; a row whose fields are all equal is left alone and returns nothing.
const abArchiveUpsertSQL = `INSERT INTO ab_archive_experiments AS e (project, name, tenant, kind, title, hypothesis,
  primary_metric, arms, status, decision, started_at, ended_at, origin_at, origin_by, meta, external_id, imported_by)
SELECT $1, u.name, u.tenant, u.kind, u.title, u.hypothesis, u.primary_metric, u.arms::jsonb, u.status, u.decision::jsonb,
  u.started_at, u.ended_at, u.origin_at, u.origin_by, u.meta::jsonb, u.external_id, $2
FROM unnest($3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[], $10::text[], $11::text[],
  $12::timestamptz[], $13::timestamptz[], $14::timestamptz[], $15::text[], $16::text[], $17::text[])
  AS u(name, tenant, kind, title, hypothesis, primary_metric, arms, status, decision, started_at, ended_at, origin_at,
  origin_by, meta, external_id)
ON CONFLICT (project, external_id) DO UPDATE SET name = EXCLUDED.name, tenant = EXCLUDED.tenant, kind = EXCLUDED.kind,
  title = EXCLUDED.title, hypothesis = EXCLUDED.hypothesis, primary_metric = EXCLUDED.primary_metric, arms = EXCLUDED.arms,
  status = EXCLUDED.status, decision = EXCLUDED.decision, started_at = EXCLUDED.started_at, ended_at = EXCLUDED.ended_at,
  origin_at = EXCLUDED.origin_at, origin_by = EXCLUDED.origin_by, meta = EXCLUDED.meta, imported_at = now(),
  imported_by = EXCLUDED.imported_by
WHERE (e.name, e.tenant, e.kind, e.title, e.hypothesis, e.primary_metric, e.arms, e.status, e.decision, e.started_at,
  e.ended_at, e.origin_at, e.origin_by, e.meta) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.tenant, EXCLUDED.kind,
  EXCLUDED.title, EXCLUDED.hypothesis, EXCLUDED.primary_metric, EXCLUDED.arms, EXCLUDED.status, EXCLUDED.decision,
  EXCLUDED.started_at, EXCLUDED.ended_at, EXCLUDED.origin_at, EXCLUDED.origin_by, EXCLUDED.meta)
RETURNING xmax = 0`

const abArchiveReadoutsSQL = `INSERT INTO ab_archive_readouts (project, experiment, at, payload, external_id)
SELECT $1, u.experiment, u.at, u.payload::jsonb, u.external_id
FROM unnest($2::text[], $3::timestamptz[], $4::text[], $5::text[]) AS u(experiment, at, payload, external_id)
ON CONFLICT (project, external_id) DO NOTHING`

const abArchiveAssignmentsSQL = `INSERT INTO ab_archive_assignments (project, experiment, unit_key, arm, at, meta, external_id)
SELECT $1, u.experiment, u.unit_key, u.arm, u.at, u.meta::jsonb, u.external_id
FROM unnest($2::text[], $3::text[], $4::text[], $5::timestamptz[], $6::text[], $7::text[])
  AS u(experiment, unit_key, arm, at, meta, external_id)
ON CONFLICT (project, external_id) DO NOTHING`

// ArchivedExperimentNames answers the names of names that the project's A/B archive holds.
func (s *PG) ArchivedExperimentNames(ctx context.Context, project string, names []string) ([]string, error) {
	rows, _ := s.pool.Query(ctx, `SELECT name FROM ab_archive_experiments WHERE project = $1 AND name = ANY($2)`, project, names)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ImportABArchive writes in to the project's A/B archive, as by: experiments first, then readouts, then assignments,
// 1,000 rows per transaction. Chunks committed before a failed one stay. With dryRun every chunk runs in one
// transaction, the child foreign keys deferred, that rolls back.
func (s *PG) ImportABArchive(ctx context.Context, project, by string, in core.ABArchiveImport, dryRun bool) (core.ABArchiveResult, error) {
	res := core.ABArchiveResult{DryRun: dryRun}
	if err := s.abArchiveRenames(ctx, project, in, &res); err != nil {
		return res, err
	}
	var steps []func(tx pgx.Tx) error
	for chunk := range slices.Chunk(in.Experiments, abArchiveChunk) {
		steps = append(steps, func(tx pgx.Tx) error { return abArchiveExperimentChunk(ctx, tx, project, by, chunk, &res) })
	}
	for chunk := range slices.Chunk(in.Readouts, abArchiveChunk) {
		steps = append(steps, func(tx pgx.Tx) error { return abArchiveReadoutChunk(ctx, tx, project, chunk, &res.Readouts) })
	}
	for chunk := range slices.Chunk(in.Assignments, abArchiveChunk) {
		steps = append(steps, func(tx pgx.Tx) error { return abArchiveAssignmentChunk(ctx, tx, project, chunk, &res.Assignments) })
	}
	if dryRun {
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET CONSTRAINTS ALL DEFERRED"); err != nil {
				return err
			}
			for _, step := range steps {
				if err := step(tx); err != nil {
					return err
				}
			}
			return errDryRun
		})
		return res, err
	}
	for _, step := range steps {
		if err := s.writeTx(ctx, nil, step); err != nil {
			return res, err
		}
	}
	return res, nil
}

// abArchiveRenames sets res.Renamed to the archived names the import's experiment lines rename, and refuses an
// import whose readout or assignment names an archived experiment by the name an experiment line of the same import
// renames it from: its foreign key would fail once the rename is written. It reads before anything is written, so a
// refused import stores nothing, and a dry run refuses it too.
func (s *PG) abArchiveRenames(ctx context.Context, project string, in core.ABArchiveImport, res *core.ABArchiveResult) error {
	if len(in.Experiments) == 0 {
		return nil
	}
	lines := make(map[string]core.ABArchiveExperiment, len(in.Experiments)) // external_id -> its experiment line
	names := make(map[string]bool, len(in.Experiments))
	ids := make([]string, len(in.Experiments))
	for i, e := range in.Experiments {
		lines[e.ExternalID], names[e.Name], ids[i] = e, true, e.ExternalID
	}
	gone := map[string]core.ABArchiveExperiment{} // a stored name this import renames away, to the line renaming it
	rows, _ := s.pool.Query(ctx, `SELECT name, external_id FROM ab_archive_experiments WHERE project = $1 AND external_id = ANY($2)`, project, ids)
	var name, id string
	if _, err := pgx.ForEachRow(rows, []any{&name, &id}, func() error {
		if e := lines[id]; e.Name != name && !names[name] {
			gone[name] = e
			if res.Renamed == nil {
				res.Renamed = map[string]string{}
			}
			res.Renamed[name] = e.Name
		}
		return nil
	}); err != nil {
		return err
	}
	if len(gone) == 0 {
		return nil
	}
	stale := func(experiment string) error {
		if e, ok := gone[experiment]; ok {
			return core.Errorf(core.ErrInvalid, "line %d: this line renames experiment %s to %s, but a readout or an assignment of this body still names %s",
				e.Line, experiment, e.Name, experiment)
		}
		return nil
	}
	for _, r := range in.Readouts {
		if err := stale(r.Experiment); err != nil {
			return err
		}
	}
	for _, a := range in.Assignments {
		if err := stale(a.Experiment); err != nil {
			return err
		}
	}
	return nil
}

// abArchiveExperimentChunk upserts one chunk of experiments and adds its counts to res. A name the archive holds
// under another external_id is ErrInvalid naming the line.
func abArchiveExperimentChunk(ctx context.Context, tx pgx.Tx, project, by string, chunk []core.ABArchiveExperiment, res *core.ABArchiveResult) error {
	n := len(chunk)
	names := make([]string, n)
	for i, e := range chunk {
		names[i] = e.Name
	}
	held := map[string]string{} // name -> its stored external_id
	rows, _ := tx.Query(ctx, `SELECT name, external_id FROM ab_archive_experiments WHERE project = $1 AND name = ANY($2)`, project, names)
	var name, id string
	if _, err := pgx.ForEachRow(rows, []any{&name, &id}, func() error {
		held[name] = id
		return nil
	}); err != nil {
		return err
	}
	tenants, kinds, titles, hypotheses, metrics := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	arms, statuses, bys, externals := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	decisions, metas := make([]*string, n), make([]*string, n)
	started, ended, origins := make([]*time.Time, n), make([]*time.Time, n), make([]time.Time, n)
	for i, e := range chunk {
		if id, ok := held[e.Name]; ok && id != e.ExternalID {
			return core.Errorf(core.ErrInvalid, "line %d: experiment %s is archived with external_id %q, not %q", e.Line, e.Name, id, e.ExternalID)
		}
		armsJSON, err := json.Marshal(e.Arms)
		if err != nil {
			return err
		}
		tenants[i], kinds[i], titles[i], hypotheses[i], metrics[i] = e.Tenant, e.Kind, e.Title, e.Hypothesis, e.PrimaryMetric
		arms[i], statuses[i], bys[i], externals[i] = string(armsJSON), e.Status, e.OriginBy, e.ExternalID
		decisions[i], metas[i] = abArchiveJSON(e.Decision, ""), abArchiveJSON(e.Meta, "{}")
		started[i], ended[i], origins[i] = e.StartedAt, e.EndedAt, e.OriginAt
	}
	rows, _ = tx.Query(ctx, abArchiveUpsertSQL, project, by, names, tenants, kinds, titles, hypotheses, metrics, arms, statuses,
		decisions, started, ended, origins, bys, metas, externals)
	var inserted bool
	var changed int64
	if _, err := pgx.ForEachRow(rows, []any{&inserted}, func() error {
		changed++
		if inserted {
			res.Experiments.Inserted++
		} else {
			res.Experiments.Updated++
		}
		return nil
	}); err != nil {
		return pgError(err, "", "")
	}
	res.Experiments.Unchanged += int64(n) - changed
	return nil
}

func abArchiveReadoutChunk(ctx context.Context, tx pgx.Tx, project string, chunk []core.ABArchiveReadout, c *core.ABArchiveRowCounts) error {
	n := len(chunk)
	experiments, ats, payloads, externals := make([]string, n), make([]time.Time, n), make([]string, n), make([]string, n)
	for i, r := range chunk {
		experiments[i], ats[i], payloads[i], externals[i] = r.Experiment, r.At, string(r.Payload), r.ExternalID
	}
	tag, err := tx.Exec(ctx, abArchiveReadoutsSQL, project, experiments, ats, payloads, externals)
	if err != nil {
		return pgError(err, "", "")
	}
	c.Inserted += tag.RowsAffected()
	c.Skipped += int64(n) - tag.RowsAffected()
	return nil
}

func abArchiveAssignmentChunk(ctx context.Context, tx pgx.Tx, project string, chunk []core.ABArchiveAssignment, c *core.ABArchiveRowCounts) error {
	n := len(chunk)
	experiments, units, arms, metas, externals := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	ats := make([]time.Time, n)
	for i, a := range chunk {
		experiments[i], units[i], arms[i], ats[i], externals[i] = a.Experiment, a.UnitKey, a.Arm, a.At, a.ExternalID
		metas[i] = *abArchiveJSON(a.Meta, "{}")
	}
	tag, err := tx.Exec(ctx, abArchiveAssignmentsSQL, project, experiments, units, arms, ats, metas, externals)
	if err != nil {
		return pgError(err, "", "")
	}
	c.Inserted += tag.RowsAffected()
	c.Skipped += int64(n) - tag.RowsAffected()
	return nil
}

// abArchiveJSON is raw as jsonb text, or def when raw is absent or null (nil for SQL NULL when def is "").
func abArchiveJSON(raw json.RawMessage, def string) *string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		if def == "" {
			return nil
		}
		return &def
	}
	s := string(t)
	return &s
}
