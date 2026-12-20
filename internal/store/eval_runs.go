// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Runs, results and scores. A result's output and a score's reason and comment are sealed with the
// eval keys; every other column holds ids, numbers and names only.

// evalRunColumns is every column of eval_runs, in the order scanEvalRun reads them.
const evalRunColumns = `id, project, kind, suite, suite_version, specs, dataset, dataset_as_of, split, sample_n, sample_seed,
	repeats, fresh, stop_precision, candidates, baseline, call_filter, executor, status, stop_reason, resume_at, cap_usd,
	spent_usd, owner, heartbeat_at, parent_run, context, summary, created_by, created_by_kind, created_at, finished_at, external_id, tenant`

// resultColumns is every column of eval_results but output, in the order scanResult reads them.
const resultColumns = `id, run_id, project, case_id, case_valid_from, call_id, candidate, repeat, split, config_hash,
	status, error_kind, gen_call_id, score, code_score, state, decided_by, cost_usd, gen_cost_usd, latency_ms, reused_from,
	output_mac, output_expires_at, created_at, trace_id, session_id`

// scoreColumns is every column of eval_scores, in the order scanScore reads them.
const scoreColumns = `id, project, result_id, call_id, run_id, name, criterion, source, rubric, rubric_version, judge,
	judge_version, judge_model_version, labeler, state, choice, codes, value, reason, comment, output_mac, external_id, created_at,
	trace_id, span_id, session_id`

// The most runs one ListEvalRuns answers, and how many when the filter sets no limit.
const (
	defaultRunLimit = 50
	maxRunLimit     = 200
)

func runNotFound(id string) error { return core.Errorf(core.ErrNotFound, "run %s not found", id) }

func resultNotFound(id string) error { return core.Errorf(core.ErrNotFound, "result %s not found", id) }

// nullID is a uuid query argument: SQL NULL for "".
func nullID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// nullTime is a nullable time argument: SQL NULL for the zero time.
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// nullText is a nullable text argument: SQL NULL for "".
func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// jsonValue is v as a jsonb argument; SQL NULL when isNil.
func jsonValue(v any, isNil bool) (any, error) {
	if isNil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// CreateRun inserts r, every column from it (its tenant included); created_at is r.CreatedAt when set, else the
// database's now(), and is written back to r.CreatedAt. A run whose external id another run of the project holds
// is ErrExists.
func (s *PG) CreateRun(ctx context.Context, r *core.EvalRun) error {
	return insertRun(ctx, s.pool, r)
}

// CreateImportedRun creates r and inserts its results with their scores in one transaction, as CreateRun and
// PutResults do, and answers how many results it inserted. All of it is stored or none: a failure or a stop
// part way leaves no run, so an import can run again, and an external id never names a run without its
// results. An external id another run of the project holds is ErrExists.
func (s *PG) CreateImportedRun(ctx context.Context, k core.EvalKeys, r *core.EvalRun, results []core.EvalResult) (inserted int, err error) {
	if !k.Ready() {
		return 0, errEvalKeysNotReady
	}
	createdAt := r.CreatedAt
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := insertRun(ctx, tx, r); err != nil {
			return err
		}
		inserted, err = insertResults(ctx, tx, k, results)
		return err
	})
	if err != nil {
		r.CreatedAt = createdAt // nothing was stored
		return 0, err
	}
	return inserted, nil
}

