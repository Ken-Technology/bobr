// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The eval store: core.EvalStore on *PG, one file per area. Each method answers its zero values and
// ErrNotBuilt until the evals task its comment names builds it.
var _ core.EvalStore = (*PG)(nil)

// Datasets and their cases. A dataset row is never removed: deleting it sets deleted, and creating
// the name again revives the row. A case row is never removed either: each write of a case closes
// its live row (valid_to) and inserts the new version, so a read as of a time sees the cases as
// they were then. Every write of one transaction uses one time, read once it holds the project's lock
// (txNow).

// maxCasesPerWrite is the most cases one PutCases takes.
const maxCasesPerWrite = 5000

// errNoCaseChange is what PutCases' transaction function returns when the batch adds and changes
// nothing: it rolls back, and PutCases answers the counts with no change.
var errNoCaseChange = errors.New("no case changed")

// errEvalKeysNotReady answers a method that seals, opens or fingerprints case text with keys that
// are not ready.
var errEvalKeysNotReady = errors.New("eval keys are not set")

// datasetQuery reads datasets with the counts of their live cases by side. The caller adds WHERE
// and GROUP BY d.project, d.name.
const datasetQuery = `SELECT d.name, d.kind, d.subject, d.operation, d.rubric, d.description, d.created_at,
	count(c.id), count(c.id) FILTER (WHERE c.split = 'dev'), count(c.id) FILTER (WHERE c.split = 'holdout')
	FROM eval_datasets d
	LEFT JOIN eval_cases c ON c.project = d.project AND c.dataset = d.name AND c.valid_to IS NULL`

func scanDataset(row pgx.Row) (core.Dataset, error) {
	var d core.Dataset
	err := row.Scan(&d.Name, &d.Kind, &d.Subject, &d.Operation, &d.Rubric, &d.Description, &d.CreatedAt, &d.Cases, &d.Dev, &d.Holdout)
	d.CreatedAt = d.CreatedAt.UTC()
	return d, err
}

func datasetNotFound(name string) error {
	return core.Errorf(core.ErrNotFound, "dataset %s not found", name)
}

// checkDataset checks a dataset's name, kind, subject, operation, rubric and description.
func checkDataset(d core.Dataset) error {
	if !core.ValidName(d.Name) {
		return invalidName("dataset", d.Name)
	}
	if err := checkDescription(d.Description); err != nil {
		return err
	}
	subject := cmp.Or(d.Subject, core.SubjectCall)
	if !slices.Contains(core.EvalSubjects, subject) {
		return core.Errorf(core.ErrInvalid, "dataset subject must be call, trace or session")
	}
	switch d.Kind {
	case core.DatasetCases:
		if subject != core.SubjectCall && d.Operation != "" {
			return core.Errorf(core.ErrInvalid, "a %s dataset names no operation", subject)
		}
		if subject == core.SubjectCall && d.Operation == "" {
			return core.Errorf(core.ErrInvalid, "a cases dataset needs an operation")
		}
		if strings.HasPrefix(d.Name, "labels.") {
			return core.Errorf(core.ErrInvalid, "dataset names starting with labels. are kept for rubrics' labelled examples")
		}
	case core.DatasetLabels:
		if d.Rubric == "" || d.Name != core.LabelsDataset(d.Rubric) {
			return core.Errorf(core.ErrInvalid, "a labels dataset is named labels.<rubric>")
		}
	default:
		return core.Errorf(core.ErrInvalid, "dataset kind must be cases or labels")
	}
	return nil
}

// checkDescription refuses a description that is not text, or that holds a control character but newline and tab.
func checkDescription(s string) error {
	if !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	}) {
		return core.Errorf(core.ErrInvalid, "description must be text with no control characters but newline and tab")
	}
	return nil
}

// txNow is the time of one write: every created_at, valid_from and valid_to it sets, and its change row's
// (evalChange). It is the clock once the write holds the project's lock, not now(), the time the transaction
// began, which comes before writeTx waits for that lock: so a write dates its rows after the write before it
// committed, and a closed row's valid_to is never before its valid_from. The first call in a transaction reads
// clock_timestamp() and keeps it in the transaction's setting bobr.write_time, and every later call answers
// that same time. Call it once the lock is held.
func txNow(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRow(ctx, `SELECT set_config('bobr.write_time',
		coalesce(nullif(current_setting('bobr.write_time', true), ''), clock_timestamp()::text), true)::timestamptz`).Scan(&now)
	return now, err
}

