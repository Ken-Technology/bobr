// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// JudgeDisagreements answers where a judge chose differently from people on its newest calibration: that of its
// current version, else its newest of any version. An example and criterion is compared exactly when the
// calibration's metrics count it (answerPair), so the counts agree with the judge's status. Examples come in case
// id order, criteria in rubric order, at most limit; Compared, Agreed and Hidden count every pair. A caller that may
// not see held-out detail gets no held-out example: Hidden counts them. With no calibration, or one whose run or
// labelled examples are gone, the answer holds the judge's current version and zeros. A result past its output
// expiry gives no reason, as the run's result page gives none before the expire loop deletes it. A missing judge
// wraps core.ErrNotFound.
func (s *Service) JudgeDisagreements(ctx context.Context, p core.Principal, judge string, limit int) (*api.JudgeDisagreements, error) {
	version, _, _, err := judgeNow(ctx, s, p.Project, judge)
	if err != nil {
		return nil, err
	}
	out := &api.JudgeDisagreements{Judge: judge, Version: version, Examples: []api.Disagreement{}}
	cal, err := s.store.LatestCalibration(ctx, p.Project, judge, version)
	if errors.Is(err, core.ErrNotFound) {
		list, lerr := s.store.ListCalibrations(ctx, p.Project, judge, 1)
		if lerr != nil {
			return nil, lerr
		}
		cal, err = nil, nil
		if len(list) > 0 {
			cal = &list[0]
		}
	}
	if err != nil {
		return nil, err
	}
	if cal == nil || cal.RunID == "" {
		return out, nil
	}
	run, err := s.store.GetEvalRun(ctx, p.Project, cal.RunID)
	if errors.Is(err, core.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	name, rj, ok := calibrationJudge(run)
	if !ok || name != judge {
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

	at := cal.CreatedAt
	out.Version, out.Run, out.CalibratedAt = cal.JudgeVersion, run.ID, &at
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