// insertRun is CreateRun on q: the pool, or the transaction of a write.
func insertRun(ctx context.Context, q rowQuerier, r *core.EvalRun) error {
	specs, err := json.Marshal(r.Specs)
	if err != nil {
		return err
	}
	cands, err := json.Marshal(r.Candidates)
	if err != nil {
		return err
	}
	filter, err := jsonValue(r.CallFilter, r.CallFilter == nil)
	if err != nil {
		return err
	}
	summary, err := jsonValue(r.Summary, r.Summary == nil)
	if err != nil {
		return err
	}
	runCtx := []byte(r.Context)
	if len(runCtx) == 0 {
		runCtx = []byte("{}")
	}
	err = q.QueryRow(ctx, `INSERT INTO eval_runs (id, project, kind, suite, suite_version, specs, dataset, dataset_as_of,
		split, sample_n, sample_seed, repeats, fresh, stop_precision, candidates, baseline, call_filter, executor, status,
		stop_reason, resume_at, cap_usd, spent_usd, owner, heartbeat_at, parent_run, context, summary, created_by,
		created_by_kind, finished_at, created_at, external_id, tenant)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23,
		$24, $25, $26, $27, $28, $29, $30, $31, COALESCE($32::timestamptz, now()), $33, $34) RETURNING created_at`,
		r.ID, r.Project, r.Kind, r.Suite, r.SuiteVersion, specs, r.Dataset, r.DatasetAsOf,
		r.Split, r.SampleN, r.SampleSeed, r.Repeats, r.Fresh, r.StopPrecision, cands, r.Baseline, filter, r.Executor, r.Status,
		r.StopReason, r.ResumeAt, r.CapUSD, r.SpentUSD, r.Owner, r.HeartbeatAt, nullID(r.ParentRun), runCtx, summary, r.CreatedBy,
		r.CreatedByKind, r.FinishedAt, nullTime(r.CreatedAt), nullText(r.ExternalID), r.Tenant).Scan(&r.CreatedAt)
	if err != nil {
		exists := fmt.Sprintf("run %s already exists", r.ID)
		if r.ExternalID != "" {
			exists += ", or another run of the project holds external id " + r.ExternalID
		}
		return pgError(err, "", exists)
	}
	r.CreatedAt = r.CreatedAt.UTC()
	return nil
}

func scanEvalRun(row pgx.Row) (core.EvalRun, error) {
	var r core.EvalRun
	var specs, cands, filter, runCtx, summary []byte
	var parent, external *string
	err := row.Scan(&r.ID, &r.Project, &r.Kind, &r.Suite, &r.SuiteVersion, &specs, &r.Dataset, &r.DatasetAsOf, &r.Split,
		&r.SampleN, &r.SampleSeed, &r.Repeats, &r.Fresh, &r.StopPrecision, &cands, &r.Baseline, &filter, &r.Executor,
		&r.Status, &r.StopReason, &r.ResumeAt, &r.CapUSD, &r.SpentUSD, &r.Owner, &r.HeartbeatAt, &parent, &runCtx, &summary,
		&r.CreatedBy, &r.CreatedByKind, &r.CreatedAt, &r.FinishedAt, &external, &r.Tenant)
	if err != nil {
		return r, err
	}
	if external != nil {
		r.ExternalID = *external
	}
	if err := json.Unmarshal(specs, &r.Specs); err != nil {
		return r, fmt.Errorf("run %s: its specs do not decode: %w", r.ID, err)
	}
	if err := json.Unmarshal(cands, &r.Candidates); err != nil {
		return r, fmt.Errorf("run %s: its candidates do not decode: %w", r.ID, err)
	}
	if len(filter) > 0 && string(filter) != "null" {
		r.CallFilter = new(core.RunCalls)
		if err := json.Unmarshal(filter, r.CallFilter); err != nil {
			return r, fmt.Errorf("run %s: its call filter does not decode: %w", r.ID, err)
		}
	}
	if len(summary) > 0 && string(summary) != "null" {
		r.Summary = new(core.RunSummary)
		if err := json.Unmarshal(summary, r.Summary); err != nil {
			return r, fmt.Errorf("run %s: its summary does not decode: %w", r.ID, err)
		}
	}
	if s := string(runCtx); s != "{}" && s != "" && s != "null" {
		r.Context = json.RawMessage(runCtx)
	}
	if parent != nil {
		r.ParentRun = *parent
	}
	r.CreatedAt = r.CreatedAt.UTC()
	for _, t := range []**time.Time{&r.DatasetAsOf, &r.ResumeAt, &r.HeartbeatAt, &r.FinishedAt} {
		if *t != nil {
			u := (*t).UTC()
			*t = &u
		}
	}
	return r, nil
}

