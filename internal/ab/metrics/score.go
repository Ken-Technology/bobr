// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// score:<name> compares arms on the scores the evals workstream stores on the phase's calls: per unit, the sum of
// each scored call's mean score over the unit's scored calls. Higher is better. It reads one group of scores:
//
//   - People first: when the phase has any human or feedback score of the name, the value reads those, both
//     sources together, and the metric decides.
//   - Else one judge version: of the judge whose newest score in the phase is the latest (ties by name), its
//     highest version. The metric decides only when that version's latest calibration is at gate; any other
//     status, or none, makes it advisory.
//
// Every other group is counted and shown in the detail, never in the value: judge versions are never pooled.
// Imported and code scores are never read (the store leaves them out).
func init() {
	Default.RegisterFamily(scorePrefix, func(name string) ab.Metric {
		return scoreMetric{name: scorePrefix + name, score: name}
	})
}

// scorePrefix is the score metric family, followed by a score's name.
const scorePrefix = "score:"

// The score sources the metric reads.
const (
	sourceJudge    = "judge"
	sourceHuman    = "human"
	sourceFeedback = "feedback"
	sourceBoth     = "feedback,human" // the store's source for calls with both: each counts once
)

// scoreMetric is score:<score>.
type scoreMetric struct {
	name  string // the metric's full name, such as score:thumbs
	score string // the score's name, such as thumbs
}

func (m scoreMetric) Name() string      { return m.name }
func (m scoreMetric) Better() string    { return core.BetterHigher }
func (m scoreMetric) Descriptive() bool { return false }

// scoreGroup is one source, judge and judge version.
type scoreGroup struct {
	source, judge string
	version       int64
}

func (g scoreGroup) people() bool {
	return g.source == sourceHuman || g.source == sourceFeedback || g.source == sourceBoth
}

// UnitValues answers one value per unit of the group it reads: the sum of its calls' mean scores over the calls.
// The detail names that group and counts every other one. A store that has not built score sums yet (an error
// wrapping core.ErrNotFound) answers no units; any other error is returned, as is a calibration read error other
// than not found.
func (m scoreMetric) UnitValues(ctx context.Context, st core.Store, project string, q core.SumsQuery) (ab.UnitResult, error) {
	rows, err := st.ScoreSums(ctx, project, q, m.score)
	if errors.Is(err, core.ErrNotFound) {
		rows, err = nil, nil
	}
	if err != nil {
		return ab.UnitResult{}, err
	}

	calls := map[scoreGroup]int64{}
	newest := map[string]time.Time{} // by judge: its newest score in the phase
	for _, r := range rows {
		g := scoreGroup{source: r.Source, judge: r.Judge, version: r.Version}
		calls[g] += r.Count
		if !g.people() && r.Newest.After(newest[r.Judge]) {
			newest[r.Judge] = r.Newest
		}
	}

	detail := &core.ScoreDetail{Sources: []string{}}
	res := ab.UnitResult{Values: []ab.UnitValue{}, Scores: detail}
	var read func(g scoreGroup) bool
	switch groups := slices.Collect(maps.Keys(calls)); {
	case slices.ContainsFunc(groups, scoreGroup.people):
		read = scoreGroup.people
		for _, src := range []string{sourceFeedback, sourceHuman} {
			if slices.ContainsFunc(groups, func(g scoreGroup) bool { return g.source == src || g.source == sourceBoth }) {
				detail.Sources = append(detail.Sources, src)
			}
		}
	case len(groups) > 0:
		// The judge whose newest score is the latest, ties by name, then its highest version.
		best := slices.MaxFunc(groups, func(a, b scoreGroup) int {
			return cmp.Or(newest[a.judge].Compare(newest[b.judge]), strings.Compare(b.judge, a.judge), cmp.Compare(a.version, b.version))
		})
		read = func(g scoreGroup) bool { return g == best }
		status, err := calibration(ctx, st, project, best.judge, best.version)
		if err != nil {
			return ab.UnitResult{}, err
		}
		detail.Sources = []string{sourceJudge}
		detail.Judge, detail.JudgeVersion, detail.Status = best.judge, best.version, status
		if status != core.JudgeGate {
			res.Advisory = true
			res.Note = fmt.Sprintf("judge %s version %d is %s, below gate: advisory", best.judge, best.version, status)
		}
	default:
		return res, nil // no scores
	}

	// One value per unit and arm, over the groups read; every other group only counted.
	type key struct{ unit, variant string }
	index := map[key]int{} // into res.Values
	for _, r := range rows {
		if !read(scoreGroup{source: r.Source, judge: r.Judge, version: r.Version}) {
			continue
		}
		k := key{r.Unit, r.Variant}
		i, ok := index[k]
		if !ok {
			i = len(res.Values)
			index[k] = i
			res.Values = append(res.Values, ab.UnitValue{Unit: r.Unit, Variant: r.Variant, Matured: true})
		}
		res.Values[i].X += r.Sum
		res.Values[i].Y += float64(r.Count)
	}
	for _, g := range slices.SortedFunc(maps.Keys(calls), func(a, b scoreGroup) int {
		return cmp.Or(strings.Compare(a.source, b.source), strings.Compare(a.judge, b.judge), cmp.Compare(a.version, b.version))
	}) {
		if !read(g) {
			detail.Others = append(detail.Others, core.ScoreGroup{Source: g.source, Judge: g.judge, JudgeVersion: g.version, Calls: calls[g]})
		}
	}
	return res, nil
}

// calibration is the judge version's calibration status now: its latest calibration's, or uncalibrated when it has
// none.
func calibration(ctx context.Context, st core.Store, project, judge string, version int64) (string, error) {
	cal, err := st.LatestCalibration(ctx, project, judge, version)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return core.JudgeUncalibrated, nil
	case err != nil:
		return "", fmt.Errorf("calibration of judge %s version %d: %w", judge, version, err)
	case cal == nil || cal.Status == "":
		return core.JudgeUncalibrated, nil
	}
	return cal.Status, nil
}