// CreateDataset creates a dataset. Kind "" means cases. A live dataset of that name with the same
// kind, operation, rubric and description is answered with a nil change; one that differs is a
// conflict. A deleted one is revived with the new fields.
func (s *PG) CreateDataset(ctx context.Context, project string, d core.Dataset, a core.Audit, dryRun bool) (*core.Dataset, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	if d.Kind == "" {
		d.Kind = core.DatasetCases
	}
	d.Subject = cmp.Or(d.Subject, core.SubjectCall)
	if err := checkDataset(d); err != nil {
		return nil, nil, err
	}
	var out *core.Dataset
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		now, err := txNow(ctx, tx)
		if err != nil {
			return err
		}
		var have core.Dataset
		var deleted bool
		err = tx.QueryRow(ctx, `SELECT kind, subject, operation, rubric, description, deleted FROM eval_datasets
			WHERE project = $1 AND name = $2`, project, d.Name).
			Scan(&have.Kind, &have.Subject, &have.Operation, &have.Rubric, &have.Description, &deleted)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			err = tx.QueryRow(ctx, `INSERT INTO eval_datasets (project, name, kind, operation, rubric, description, subject, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING created_at`,
				project, d.Name, d.Kind, d.Operation, d.Rubric, d.Description, d.Subject, now).Scan(&d.CreatedAt)
			if err != nil {
				return pgError(err, "", fmt.Sprintf("dataset %s already exists", d.Name))
			}
		case err != nil:
			return err
		case !deleted:
			if have.Kind != d.Kind || have.Subject != d.Subject || have.Operation != d.Operation || have.Rubric != d.Rubric || have.Description != d.Description {
				return core.Errorf(core.ErrConflict, "dataset %s already exists with another kind, operation, rubric or description", d.Name)
			}
			live, err := scanDataset(tx.QueryRow(ctx, datasetQuery+` WHERE d.project = $1 AND d.name = $2
				GROUP BY d.project, d.name`, project, d.Name))
			if err != nil {
				return err
			}
			out = &live
			return nil
		default:
			err = tx.QueryRow(ctx, `UPDATE eval_datasets SET deleted = false, kind = $3, operation = $4, rubric = $5,
				description = $6, subject = $7, created_at = $8 WHERE project = $1 AND name = $2 RETURNING created_at`,
				project, d.Name, d.Kind, d.Operation, d.Rubric, d.Description, d.Subject, now).Scan(&d.CreatedAt)
			if err != nil {
				return err
			}
		}
		// A new or revived dataset has no live cases: every case of a deleted one was closed.
		d.Cases, d.Dev, d.Holdout = 0, 0, 0
		d.CreatedAt = d.CreatedAt.UTC()
		out = &d
		ch, err = evalChange(ctx, tx, project, core.KindDataset, d.Name, nil, snapshotOf(d), a)
		if err != nil {
			return err
		}
		if dryRun {
			ch.ID = 0
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return out, ch, nil
}

// GetDataset answers the live dataset with its live counts by side.
func (s *PG) GetDataset(ctx context.Context, project, name string) (*core.Dataset, error) {
	d, err := scanDataset(s.pool.QueryRow(ctx, datasetQuery+` WHERE d.project = $1 AND d.name = $2 AND NOT d.deleted
		GROUP BY d.project, d.name`, project, name))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("dataset %s not found", name), "")
	}
	return &d, nil
}

// ListDatasets answers every live dataset by name, with its live counts by side.
func (s *PG) ListDatasets(ctx context.Context, project string) ([]core.Dataset, error) {
	rows, _ := s.pool.Query(ctx, datasetQuery+` WHERE d.project = $1 AND NOT d.deleted
		GROUP BY d.project, d.name ORDER BY d.name COLLATE "C"`, project)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Dataset, error) { return scanDataset(row) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.Dataset{}
	}
	return out, nil
}