// GetEvalRun answers the project's run; an id that is not a UUID is not found either.
func (s *PG) GetEvalRun(ctx context.Context, project, id string) (*core.EvalRun, error) {
	if !core.ValidID(id) {
		return nil, runNotFound(id)
	}
	r, err := scanEvalRun(s.pool.QueryRow(ctx, `SELECT `+evalRunColumns+` FROM eval_runs WHERE project = $1 AND id = $2`, project, id))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("run %s not found", id), "")
	}
	return &r, nil
}

// ImportedRunIDs answers, of externalIDs, the ones a run of the project holds: external id -> that run's id and
// tenant. An external id is the project's, whatever the tenant.
func (s *PG) ImportedRunIDs(ctx context.Context, project string, externalIDs []string) (map[string]core.HeldRun, error) {
	out := map[string]core.HeldRun{}
	if len(externalIDs) == 0 {
		return out, nil
	}
	rows, _ := s.pool.Query(ctx, `SELECT external_id, id::text, tenant FROM eval_runs WHERE project = $1 AND external_id = ANY($2)`,
		project, externalIDs)
	var external string
	var held core.HeldRun
	_, err := pgx.ForEachRow(rows, []any{&external, &held.ID, &held.Tenant}, func() error { out[external] = held; return nil })
	return out, err
}

// ListEvalRuns answers the project's runs newest first, by f's filters, with the last id as
// nextCursor when more follow.
func (s *PG) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) (runs []core.EvalRun, nextCursor string, err error) {
	args := []any{project}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := `project = $1`
	for _, c := range []struct{ col, v string }{
		{"suite", f.Suite}, {"kind", f.Kind}, {"status", f.Status}, {"executor", f.Executor}, {"tenant", f.Tenant},
	} {
		if c.v != "" {
			where += ` AND ` + c.col + ` = ` + arg(c.v)
		}
	}
	if f.Operation != "" {
		where += ` AND specs->'suite'->>'operation' = ANY(` + arg(append([]string{f.Operation}, f.OperationFormers...)) + `)`
	}
	if f.Cursor != "" {
		if !core.ValidID(f.Cursor) {
			return nil, "", core.Errorf(core.ErrInvalid, "cursor %q is not a run id", f.Cursor)
		}
		c := arg(f.Cursor)
		where += ` AND (created_at, id) < (SELECT created_at, id FROM eval_runs WHERE project = $1 AND id = ` + c + `)`
	}
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = defaultRunLimit
	case limit > maxRunLimit:
		limit = maxRunLimit
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+evalRunColumns+` FROM eval_runs WHERE `+where+
		` ORDER BY created_at DESC, id DESC LIMIT `+arg(limit+1), args...)
	runs, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.EvalRun, error) { return scanEvalRun(row) })
	if err != nil {
		return nil, "", err
	}
	if len(runs) > limit {
		runs = runs[:limit]
		nextCursor = runs[len(runs)-1].ID
	}
	if runs == nil {
		runs = []core.EvalRun{}
	}
	return runs, nextCursor, nil
}

// UpdateRun writes r's status, stop reason, resume time, cap, spend, context, summary, finish time and
// external id. With ifStatus, only when the stored status is one of them. An external id another run of the
// project holds is ErrExists.
func (s *PG) UpdateRun(ctx context.Context, r *core.EvalRun, ifStatus ...string) error {
	if !core.ValidID(r.ID) {
		return runNotFound(r.ID)
	}
	summary, err := jsonValue(r.Summary, r.Summary == nil)
	if err != nil {
		return err
	}
	runCtx := []byte(r.Context)
	if len(runCtx) == 0 {
		runCtx = []byte("{}")
	}
	query := `UPDATE eval_runs SET status = $3, stop_reason = $4, resume_at = $5, cap_usd = $6, spent_usd = $7,
		context = $8, summary = $9, finished_at = $10, external_id = $11 WHERE project = $1 AND id = $2`
	args := []any{r.Project, r.ID, r.Status, r.StopReason, r.ResumeAt, r.CapUSD, r.SpentUSD, runCtx, summary, r.FinishedAt,
		nullText(r.ExternalID)}
	if len(ifStatus) > 0 {
		query += ` AND status = ANY($12)`
		args = append(args, ifStatus)
	}
	tag, err := s.pool.Exec(ctx, query, args...)
	if err != nil {
		return pgError(err, "", fmt.Sprintf("another run of the project holds external id %s", r.ExternalID))
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var status string
	err = s.pool.QueryRow(ctx, `SELECT status FROM eval_runs WHERE project = $1 AND id = $2`, r.Project, r.ID).Scan(&status)
	if err != nil {
		return pgError(err, fmt.Sprintf("run %s not found", r.ID), "")
	}
	return core.Errorf(core.ErrConflict, "run %s is %s", r.ID, status)
}

// PutResults inserts results with their scores in one transaction. A result whose (run, case,
// candidate, repeat) exists is skipped with its scores; inserted counts the others.
func (s *PG) PutResults(ctx context.Context, k core.EvalKeys, results []core.EvalResult) (inserted int, err error) {
	if !k.Ready() {
		return 0, errEvalKeysNotReady
	}
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		inserted, err = insertResults(ctx, tx, k, results)
		return err
	})
	if err != nil {
		return 0, err
	}
	return inserted, nil
}

