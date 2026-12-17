// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// JudgeDisagreements answers where a judge chose differently from people on its newest calibration that has a run
// (runCalibration): that of its current version, else of an older version, which Version then names. A demotion's
// advisory copy has no run, so the list stays that of the run it copied. An example and criterion is compared
// exactly when the calibration's metrics count it (answerPair), so the counts agree with the judge's status.
// Examples come in case id order, criteria in rubric order, at most limit; Compared, Agreed and Hidden count every
// pair. A caller that may not see held-out detail gets no held-out example: Hidden counts them. With no calibration
// the answer holds the judge's current version and zeros; with one whose run or labelled examples are gone, that
// calibration's version and time, no run and zeros. A result past its output expiry gives no reason, as the run's
// result page gives none before the expire loop deletes it. A missing judge wraps core.ErrNotFound.
func (s *Service) JudgeDisagreements(ctx context.Context, p core.Principal, judge string, limit int) (*api.JudgeDisagreements, error) {
	version, _, _, err := judgeNow(ctx, s, p.Project, judge)
	if err != nil {
		return nil, err
	}
	out := &api.JudgeDisagreements{Judge: judge, Version: version, CurrentVersion: version, Examples: []api.Disagreement{}}
	cal, err := runCalibration(ctx, s, p.Project, judge, version)
	if err != nil {
		return nil, err
	}
	if cal == nil {
		return out, nil
	}
	at := cal.CreatedAt
	out.Version, out.CalibratedAt = cal.JudgeVersion, &at
	run, err := s.store.GetEvalRun(ctx, p.Project, cal.RunID)
	if errors.Is(err, core.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	// The calibration row ties its run to this judge: the run copied it under the name it had then.
	_, rj, ok := calibrationJudge(run)
	if !ok {
		return out, nil
	}

	// A calibration run has one candidate and one repeat: one result per labelled example.
	results, _, err := s.store.ListResults(ctx, p.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(results))
	for _, r := range results {
		ids = append(ids, r.CaseID)
	}
	var asOf time.Time
	if run.DatasetAsOf != nil {
		asOf = *run.DatasetAsOf
	}
	list, _, err := s.store.ListCases(ctx, s.keys, p.Project, run.Dataset, core.CaseFilter{AsOf: asOf, IDs: ids})
	if errors.Is(err, core.ErrNotFound) {
		return out, nil // the labelled examples are gone with their dataset
	}
	if err != nil {
		return nil, err
	}
	cases := make(map[string]core.Case, len(list))
	for _, c := range list {
		cases[c.ID] = c
	}
	scores, err := s.store.ListScores(ctx, s.keys, p.Project, core.ScoreFilter{RunID: run.ID, Source: core.ScoreSourceJudge})
	if err != nil {
		return nil, err
	}
	byResult := map[string][]core.Score{}
	for _, sc := range scores {
		byResult[sc.ResultID] = append(byResult[sc.ResultID], sc)
	}

	out.Run = run.ID
	seesHeld, now := core.SeesHoldout(p), s.clock.Now()
	for _, r := range results {
		c, ok := cases[r.CaseID]
		if !ok {
			continue
		}
		var labels []core.CaseLabel
		if json.Unmarshal(c.Expected, &labels) != nil {
			continue
		}
		it := calibItem{split: r.Split, labels: labels, scores: byResult[r.ID]}
		for _, cr := range rj.Rubric.Criteria {
			pair, ok := answerPair(cr, it)
			if !ok {
				continue
			}
			out.Compared++
			switch {
			case pair[0] == pair[1]:
				out.Agreed++
			case r.Split == core.SplitHoldout && !seesHeld:
				out.Hidden++
			case len(out.Examples) < limit:
				e := api.Disagreement{Case: r.CaseID, Split: r.Split, Criterion: cr.Name,
					Input: core.RequestLine(c.Input), Answer: core.ResponseLine(c.Recorded),
					PeopleChoice: cr.Choices[pair[0]].Key, JudgeChoice: cr.Choices[pair[1]].Key, Result: r.ID}
				if r.OutputExpiresAt == nil || r.OutputExpiresAt.After(now) {
					e.Reason = judgeReason(it.scores, cr.Name)
				}
				out.Examples = append(out.Examples, e)
			}
		}
	}
	return out, nil
}

// runCalibrations is how many of a judge's newest calibrations runCalibration looks through: the most the store
// lists. Only a demotion writes a calibration with no run, so the newest with one is among the first few.
const runCalibrations = 200

// runCalibration answers the judge's newest calibration that has a run, of version when it has one, else of an
// older version; nil when there is none among its runCalibrations newest. A demotion's advisory copy has no run:
// it is passed over for the calibration it copied, whose run holds the examples. Its CreatedAt is when that run
// measured the judge: the time of the oldest calibration with the same run, since a copy carried forward to a new
// rubric or model version keeps the run and is written later.
func runCalibration(ctx context.Context, s *Service, project, judge string, version int64) (*core.Calibration, error) {
	list, err := s.store.ListCalibrations(ctx, project, judge, runCalibrations)
	if err != nil {
		return nil, err
	}
	var found, older *core.Calibration
	for i := range list {
		switch c := &list[i]; {
		case c.RunID == "":
		case found == nil && c.JudgeVersion == version:
			found = c
		case older == nil && c.JudgeVersion < version:
			older = c
		}
	}
	if found = cmp.Or(found, older); found == nil {
		return nil, nil
	}
	measured := *found
	for _, c := range list {
		if c.RunID == measured.RunID && c.CreatedAt.Before(measured.CreatedAt) {
			measured.CreatedAt = c.CreatedAt
		}
	}
	return &measured, nil
}

// judgeReason answers the reason of the score judgeChoice reads for criterion: the judge's scored score of it;
// "" when it gave none.
func judgeReason(scores []core.Score, criterion string) string {
	for _, sc := range scores {
		if sc.Source == core.ScoreSourceJudge && sc.Criterion == criterion && sc.State == core.StateScored && sc.Choice != "" {
			return sc.Reason
		}
	}
	return ""
}
