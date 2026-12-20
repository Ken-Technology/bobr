// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// The kinds evals feed: a finished run whose gate could not decide on a candidate, and a judge that cannot gate yet
// for want of people's labels. Each is read on every list and never stored here.

func init() {
	addCollector(core.InboxEvalGate, evalGateCollector)
	addCollector(core.InboxJudgeLabels, judgeLabelsCollector)
}

const (
	evalRunLimit = 200                 // the newest done runs read, the most one ListEvalRuns page holds
	evalRunDays  = 30 * 24 * time.Hour // a run that finished longer ago is no longer news
)

// evalGateCollector answers each candidate of a done run, finished in the last 30 days, that the gate answers
// undecided on.
func evalGateCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		runs, _, err := d.Store.ListEvalRuns(ctx, project, core.RunFilter{Kind: core.RunKindRun, Status: core.RunDone, Limit: evalRunLimit})
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for i := range runs {
			run := &runs[i]
			finished := run.CreatedAt
			if run.FinishedAt != nil {
				finished = *run.FinishedAt
			}
			if now.Sub(finished) > evalRunDays || len(run.Candidates) == 0 {
				continue
			}
			base := cmp.Or(run.Baseline, run.Candidates[0].Raw)
			touches := []core.InboxRef{}
			if run.Specs.Suite != nil && run.Specs.Suite.Operation != "" {
				touches = append(touches, core.InboxRef{Kind: "operation", Name: run.Specs.Suite.Operation})
			}
			for _, c := range run.Candidates {
				if c.Raw == base {
					continue
				}
				dec, err := evalgate.DecideCandidate(ctx, d.Store, run, c.Raw)
				switch {
				case errors.Is(err, core.ErrInvalid):
					continue // a candidate the run no longer pairs
				case err != nil:
					return nil, err
				case dec.Answer != core.GateUndecided:
					continue
				}
				var judges []string
				if dec.NeedMore == 0 && slices.Contains(dec.Reasons, evalgate.CodeChecks) {
					// The gate read the code checks: the judges' lines say why, not why it could not decide.
					if _, judges, err = evalgate.JudgesCount(ctx, d.Store, run); err != nil {
						return nil, err
					}
				}
				out = append(out, core.InboxItem{ID: "eval_gate:" + run.ID + ":" + c.Raw, Kind: core.InboxEvalGate,
					Title: fmt.Sprintf("The eval run %s could not decide on %s: %s.", run.ID, strings.TrimPrefix(c.Raw, "model:"),
						evalWhy(dec, judges)),
					Subject: core.InboxRef{Kind: "eval_run", Name: run.ID}, Touches: slices.Clone(touches),
					Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: finished})
			}
		}
		return out, nil
	}
}

// wrongSplit is the gate's reason for a run on another split than it reads, as internal/eval/evalgate writes it:
// "the run is on split dev; the gate reads holdout".
var wrongSplit = regexp.MustCompile(`^the run is on split (\S+); the gate reads (\S+)$`)

// evalWhy is what would settle an undecided gate: "about 12 more cases would settle it", else the gate's first reason
// that is neither the code checks line nor one of the judges' lines skip: those say which score the gate read. A wrong
// split is said in words.
func evalWhy(dec core.GateDecision, skip []string) string {
	switch {
	case dec.NeedMore == 1:
		return "about 1 more case would settle it"
	case dec.NeedMore > 1:
		return fmt.Sprintf("about %d more cases would settle it", dec.NeedMore)
	}
	for _, r := range dec.Reasons {
		if r != evalgate.CodeChecks && !slices.Contains(skip, r) {
			if m := wrongSplit.FindStringSubmatch(r); m != nil {
				return fmt.Sprintf("it ran on the %s split, and the gate reads the %s split", m[1], m[2])
			}
			return strings.TrimSuffix(r, ".")
		}
	}
	return "the gate has no answer yet"
}

// judgeLabelsCollector answers each classify judge whose current version has no calibration, or a calibration with
// a criterion short of the held-out labels its rubric's bar asks, counted by core.LabelsToGo as the judge's page
// counts them.
func judgeLabelsCollector(d Deps) Collector {
	return func(ctx context.Context, project string, _ time.Time) ([]core.InboxItem, error) {
		judges, err := d.Store.ListObjects(ctx, project, core.KindJudge)
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, o := range judges {
			var spec core.JudgeSpec
			if err := json.Unmarshal(o.Spec, &spec); err != nil || spec.Kind != core.JudgeClassify {
				continue // pairwise judges never gate
			}
			bar, err := evalBar(ctx, d.Store, project, spec.Rubric)
			if err != nil {
				return nil, err
			}
			c, err := d.Store.LatestCalibration(ctx, project, o.Name, o.Version)
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				return nil, err
			}
			var title string
			created := o.UpdatedAt
			if c == nil {
				title = fmt.Sprintf("The judge %s has no calibration yet: it needs %d held-out labels for each criterion before it can gate.",
					o.Name, bar.MinLabelsOrDefault())
			} else {
				need := core.LabelsToGo(bar.MinLabelsOrDefault(), c, 0)
				if need == 0 {
					continue
				}
				label := "labels"
				if need == 1 {
					label = "label"
				}
				title = fmt.Sprintf("The judge %s needs %d more %s before it can gate.", o.Name, need, label)
				created = c.CreatedAt
			}
			ref := core.InboxRef{Kind: "judge", Name: o.Name}
			out = append(out, core.InboxItem{ID: fmt.Sprintf("judge_labels:%s:%d", o.Name, o.Version), Kind: core.InboxJudgeLabels,
				Title: title, Subject: ref, Touches: []core.InboxRef{ref}, Actions: []string{core.InboxActOpen, core.InboxActDismiss},
				CreatedAt: created})
		}
		return out, nil
	}
}

// evalBar is the calibration bar of rubric; the default bar when the rubric is missing or does not decode.
func evalBar(ctx context.Context, st core.Store, project, rubric string) (core.CalibrationBar, error) {
	o, err := st.GetObject(ctx, project, core.KindRubric, rubric)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return core.CalibrationBar{}, nil
	case err != nil:
		return core.CalibrationBar{}, err
	}
	var spec core.RubricSpec
	if err := json.Unmarshal(o.Spec, &spec); err != nil {
		return core.CalibrationBar{}, nil
	}
	return spec.Calibration, nil
}