// insertResults is PutResults inside tx. A result on a trace that is capture off, on a call of such a trace, or on a
// session with such a trace, is stored with no output (textOffTargets): a trace run's output is the trace's own
// answer, a call run's recorded output is the call's, and the trace may have turned capture off while the run scored
// it.
func insertResults(ctx context.Context, tx pgx.Tx, k core.EvalKeys, results []core.EvalResult) (inserted int, err error) {
	// Every trace the results and their scores name, by itself or by a call of it, is locked here, in one order: the
	// scores' check takes only locks this transaction holds.
	targets := make([]textTarget, 0, len(results))
	for _, r := range results {
		targets = append(targets, textTarget{r.Project, r.TraceID, r.SessionID, r.CallID})
		for _, sc := range r.Scores {
			if sc.TraceID != "" || sc.SessionID != "" || sc.CallID != "" {
				targets = append(targets, textTarget{r.Project, sc.TraceID, sc.SessionID, sc.CallID})
			}
		}
	}
	off, err := textOffTargets(ctx, tx, targets)
	if err != nil {
		return 0, err
	}
	for _, r := range results {
		var output []byte
		if r.Output != nil && !off.holds(textTarget{r.Project, r.TraceID, r.SessionID, r.CallID}) {
			plain, err := json.Marshal(r.Output)
			if err != nil {
				return 0, fmt.Errorf("result %s: its output does not encode", r.ID)
			}
			if output, err = k.Seal(r.Project, core.FieldResultOutput, plain); err != nil {
				return 0, err
			}
		}
		mac := r.OutputMAC
		if mac == "" {
			mac = k.OutputMAC(r.Project, r.Output)
		}
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO eval_results (id, run_id, project, case_id, case_valid_from, call_id,
			candidate, repeat, split, config_hash, status, error_kind, gen_call_id, score, code_score, state, decided_by,
			cost_usd, gen_cost_usd, latency_ms, reused_from, output, output_mac, output_expires_at, trace_id, session_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24,
				$25, $26)
			ON CONFLICT (run_id, case_id, candidate, repeat) DO NOTHING RETURNING id`,
			r.ID, r.RunID, r.Project, r.CaseID, r.CaseValidFrom, nullID(r.CallID),
			r.Candidate, r.Repeat, r.Split, r.ConfigHash, r.Status, r.ErrorKind, nullID(r.GenCallID), r.Score, r.CodeScore,
			r.State, r.DecidedBy, r.CostUSD, r.GenCostUSD, r.LatencyMS, nullID(r.ReusedFrom), output, mac, r.OutputExpiresAt,
			nullText(r.TraceID), nullText(r.SessionID),
		).Scan(&id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			continue // the result exists: it and its scores are kept as they are
		case err != nil:
			return 0, pgError(err, "", fmt.Sprintf("result %s already exists", r.ID))
		}
		inserted++
		scores := make([]core.Score, len(r.Scores))
		for i, sc := range r.Scores {
			sc.ResultID, sc.RunID, sc.Project = r.ID, r.RunID, r.Project
			if r.CallID != "" {
				sc.CallID = r.CallID
			}
			if sc.TraceID == "" && sc.SessionID == "" { // a result over a trace or a session: its scores show there
				sc.TraceID, sc.SessionID = r.TraceID, r.SessionID
			}
			scores[i] = sc
		}
		if err := insertScores(ctx, tx, k, scores); err != nil {
			return 0, err
		}
	}
	return inserted, nil
}

// insertScores inserts scores in tx, each with a new id when it has none, its reason and comment
// sealed. created_at is the score's CreatedAt when set (an imported label keeps its time), else the clock
// at each insert, so a list in created_at order keeps the write order. A score on a trace that is capture off, on a
// call of such a trace, or on a session with such a trace, keeps no reason and no comment (scoreText).
func insertScores(ctx context.Context, tx pgx.Tx, k core.EvalKeys, scores []core.Score) error {
	scores = slices.Clone(scores)
	if err := scoreText(ctx, tx, scores); err != nil {
		return err
	}
	for _, sc := range scores {
		if sc.ID == "" {
			sc.ID = core.NewID()
		}
		var reason, comment []byte
		var err error
		if sc.Reason != "" {
			if reason, err = k.Seal(sc.Project, core.FieldScoreReason, []byte(sc.Reason)); err != nil {
				return err
			}
		}
		if sc.Comment != "" {
			if comment, err = k.Seal(sc.Project, core.FieldScoreComment, []byte(sc.Comment)); err != nil {
				return err
			}
		}
		codes := sc.Codes
		if codes == nil {
			codes = []string{}
		}
		codesJSON, err := json.Marshal(codes)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO eval_scores (id, project, result_id, call_id, run_id, name, criterion, source,
			rubric, rubric_version, judge, judge_version, judge_model_version, labeler, state, choice, codes, value, reason,
			comment, output_mac, external_id, created_at, trace_id, span_id, session_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
			COALESCE($23::timestamptz, clock_timestamp()), $24, $25, $26)`,
			sc.ID, sc.Project, nullID(sc.ResultID), nullID(sc.CallID), nullID(sc.RunID), sc.Name, sc.Criterion, sc.Source,
			sc.Rubric, sc.RubricVersion, sc.Judge, sc.JudgeVersion, sc.JudgeModelVersion, sc.Labeler, sc.State, sc.Choice,
			codesJSON, sc.Value, reason, comment, sc.OutputMAC, nullText(sc.ExternalID), nullTime(sc.CreatedAt),
			nullText(sc.TraceID), nullText(sc.SpanID), nullText(sc.SessionID))
		if err != nil {
			return pgError(err, "", fmt.Sprintf("score %s already exists", sc.ID))
		}
	}
	return nil
}