// DeleteDataset closes every live case of the dataset and marks it deleted.
func (s *PG) DeleteDataset(ctx context.Context, project, name string, a core.Audit, dryRun bool) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var err error
		if ch, err = deleteDatasetTx(ctx, tx, project, name, a); err != nil {
			return err
		}
		if dryRun {
			ch.ID = 0
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// deleteDatasetTx closes every live case of the dataset and marks it deleted, in tx, and answers its change: the
// write DeleteDataset and DeleteDatasets share.
func deleteDatasetTx(ctx context.Context, tx pgx.Tx, project, name string, a core.Audit) (*core.Change, error) {
	before, err := snapshotDataset(ctx, tx, project, name)
	if err != nil {
		return nil, err
	}
	if before == nil {
		return nil, datasetNotFound(name)
	}
	now, err := txNow(ctx, tx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE eval_cases SET valid_to = $3
		WHERE project = $1 AND dataset = $2 AND valid_to IS NULL`, project, name, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE eval_datasets SET deleted = true WHERE project = $1 AND name = $2`, project, name); err != nil {
		return nil, err
	}
	return evalChange(ctx, tx, project, core.KindDataset, name, before, nil, a)
}

// preparedCase is one case of a PutCases batch as it is fingerprinted and stored.
type preparedCase struct {
	id                     string
	in, exp, rec, meta, tr []byte // tr: the transcript's JSON, nil for a call case
	mac, sourceForLabel    string
}

// prepareCases checks a batch and fingerprints each case. Its errors name case ids only.
func prepareCases(k core.EvalKeys, project string, cases []core.Case) ([]preparedCase, error) {
	if len(cases) > maxCasesPerWrite {
		return nil, core.Errorf(core.ErrInvalid, "at most %d cases per write", maxCasesPerWrite)
	}
	seen := make(map[string]bool, len(cases))
	out := make([]preparedCase, 0, len(cases))
	for _, c := range cases {
		if !core.ValidName(c.ID) {
			return nil, core.Errorf(core.ErrInvalid, "case id %q must be 1-128 characters of a-z, 0-9, '.', '_' and '-'", c.ID)
		}
		if seen[c.ID] {
			return nil, core.Errorf(core.ErrInvalid, "case %s appears twice", c.ID)
		}
		seen[c.ID] = true
		if len(c.Input.Messages) == 0 {
			return nil, core.Errorf(core.ErrInvalid, "case %s has no messages", c.ID)
		}
		p := preparedCase{id: c.ID}
		var err error
		if p.in, err = json.Marshal(c.Input); err != nil {
			return nil, core.Errorf(core.ErrInvalid, "case %s: the input is not valid JSON", c.ID)
		}
		if len(c.Expected) > 0 {
			var buf bytes.Buffer
			if err := json.Compact(&buf, c.Expected); err != nil {
				return nil, core.Errorf(core.ErrInvalid, "case %s: the expected answer is not valid JSON", c.ID)
			}
			// A JSON null is no expected answer, so it fingerprints as none.
			if buf.String() != "null" {
				p.exp = buf.Bytes()
			}
		}
		if c.Recorded != nil {
			if p.rec, err = json.Marshal(c.Recorded); err != nil {
				return nil, core.Errorf(core.ErrInvalid, "case %s: the recorded output is not valid JSON", c.ID)
			}
		}
		if field := badMeta(c.Meta); field != "" {
			return nil, core.Errorf(core.ErrInvalid, "case %s: meta.%s must be at most %d bytes of text with no control characters", c.ID, field, maxMetaBytes)
		}
		if p.meta, err = json.Marshal(c.Meta); err != nil {
			return nil, err
		}
		p.mac = k.MAC(project, []byte("case"), p.in, p.exp, p.rec, p.meta)
		if c.Trace != nil {
			// Only a case with a transcript fingerprints it, so every call case keeps its MAC.
			if p.tr, err = json.Marshal(c.Trace); err != nil {
				return nil, err
			}
			p.mac = k.MAC(project, []byte("case"), p.in, p.exp, p.rec, p.meta, []byte("trace"), p.tr)
		}
		p.sourceForLabel = c.ID
		if c.Meta.SourceCase != "" {
			p.sourceForLabel = c.Meta.SourceCase
		} else if c.Meta.CallID != "" {
			p.sourceForLabel = c.Meta.CallID
		}
		out = append(out, p)
	}
	return out, nil
}

// maxMetaBytes is the longest value of a case's meta, as long as the gateway takes an X-Bobr-* value.
const maxMetaBytes = 256

// badMeta answers the name of the first meta field that is not at most maxMetaBytes of valid UTF-8 with no
// control characters, the rule the gateway applies to the tenant, entity and unit a run's calls carry; ""
// when every one is.
func badMeta(m core.CaseMeta) string {
	for _, f := range []struct{ name, v string }{{"tenant", m.Tenant}, {"entity", m.Entity}, {"unit", m.Unit},
		{"call_id", m.CallID}, {"source_case", m.SourceCase}, {"trace_id", m.TraceID}, {"session_id", m.SessionID}} {
		if len(f.v) > maxMetaBytes || !utf8.ValidString(f.v) || strings.ContainsFunc(f.v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return f.name
		}
	}
	return ""
}

// PutCases upserts cases by id: a new id is added, a case whose fingerprint differs from its live
// version closes that version and inserts the new one, an equal one is left alone. The store sets
// each case's side; c.Split and c.ValidFrom are ignored. A batch that adds or changes nothing writes
// no change row and answers a nil change. In a labels dataset each case's labels are merged into its
// live version's in the same transaction (mergeLabels), so two writes at once both keep theirs. The write
// is dated now; PutCasesAt dates it at a time in the past.
func (s *PG) PutCases(ctx context.Context, k core.EvalKeys, project, dataset string, cases []core.Case, a core.Audit, dryRun bool) (core.CaseCounts, *core.Change, error) {
	return s.putCases(ctx, k, project, dataset, cases, time.Time{}, a, dryRun)
}

// PutCasesAt is PutCases with the write dated at (see core.EvalStore).
func (s *PG) PutCasesAt(ctx context.Context, k core.EvalKeys, project, dataset string, cases []core.Case, at time.Time, a core.Audit, dryRun bool) (core.CaseCounts, *core.Change, error) {
	if at.IsZero() {
		return core.CaseCounts{}, nil, core.Errorf(core.ErrInvalid, "at is required")
	}
	return s.putCases(ctx, k, project, dataset, cases, at.UTC().Truncate(time.Microsecond), a, dryRun)
}

// putCases is PutCases, dated at when at is not zero.
func (s *PG) putCases(ctx context.Context, k core.EvalKeys, project, dataset string, cases []core.Case, at time.Time, a core.Audit, dryRun bool) (core.CaseCounts, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return core.CaseCounts{}, nil, err
	}
	if !k.Ready() {
		return core.CaseCounts{}, nil, errEvalKeysNotReady
	}
	batch, err := prepareCases(k, project, cases)
	if err != nil {
		return core.CaseCounts{}, nil, err
	}
	var counts core.CaseCounts
	var ch *core.Change
	err = s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		counts = core.CaseCounts{}
		before, err := snapshotDataset(ctx, tx, project, dataset)
		if err != nil {
			return err
		}
		if before == nil {
			return datasetNotFound(dataset)
		}
		if !at.IsZero() {
			if err := dateWrite(ctx, tx, project, dataset, at); err != nil {
				return err
			}
		}
		if before.Kind == core.DatasetLabels {
			if batch, err = mergeLabels(ctx, tx, k, project, dataset, cases); err != nil {
				return err
			}
		}
		if counts, err = writeCases(ctx, tx, k, project, dataset, before.Kind, cmp.Or(before.Subject, core.SubjectCall), batch); err != nil {
			var pgErr *pgconn.PgError
			if !at.IsZero() && errors.As(err, &pgErr) && pgErr.Code == "23505" {
				// A dated write replaced a case whose live version starts at at: its new version would too.
				return core.Errorf(core.ErrConflict, "dataset %s: a case this write replaces is valid from %s already, and two versions of a case cannot start at the same time",
					dataset, at.Format(time.RFC3339Nano))
			}
			return err
		}
		after, err := snapshotDataset(ctx, tx, project, dataset)
		if err != nil {
			return err
		}
		ch, err = evalChange(ctx, tx, project, core.KindDataset, dataset, before, after, a)
		if err != nil {
			return err
		}
		if dryRun {
			ch.ID = 0
			return errDryRun
		}
		return nil
	})
	switch {
	case errors.Is(err, errNoCaseChange):
		return counts, nil, nil
	case err != nil:
		return core.CaseCounts{}, nil, err
	}
	return counts, ch, nil
}

