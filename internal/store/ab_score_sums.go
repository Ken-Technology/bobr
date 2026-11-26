// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's score sums of one phase: each unit's scores of one name on the phase's calls, from the evals
// workstream's eval_scores.

// scoreSumsSQL is the score query. %[1]s is the ledger column of the unit key, from unitKeys in ab_sums.go. The
// arguments are the project, the experiment, the phase's start and end, and the score's name.
//
//   - r: the phase's rows that count, as ArmSums reads them. The test that experiment is not empty lets the
//     planner use the partial index calls_experiment.
//   - c: one line per call, over its attempts. Its unit is the unit key, or the call's id when it has none, as
//     in phaseCallsSQL: both queries give a call the same unit.
//   - p: one line per scored call and group (source, judge, judge version): the mean of the call's scores in
//     the group and their newest created_at. Only scores a person, an app or a judge gave count: imported and
//     code scores never do. The lookup by project and call_id uses eval_scores_call.
//
// The select sums each unit's calls per group. human and feedback scores have judge ” and version 0.
const scoreSumsSQL = `
WITH r AS (
	SELECT call_id, variant, %[1]s AS ukey
	FROM calls
	WHERE project = $1 AND experiment = $2 AND experiment <> '' AND started_at >= $3 AND started_at < $4
		AND source = 'gateway' AND trusted AND run = '' AND NOT variant_forced
), c AS (
	SELECT call_id, min(variant) AS variant, CASE WHEN min(ukey) = '' THEN call_id::text ELSE min(ukey) END AS unit
	FROM r GROUP BY call_id
), p AS (
	SELECT c.unit, c.variant, s.source, s.judge, s.judge_version, c.call_id,
		avg(s.value) AS score, max(s.created_at) AS newest
	FROM c
	JOIN eval_scores s ON s.project = $1 AND s.call_id = c.call_id
	WHERE s.name = $5 AND s.state = 'scored' AND s.value IS NOT NULL AND s.source IN ('judge', 'human', 'feedback')
	GROUP BY c.unit, c.variant, s.source, s.judge, s.judge_version, c.call_id
)
SELECT unit, variant, source, judge, judge_version, sum(score)::float8, count(*), max(newest)
FROM p
GROUP BY unit, variant, source, judge, judge_version
ORDER BY unit, variant, source, judge, judge_version`

// ScoreSums answers each unit's scores of name on the phase q reads, per unit, variant, source, judge and judge
// version: the scored calls and the sum of each call's mean score, sorted by unit. A call counts when it is a
// trusted gateway call of the experiment in [q.Since, q.Until), with no run tag and no named variant; a score
// counts when it is scored, has a value, is on such a call, and its source is judge, human or feedback. It runs
// one statement in a read-only transaction under a 60-second statement timeout; running past it answers
// core.ErrReportTimeout. An unknown unit answers core.ErrInvalid before any query. q.Metrics is not read.
func (s *PG) ScoreSums(ctx context.Context, project string, q core.SumsQuery, name string) ([]core.UnitScore, error) {
	ukey, err := unitKey(q)
	if err != nil {
		return nil, err
	}
	query := fmt.Sprintf(scoreSumsSQL, ukey)
	var out []core.UnitScore
	err = s.reportRead(ctx, q.Experiment, "score sums", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, project, q.Experiment, q.Since, q.Until, name)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[core.UnitScore])
		return err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.UnitScore{}
	}
	return out, nil
}