func scanResult(row pgx.Row) (core.EvalResult, error) {
	var r core.EvalResult
	var callID, genCallID, reusedFrom, traceID, sessionID *string
	err := row.Scan(&r.ID, &r.RunID, &r.Project, &r.CaseID, &r.CaseValidFrom, &callID, &r.Candidate, &r.Repeat, &r.Split,
		&r.ConfigHash, &r.Status, &r.ErrorKind, &genCallID, &r.Score, &r.CodeScore, &r.State, &r.DecidedBy, &r.CostUSD,
		&r.GenCostUSD, &r.LatencyMS, &reusedFrom, &r.OutputMAC, &r.OutputExpiresAt, &r.CreatedAt, &traceID, &sessionID)
	if err != nil {
		return r, err
	}
	for _, f := range []struct {
		from *string
		to   *string
	}{{callID, &r.CallID}, {genCallID, &r.GenCallID}, {reusedFrom, &r.ReusedFrom}, {traceID, &r.TraceID}, {sessionID, &r.SessionID}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	r.CreatedAt = r.CreatedAt.UTC()
	for _, t := range []**time.Time{&r.CaseValidFrom, &r.OutputExpiresAt} {
		if *t != nil {
			u := (*t).UTC()
			*t = &u
		}
	}
	return r, nil
}

// ListResults answers a run's results by case id, then candidate, then repeat, with no output and no
// scores. With f.Limit, at most that many and the last id as nextCursor when more follow.
func (s *PG) ListResults(ctx context.Context, project string, f core.EvalResultFilter) (results []core.EvalResult, nextCursor string, err error) {
	if f.RunID == "" {
		return nil, "", core.Errorf(core.ErrInvalid, "a result filter needs a run")
	}
	if !core.ValidID(f.RunID) {
		return nil, "", runNotFound(f.RunID)
	}
	args := []any{project, f.RunID}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := `project = $1 AND run_id = $2`
	for _, c := range []struct{ col, v string }{
		{"case_id", f.CaseID}, {"candidate", f.Candidate}, {"split", f.Split}, {"status", f.Status},
	} {
		if c.v != "" {
			where += ` AND ` + c.col + ` = ` + arg(c.v)
		}
	}
	if f.Cursor != "" {
		if !core.ValidID(f.Cursor) {
			return nil, "", core.Errorf(core.ErrInvalid, "cursor %q is not a result id", f.Cursor)
		}
		c := arg(f.Cursor)
		where += ` AND (case_id COLLATE "C", candidate COLLATE "C", repeat) >
			(SELECT case_id COLLATE "C", candidate COLLATE "C", repeat FROM eval_results WHERE run_id = $2 AND id = ` + c + `)`
	}
	query := `SELECT ` + resultColumns + ` FROM eval_results WHERE ` + where +
		` ORDER BY case_id COLLATE "C", candidate COLLATE "C", repeat`
	if f.Limit > 0 {
		query += ` LIMIT ` + arg(f.Limit+1)
	}
	rows, _ := s.pool.Query(ctx, query, args...)
	results, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.EvalResult, error) { return scanResult(row) })
	if err != nil {
		return nil, "", err
	}
	if f.Limit > 0 && len(results) > f.Limit {
		results = results[:f.Limit]
		nextCursor = results[len(results)-1].ID
	}
	if results == nil {
		results = []core.EvalResult{}
	}
	return results, nextCursor, nil
}