// dateWrite makes at the time of this write, for every txNow after it, once it has checked that no row of the
// dataset is valid from or closed after at. The dataset's created_at becomes at when it holds no case row yet or
// was created after at, so a revert or an as-of read reaches back to the dated cases.
func dateWrite(ctx context.Context, tx pgx.Tx, project, dataset string, at time.Time) error {
	var newest *time.Time
	if err := tx.QueryRow(ctx, `SELECT max(greatest(valid_from, valid_to)) FROM eval_cases
		WHERE project = $1 AND dataset = $2`, project, dataset).Scan(&newest); err != nil {
		return err
	}
	if newest != nil && newest.After(at) {
		return core.Errorf(core.ErrConflict, "dataset %s holds a case valid at %s, after %s: a write may not be dated before it",
			dataset, newest.UTC().Format(time.RFC3339Nano), at.UTC().Format(time.RFC3339Nano))
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('bobr.write_time', $1, true)`, at.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE eval_datasets SET created_at = $3 WHERE project = $1 AND name = $2
		AND (created_at > $3 OR NOT EXISTS (SELECT 1 FROM eval_cases WHERE project = $1 AND dataset = $2))`, project, dataset, at)
	return err
}

// mergeLabels answers cases prepared with each one's labels merged into the labels of its live version,
// read in tx: a label takes the place of the same labeler's, else goes at the end. A case whose expected
// answer is not labels is taken as it is, and a live answer that is not labels counts as none.
func mergeLabels(ctx context.Context, tx pgx.Tx, k core.EvalKeys, project, dataset string, cases []core.Case) ([]preparedCase, error) {
	ids := make([]string, len(cases))
	for i, c := range cases {
		ids[i] = c.ID
	}
	rows, _ := tx.Query(ctx, `SELECT id, expected FROM eval_cases
		WHERE project = $1 AND dataset = $2 AND id = ANY($3) AND valid_to IS NULL`, project, dataset, ids)
	live := map[string][]core.CaseLabel{}
	var id string
	var sealed []byte
	if _, err := pgx.ForEachRow(rows, []any{&id, &sealed}, func() error {
		plain, err := k.Open(project, core.FieldCaseExpected, sealed)
		if err != nil {
			return fmt.Errorf("case %s: %s does not open", id, core.FieldCaseExpected)
		}
		var labels []core.CaseLabel
		if json.Unmarshal(plain, &labels) == nil {
			live[id] = labels
		}
		return nil
	}); err != nil {
		return nil, err
	}
	merged := slices.Clone(cases)
	for i, c := range merged {
		var add []core.CaseLabel
		if len(live[c.ID]) == 0 || json.Unmarshal(c.Expected, &add) != nil {
			continue
		}
		labels := slices.Clone(live[c.ID])
		for _, l := range add {
			if j := slices.IndexFunc(labels, func(have core.CaseLabel) bool { return have.Labeler == l.Labeler }); j >= 0 {
				labels[j] = l
			} else {
				labels = append(labels, l)
			}
		}
		b, err := json.Marshal(labels)
		if err != nil {
			return nil, err
		}
		merged[i].Expected = b
	}
	return prepareCases(k, project, merged)
}

