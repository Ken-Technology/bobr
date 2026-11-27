// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Pass 30: a model.retiring notice for each model that retires within 30 days, once at 30, 7 and 1 days.

func init() {
	registerPass(30, "retire", retirePass)
}

// retiringData is a model.retiring notice's data: the model as the retirement map shows it, the threshold the
// notice is for, the identity's catalog family, for the line that names it when no newer member is served, and
// the rule that picked the successor (RetiringSuccessor.Rule).
type retiringData struct {
	RetiringModel
	ThresholdDays int    `json:"threshold_days"`
	CatalogFamily string `json:"catalog_family,omitempty"`
	SuccessorRule string `json:"successor_rule,omitempty"`
}

// retireThreshold is the smallest of 30, 7 and 1 days that is at least daysLeft (1 when it is past); 0 when
// the date is more than 30 days away.
func retireThreshold(daysLeft int) int {
	for _, t := range []int{1, 7, 30} {
		if daysLeft <= t {
			return t
		}
	}
	return 0
}

// retireKey is what makes a model.retiring notice the same as another: the model, its date and the threshold.
type retireKey struct {
	model, retiresAt string
	threshold        int
}

// retirePass sends model.retiring for each model of the retirement map at 30 days whose threshold has no notice
// yet for that date. A model first seen 20 days out gets the 30-day notice only; a new date starts over. Two
// planners of one project can run at once: the one that holds the pass's lock sends, the other skips the pass. The
// map reads the successor and the spend only of models that still need a notice.
func retirePass(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error {
	if opts.DryRun {
		return nil
	}
	unlock, ok, err := s.store.TryLock(ctx, "catalog.pass.retire:"+project)
	if err != nil || !ok {
		return err // !ok: another planner of the project sends them now
	}
	defer unlock()
	sent, err := retireSent(ctx, s.store, project)
	if err != nil {
		return err
	}
	due := func(m RetiringModel) bool {
		key := retireKey{m.Model, m.RetiresAt, retireThreshold(m.DaysLeft)}
		return key.threshold != 0 && !sent[key]
	}
	ans, err := s.retiring(ctx, project, 30, due)
	if err != nil || len(ans.Models) == 0 {
		return err
	}
	if rr == nil {
		rr = &RunResult{}
	}
	for _, m := range ans.Models {
		key := retireKey{m.Model, m.RetiresAt, retireThreshold(m.DaysLeft)}
		d := retiringData{RetiringModel: m, ThresholdDays: key.threshold}
		if m.Successor != nil {
			d.SuccessorRule = m.Successor.Rule
		}
		if m.Catalog != "" {
			if ident, err := s.store.GetCatalogModel(ctx, m.Catalog); err == nil {
				d.CatalogFamily = ident.Family
			}
		}
		data, err := json.Marshal(d)
		if err != nil {
			s.log.Warn("model.retiring notice not sent", "project", project, "model", m.Model, "err", err)
			continue
		}
		s.notify(ctx, rr, core.Notice{Project: project, Type: "model.retiring", Subject: "model:" + m.Model, Data: data})
	}
	return nil
}

// retireSent reads every model.retiring notice of the project, all pages, as the keys they were sent for.
func retireSent(ctx context.Context, st core.Store, project string) (map[retireKey]bool, error) {
	const page = 500
	out := map[retireKey]bool{}
	q := core.NoticeQuery{Project: project, Type: "model.retiring", Limit: page}
	for {
		ns, err := st.ListNotices(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, n := range ns {
			var d retiringData
			if json.Unmarshal(n.Data, &d) == nil {
				out[retireKey{d.Model, d.RetiresAt, d.ThresholdDays}] = true
			}
		}
		if len(ns) < page {
			return out, nil
		}
		q.BeforeID = ns[len(ns)-1].ID
	}
}
