// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Demotion and drift: a judge at status gate loses it by itself when the evidence behind it no longer
// holds. The loop "demote", every 15 seconds and one process at a time, demotes a gate judge whose model
// object has a new version or whose rubric's choice keys changed: it writes an advisory calibration with
// the same metrics and a judge_status change row, which the change webhook sends. A rubric edit that
// keeps the choice keys carries the calibration forward to the rubric's new version, with no change row.
// The loop "drift", every hour and one process at a time, re-scores the held-out labels of each gate
// judge whose latest calibration is at least 7 days old, in a fresh calibration run; the calibration end
// hook then sets its status as it does for any calibration.

// driftAge is how old a gate judge's latest calibration is before the drift loop checks it again.
const driftAge = 7 * 24 * time.Hour

func init() {
	RegisterLoop(Loop{Name: "demote", Every: 15 * time.Second, Run: demoteRound})
	RegisterLoop(Loop{Name: "drift", Every: time.Hour, Run: func(ctx context.Context, s *Service) error {
		return driftRound(ctx, s, s.clock.Now())
	}})
}

// eachClassifyJudge calls fn with each live judge of kind classify of every project. An error of one
// project or one judge is logged at Warn and the others go on.
func eachClassifyJudge(ctx context.Context, s *Service, loop string,
	fn func(ctx context.Context, s *Service, project string, judge core.Object, spec core.JudgeSpec) error) error {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		judges, err := s.store.ListObjects(ctx, project, core.KindJudge)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Warn("eval: a "+loop+" round could not list judges", "project", project, "err", err)
			continue
		}
		for _, obj := range judges {
			var spec core.JudgeSpec
			err := json.Unmarshal(obj.Spec, &spec)
			if err == nil && spec.Kind != core.JudgeClassify {
				continue
			}
			if err == nil {
				err = fn(ctx, s, project, obj, spec)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				s.log.Warn("eval: a "+loop+" round failed on a judge", "project", project, "judge", obj.Name, "err", err)
			}
		}
	}
	return nil
}

// demoteRound demotes or carries forward the latest calibration of each classify judge's current version.
func demoteRound(ctx context.Context, s *Service) error {
	return eachClassifyJudge(ctx, s, "demote", demoteJudge)
}

// demoteJudge reads the latest calibration of the judge's current version against the registry now. A
// gate calibration whose judge model version or choice keys differ is demoted: an advisory copy on the
// current model version, choice keys and rubric version, with no run, and its change row from gate. A
// calibration on the current model version and choice keys but an older rubric version is copied to the
// rubric's version with its status and reason, with no change row.
func demoteJudge(ctx context.Context, s *Service, project string, judge core.Object, spec core.JudgeSpec) error {
	cal, err := s.store.LatestCalibration(ctx, project, judge.Name, judge.Version)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	rubric, rubricVersion, err := s.labelRubric(ctx, project, spec.Rubric)
	if err != nil {
		return err
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	if cal.Status == core.JudgeGate && judgeModelVersion(spec, snap) != cal.JudgeModelVersion {
		// The calibration may be newer than this process's snapshot: demote on the stored versions only.
		if err := s.registry.Refresh(ctx, project); err != nil {
			return err
		}
		if snap, err = s.registry.Snapshot(project); err != nil {
			return err
		}
	}
	now, keys := judgeModelVersion(spec, snap), choiceKeys(rubric)
	modelChanged := cal.JudgeModelVersion != now
	keysChanged := !maps.EqualFunc(cal.Metrics.ChoiceKeys, keys, slices.Equal)
	next := *cal
	next.ID, next.RubricVersion = core.NewID(), rubricVersion
	switch {
	case cal.Status == core.JudgeGate && (modelChanged || keysChanged):
		reason := "rubric " + spec.Rubric + " choices changed"
		if modelChanged {
			var copied map[string]int64
			if spec.Model == "" {
				if copied, err = copiedVersions(ctx, s, project, judge.Name, cal.RunID); err != nil {
					return err
				}
			}
			reason = modelReason(spec, copied, snap.ModelVersion)
		}
		next.RunID, next.JudgeModelVersion, next.Status, next.Reason = "", now, core.JudgeAdvisory, reason
		next.Metrics.ChoiceKeys = keys
		change, err := judgeStatusChange(next, core.JudgeGate)
		if err != nil {
			return err
		}
		change.Reason = "demotion " + next.ID
		return s.store.PutCalibration(ctx, next, change)
	case !modelChanged && !keysChanged && cal.RubricVersion < rubricVersion:
		return s.store.PutCalibration(ctx, next, nil)
	}
	return nil
}

// copiedVersions answers the model versions the calibration run copied for the judge; nil when there is
// no run, or the run is gone or holds no copy of the judge.
func copiedVersions(ctx context.Context, s *Service, project, judge, runID string) (map[string]int64, error) {
	if runID == "" {
		return nil, nil
	}
	run, err := s.store.GetEvalRun(ctx, project, runID)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return run.Specs.Judges[judge].ModelVersions, nil
}

// modelReason answers the reason of a demotion for a model change: "model <name> changed" for a model
// judge; for a panel, "models <a>, <b> changed" naming, in panel order, the panel models whose version
// now differs from the version the calibration's run copied, or "panel models changed" with no copy.
func modelReason(spec core.JudgeSpec, copied, now map[string]int64) string {
	if spec.Model != "" {
		return "model " + spec.Model + " changed"
	}
	var changed []string
	if copied != nil {
		for _, m := range spec.Panel {
			if copied[m] != now[m] {
				changed = append(changed, m)
			}
		}
	}
	if len(changed) == 0 {
		return "panel models changed"
	}
	return "models " + strings.Join(changed, ", ") + " changed"
}

// driftRound starts the drift check of each classify judge at gate whose latest calibration is at least
// driftAge old at now and has no calibration run running or paused: a fresh calibration run on the
// held-out labels, as the server itself.
func driftRound(ctx context.Context, s *Service, now time.Time) error {
	return eachClassifyJudge(ctx, s, "drift", func(ctx context.Context, s *Service, project string, judge core.Object, _ core.JudgeSpec) error {
		_, cal, status, _, err := currentStatus(ctx, s, project, judge.Name)
		if err != nil || status != core.JudgeGate || now.Sub(cal.CreatedAt) < driftAge {
			return err
		}
		busy, err := calibrating(ctx, s, project, judge.Name)
		if err != nil || busy {
			return err
		}
		p := core.Principal{Project: project, Name: "evals", Kind: "key", Role: core.RoleChange}
		_, err = s.Start(ctx, p, core.StartRun{Kind: core.RunKindCalibration, Judge: judge.Name, Split: core.SplitHoldout, Fresh: true})
		return err
	})
}

// calibrating reports whether a calibration run of the judge is running or paused.
func calibrating(ctx context.Context, s *Service, project, judge string) (bool, error) {
	for _, status := range []string{core.RunRunning, core.RunPaused} {
		f := core.RunFilter{Kind: core.RunKindCalibration, Status: status, Limit: 200}
		for {
			runs, next, err := s.store.ListEvalRuns(ctx, project, f)
			if err != nil {
				return false, err
			}
			if slices.ContainsFunc(runs, func(r core.EvalRun) bool { _, ok := r.Specs.Judges[judge]; return ok }) {
				return true, nil
			}
			if next == "" {
				break
			}
			f.Cursor = next
		}
	}
	return false, nil
}