// writeCases upserts batch into dataset, of kind and subject, in tx: a new id is added, a case whose
// fingerprint differs from its live version closes that version and inserts the new one, an equal one is
// left alone. Each case's side is the label split on a labels dataset, else the dataset split. It writes no
// change row, and answers errNoCaseChange when the batch adds and changes nothing. PutCases and a label's
// submit both write cases through it.
func writeCases(ctx context.Context, tx pgx.Tx, k core.EvalKeys, project, dataset, kind, subject string, batch []preparedCase) (core.CaseCounts, error) {
	var counts core.CaseCounts
	for _, p := range batch {
		if p.tr != nil && subject == core.SubjectCall {
			return counts, core.Errorf(core.ErrInvalid, "case %s has a trace: dataset %s holds call cases", p.id, dataset)
		}
		if p.tr == nil && subject != core.SubjectCall {
			return counts, core.Errorf(core.ErrInvalid, "case %s has no trace: dataset %s holds %s cases", p.id, dataset, subject)
		}
	}
	now, err := txNow(ctx, tx)
	if err != nil {
		return counts, err
	}
	ids := make([]string, len(batch))
	for i, p := range batch {
		ids[i] = p.id
	}
	rows, _ := tx.Query(ctx, `SELECT id, content_mac FROM eval_cases
		WHERE project = $1 AND dataset = $2 AND id = ANY($3) AND valid_to IS NULL`, project, dataset, ids)
	live := map[string]string{}
	var id, mac string
	if _, err := pgx.ForEachRow(rows, []any{&id, &mac}, func() error { live[id] = mac; return nil }); err != nil {
		return counts, err
	}

	var closing []string
	var inserts pgx.Batch
	for _, p := range batch {
		have, ok := live[p.id]
		switch {
		case !ok:
			counts.Added++
		case have == p.mac:
			counts.Unchanged++
			continue
		default:
			counts.Changed++
			closing = append(closing, p.id)
		}
		split := core.CaseSplit(p.id)
		if kind == core.DatasetLabels {
			split = core.LabelSplit(p.sourceForLabel)
		}
		in, err := k.Seal(project, core.FieldCaseInput, p.in)
		if err != nil {
			return counts, err
		}
		exp, err := k.Seal(project, core.FieldCaseExpected, p.exp)
		if err != nil {
			return counts, err
		}
		rec, err := k.Seal(project, core.FieldCaseRecorded, p.rec)
		if err != nil {
			return counts, err
		}
		tr, err := k.Seal(project, core.FieldCaseTrace, p.tr)
		if err != nil {
			return counts, err
		}
		inserts.Queue(`INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input, expected, recorded, meta, trace)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			project, dataset, p.id, now, split, p.mac, in, exp, rec, string(p.meta), tr)
	}
	if counts.Added+counts.Changed == 0 {
		return counts, errNoCaseChange
	}
	if len(closing) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE eval_cases SET valid_to = $4
			WHERE project = $1 AND dataset = $2 AND id = ANY($3) AND valid_to IS NULL`, project, dataset, closing, now); err != nil {
			return counts, err
		}
	}
	return counts, tx.SendBatch(ctx, &inserts).Close()
}