// GetResult answers one result with its output opened and its scores.
func (s *PG) GetResult(ctx context.Context, k core.EvalKeys, project, id string) (*core.EvalResult, error) {
	if !k.Ready() {
		return nil, errEvalKeysNotReady
	}
	if !core.ValidID(id) {
		return nil, resultNotFound(id)
	}
	var output []byte
	row := s.pool.QueryRow(ctx, `SELECT `+resultColumns+`, output FROM eval_results WHERE project = $1 AND id = $2`, project, id)
	r, err := scanResult(scanWithTail{row: row, tail: []any{&output}})
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("result %s not found", id), "")
	}
	if output != nil {
		plain, err := k.Open(project, core.FieldResultOutput, output)
		if err != nil {
			return nil, fmt.Errorf("result %s: %s does not open", id, core.FieldResultOutput)
		}
		r.Output = new(core.Response)
		if err := json.Unmarshal(plain, r.Output); err != nil {
			return nil, fmt.Errorf("result %s: %s is not a response", id, core.FieldResultOutput)
		}
	}
	if r.Scores, err = s.ListScores(ctx, k, project, core.ScoreFilter{ResultID: id}); err != nil {
		return nil, err
	}
	return &r, nil
}

// scanWithTail is a row whose Scan fills the caller's destinations, then tail.
type scanWithTail struct {
	row  pgx.Row
	tail []any
}

func (s scanWithTail) Scan(dest ...any) error { return s.row.Scan(append(dest, s.tail...)...) }

// PutScores inserts scores in one transaction, each with a new id when it has none.
func (s *PG) PutScores(ctx context.Context, k core.EvalKeys, scores []core.Score) error {
	if !k.Ready() {
		return errEvalKeysNotReady
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error { return insertScores(ctx, tx, k, scores) })
}

