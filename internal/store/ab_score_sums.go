// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's score sums of one phase: each unit's scores of one name on the phase's calls, from the evals
// workstream's eval_scores.

// scoreSumsSQL is the rest of the score query, after phaseCallsSQL, so it reads the phase's rows and gives each
// call its unit as the report's other queries do. $5 is the score's name.
//
//   - p: one line per scored call and group: one judge version, or people (human and feedback together, as
//     score:<name> reads them): the mean of the call's scores in the group, their newest created_at, and their
//     sources, "feedback,human" for a call with both. So a call scored by a person and by the app counts once.
//     Only scores a person, an app or a judge gave count: imported and code scores never do. The lookup by
//     project and call_id uses eval_scores_call.
//
// The select sums each unit's calls per sources, judge and judge version. Human and feedback scores have an
// empty judge and version 0.
const scoreSumsSQL = `, p AS (
	SELECT c.unit, c.variant, string_agg(DISTINCT s.source, ',' ORDER BY s.source) AS source, s.judge, s.judge_version,
		avg(s.value) AS score, max(s.created_at) AS newest
	FROM c
	JOIN eval_scores s ON s.project = $1 AND s.call_id = c.call_id
	WHERE s.name = $5 AND s.state = 'scored' AND s.value IS NOT NULL AND s.source IN ('judge', 'human', 'feedback')
	GROUP BY c.unit, c.variant, s.source = 'judge', s.judge, s.judge_version, c.call_id
)
SELECT unit, variant, source, judge, judge_version, sum(score)::float8, count(*), max(newest)
FROM p
GROUP BY unit, variant, source, judge, judge_version
ORDER BY unit, variant, source, judge, judge_version`

// ScoreSums answers each unit's scores of name on the phase q reads, per unit, variant, sources, judge and judge
// version: the scored calls and the sum of each call's mean score, sorted by unit. Source is judge, human,
// feedback, or "feedback,human" for the calls that have both: such a call counts once, with the mean of both. A
// call counts when it is a trusted gateway call of the experiment in [q.Since, q.Until), with no run tag and no
// named variant; a score counts when it is scored, has a value, is on such a call, and its source is judge,
// human or feedback. It runs one statement in a read-only transaction under a 60-second statement timeout;
// running past it answers core.ErrReportTimeout. An unknown unit answers core.ErrInvalid before any query.
// q.Metrics is not read.
func (s *PG) ScoreSums(ctx context.Context, project string, q core.SumsQuery, name string) ([]core.UnitScore, error) {
	ukey, err := unitKey(q)
	if err != nil {
		return nil, err
	}
	query := phaseCallsSQL(ukey, "") + scoreSumsSQL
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