// ListCases answers the dataset's cases live at f.AsOf (zero means now), by id, with their text
// opened. With f.Limit, it answers at most that many and the last id as nextCursor when more follow.
func (s *PG) ListCases(ctx context.Context, k core.EvalKeys, project, dataset string, f core.CaseFilter) (cases []core.Case, nextCursor string, err error) {
	if !k.Ready() {
		return nil, "", errEvalKeysNotReady
	}
	var kind string
	if err := s.pool.QueryRow(ctx, `SELECT kind FROM eval_datasets WHERE project = $1 AND name = $2 AND NOT deleted`,
		project, dataset).Scan(&kind); err != nil {
		return nil, "", pgError(err, fmt.Sprintf("dataset %s not found", dataset), "")
	}
	args := []any{project, dataset}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := `project = $1 AND dataset = $2`
	if f.AsOf.IsZero() {
		where += ` AND valid_to IS NULL`
	} else {
		t := arg(f.AsOf)
		where += ` AND valid_from <= ` + t + ` AND (valid_to IS NULL OR valid_to > ` + t + `)`
	}
	switch f.Split {
	case "", core.SplitAll:
	case core.SplitDev, core.SplitHoldout:
		where += ` AND split = ` + arg(f.Split)
	default:
		return nil, "", core.Errorf(core.ErrInvalid, "split must be dev, holdout or all")
	}
	if f.IDs != nil {
		where += ` AND id = ANY(` + arg(f.IDs) + `)`
	}
	if f.Cursor != "" {
		where += ` AND id COLLATE "C" > ` + arg(f.Cursor)
	}
	query := `SELECT id, split, valid_from, input, expected, recorded, meta, trace FROM eval_cases WHERE ` + where + ` ORDER BY id COLLATE "C"`
	if f.Limit > 0 {
		query += ` LIMIT ` + arg(f.Limit+1)
	}
	type sealedCase struct {
		c                      core.Case
		in, exp, rec, meta, tr []byte
	}
	rows, _ := s.pool.Query(ctx, query, args...)
	sealed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sealedCase, error) {
		var sc sealedCase
		err := row.Scan(&sc.c.ID, &sc.c.Split, &sc.c.ValidFrom, &sc.in, &sc.exp, &sc.rec, &sc.meta, &sc.tr)
		return sc, err
	})
	if err != nil {
		return nil, "", err
	}
	if f.Limit > 0 && len(sealed) > f.Limit {
		sealed = sealed[:f.Limit]
		nextCursor = sealed[len(sealed)-1].c.ID
	}
	cases = make([]core.Case, 0, len(sealed))
	for _, sc := range sealed {
		c, err := openCase(k, project, sc.c, sc.in, sc.exp, sc.rec, sc.meta, sc.tr)
		if err != nil {
			return nil, "", err
		}
		cases = append(cases, c)
	}
	return cases, nextCursor, nil
}