// ListScores answers scores by run, result or calls, oldest first (the oldest f.Limit when it is set),
// with their reasons and comments opened. A text that does not open is named by its field and the score's
// id only.
func (s *PG) ListScores(ctx context.Context, k core.EvalKeys, project string, f core.ScoreFilter) ([]core.Score, error) {
	if f.RunID == "" && f.ResultID == "" && f.CallID == "" && len(f.CallIDs) == 0 {
		return nil, core.Errorf(core.ErrInvalid, "a score filter needs a run, result or call")
	}
	if !k.Ready() {
		return nil, errEvalKeysNotReady
	}
	args := []any{project}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := `project = $1`
	for _, c := range []struct{ col, v string }{{"run_id", f.RunID}, {"result_id", f.ResultID}, {"call_id", f.CallID}} {
		if c.v == "" {
			continue
		}
		if !core.ValidID(c.v) {
			return []core.Score{}, nil // no score is on an id that is not a UUID
		}
		where += ` AND ` + c.col + ` = ` + arg(c.v)
	}
	if len(f.CallIDs) > 0 {
		// No score is on an id that is not a UUID.
		ids := slices.DeleteFunc(slices.Clone(f.CallIDs), func(id string) bool { return !core.ValidID(id) })
		if len(ids) == 0 {
			return []core.Score{}, nil
		}
		where += ` AND call_id = ANY(` + arg(ids) + `::uuid[])`
	}
	if f.Source != "" {
		where += ` AND source = ` + arg(f.Source)
	}
	where += ` ORDER BY created_at, id`
	if f.Limit > 0 {
		where += ` LIMIT ` + arg(f.Limit)
	}
	return s.queryScores(ctx, k, project, where, args...)
}

// queryScores answers the scores of project that the WHERE clause tail picks, in its order, with their
// reasons and comments opened. A text that does not open is named by its field and the score's id only.
func (s *PG) queryScores(ctx context.Context, k core.EvalKeys, project, tail string, args ...any) ([]core.Score, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+scoreColumns+` FROM eval_scores WHERE `+tail, args...)
	type sealedScore struct {
		sc              core.Score
		reason, comment []byte
	}
	sealed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sealedScore, error) {
		var ss sealedScore
		sc := &ss.sc
		var resultID, callID, runID, externalID, traceID, spanID, sessionID *string
		var codes []byte
		err := row.Scan(&sc.ID, &sc.Project, &resultID, &callID, &runID, &sc.Name, &sc.Criterion, &sc.Source, &sc.Rubric,
			&sc.RubricVersion, &sc.Judge, &sc.JudgeVersion, &sc.JudgeModelVersion, &sc.Labeler, &sc.State, &sc.Choice, &codes,
			&sc.Value, &ss.reason, &ss.comment, &sc.OutputMAC, &externalID, &sc.CreatedAt, &traceID, &spanID, &sessionID)
		if err != nil {
			return ss, err
		}
		for _, f := range []struct {
			from *string
			to   *string
		}{{resultID, &sc.ResultID}, {callID, &sc.CallID}, {runID, &sc.RunID}, {externalID, &sc.ExternalID},
			{traceID, &sc.TraceID}, {spanID, &sc.SpanID}, {sessionID, &sc.SessionID}} {
			if f.from != nil {
				*f.to = *f.from
			}
		}
		if err := json.Unmarshal(codes, &sc.Codes); err != nil {
			return ss, fmt.Errorf("score %s: its codes do not decode", sc.ID)
		}
		if len(sc.Codes) == 0 {
			sc.Codes = nil
		}
		sc.CreatedAt = sc.CreatedAt.UTC()
		return ss, nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]core.Score, 0, len(sealed))
	for _, ss := range sealed {
		sc := ss.sc
		for _, t := range []struct {
			field  core.EvalField
			sealed []byte
			to     *string
		}{{core.FieldScoreReason, ss.reason, &sc.Reason}, {core.FieldScoreComment, ss.comment, &sc.Comment}} {
			if t.sealed == nil {
				continue
			}
			plain, err := k.Open(project, t.field, t.sealed)
			if err != nil {
				return nil, fmt.Errorf("score %s: %s does not open", sc.ID, t.field)
			}
			*t.to = string(plain)
		}
		out = append(out, sc)
	}
	return out, nil
}