// openCase opens a case's sealed text into c. Its errors name the case id and the field only.
func openCase(k core.EvalKeys, project string, c core.Case, in, exp, rec, meta, tr []byte) (core.Case, error) {
	open := func(field core.EvalField, sealed []byte) ([]byte, error) {
		b, err := k.Open(project, field, sealed)
		if err != nil {
			return nil, fmt.Errorf("case %s: %s does not open", c.ID, field)
		}
		return b, nil
	}
	b, err := open(core.FieldCaseInput, in)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c.Input); err != nil {
		return c, fmt.Errorf("case %s: %s is not a request", c.ID, core.FieldCaseInput)
	}
	if b, err = open(core.FieldCaseExpected, exp); err != nil {
		return c, err
	}
	if b != nil {
		c.Expected = json.RawMessage(b)
	}
	if b, err = open(core.FieldCaseRecorded, rec); err != nil {
		return c, err
	}
	if b != nil {
		c.Recorded = new(core.Response)
		if err := json.Unmarshal(b, c.Recorded); err != nil {
			return c, fmt.Errorf("case %s: %s is not a response", c.ID, core.FieldCaseRecorded)
		}
	}
	if err := json.Unmarshal(meta, &c.Meta); err != nil {
		return c, fmt.Errorf("case %s: its meta is not valid", c.ID)
	}
	if b, err = open(core.FieldCaseTrace, tr); err != nil {
		return c, err
	}
	if b != nil {
		c.Trace = new(core.TraceTranscript)
		if err := json.Unmarshal(b, c.Trace); err != nil {
			return c, fmt.Errorf("case %s: %s is not a transcript", c.ID, core.FieldCaseTrace)
		}
	}
	c.ValidFrom = c.ValidFrom.UTC()
	return c, nil
}

// DeleteCase closes a case's live row.
func (s *PG) DeleteCase(ctx context.Context, project, dataset, id string, a core.Audit, dryRun bool) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		before, err := snapshotDataset(ctx, tx, project, dataset)
		if err != nil {
			return err
		}
		if before == nil {
			return datasetNotFound(dataset)
		}
		now, err := txNow(ctx, tx)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE eval_cases SET valid_to = $4
			WHERE project = $1 AND dataset = $2 AND id = $3 AND valid_to IS NULL`, project, dataset, id, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return core.Errorf(core.ErrNotFound, "case %s not found in dataset %s", id, dataset)
		}
		after, err := snapshotDataset(ctx, tx, project, dataset)
		if err != nil {
			return err
		}
		ch, err = evalChange(ctx, tx, project, core.KindDataset, dataset, before, after, a)
		if err != nil {
			return err
		}
		if dryRun {
			ch.ID = 0
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}
