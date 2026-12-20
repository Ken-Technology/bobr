// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Demotion and drift: a judge at status gate loses it by itself when the evidence behind it no longer holds. The
// loop "demote", every 15 seconds and one process at a time, demotes a gate judge whose model answers differently
// now (judgeModelChange: a change of which vendors and vendor models may answer, or of what a call is sent) or whose
// rubric's choice keys changed: it writes an advisory calibration with the same metrics and a judge_status change
// row, which the change webhook sends. A write that keeps both, a rubric edit that keeps the choice keys or a model
// write that keeps what it answers (its limits, its price), carries the calibration forward to the new versions,
// with no change row. The loop "drift", every hour and one process at a time, re-scores the held-out labels of each
// gate judge last measured at least 7 days ago (runCalibration), in a fresh calibration run, unless a calibration
// run of the judge is running, paused or started in those 7 days; the calibration end hook then sets its status as
// it does for any calibration.

// driftAge is how long after a gate judge was last measured the drift loop checks it again.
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

// demoteJudge reads the latest calibration of the judge's current version against the registry now. A gate
// calibration whose model answers differently now (judgeModelChange) or whose choice keys differ is demoted: an
// advisory copy on the current model version, choice keys and rubric version, with no run, and its change row from
// gate. A calibration whose model answers as it did and whose choice keys are the same, on an older rubric version or
// model version, is copied to the versions now with its run, status and reason, with no change row.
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
	modelChanged, reason, err := judgeModelChange(ctx, s, project, judge.Name, spec, cal, snap)
	if err != nil {
		return err
	}
	keysChanged := !maps.EqualFunc(cal.Metrics.ChoiceKeys, keys, slices.Equal)
	next := *cal
	next.ID, next.RubricVersion = core.NewID(), rubricVersion
	var change *core.Change
	switch {
	case cal.Status == core.JudgeGate && (modelChanged || keysChanged):
		if !modelChanged {
			reason = "rubric " + spec.Rubric + " choices changed"
		}
		next.RunID, next.JudgeModelVersion, next.Status, next.Reason = "", now, core.JudgeAdvisory, reason
		next.Metrics.ChoiceKeys = keys
		if change, err = judgeStatusChange(next, core.JudgeGate); err != nil {
			return err
		}
		change.Reason = "demotion " + next.ID
	case !modelChanged && !keysChanged && (cal.RubricVersion < rubricVersion || cal.JudgeModelVersion < now):
		// Carried forward: the copy keeps its run, status and reason, with no change row. On the model's version now
		// too, so a run that copies that version reads it (evalgate.JudgeStatus). Versions only grow: a snapshot
		// older than the calibration carries nothing back.
		next.JudgeModelVersion = now
	default:
		return nil
	}
	// A calibration written since the read above, such as a person's calibrate, wins over this copy.
	if err := s.store.PutCalibration(ctx, next, cal.ID, change); !errors.Is(err, core.ErrConflict) {
		return err
	}
	return nil
}

// copiedVersions answers the model versions the calibration run copied for the judge; nil when there is
// no run, or the run cannot be read or holds no copy of the judge. A panel compared on a run that cannot
// be read counts as changed (modelDiffs), so a read error is a warning, not a judge's error.
func copiedVersions(ctx context.Context, s *Service, project, judge, runID string) map[string]int64 {
	if runID == "" {
		return nil
	}
	run, err := s.store.GetEvalRun(ctx, project, runID)
	if err != nil {
		if !errors.Is(err, core.ErrNotFound) {
			s.log.Warn("eval: a calibration's run could not be read", "project", project, "judge", judge, "run", runID, "err", err)
		}
		return nil
	}
	return run.Specs.Judges[judge].ModelVersions
}

// driftRound starts the drift check of each classify judge at gate that was last measured at least driftAge before
// now (runCalibration: when the run of its newest calibration that has one wrote it; a copy carried forward keeps that
// time) and has no calibration run running, paused or started in the driftAge before now: a fresh calibration run on
// the held-out labels, as the server itself.
func driftRound(ctx context.Context, s *Service, now time.Time) error {
	return eachClassifyJudge(ctx, s, "drift", func(ctx context.Context, s *Service, project string, judge core.Object, _ core.JudgeSpec) error {
		version, cal, status, _, err := currentStatus(ctx, s, project, judge.Name)
		if err != nil || status != core.JudgeGate {
			return err
		}
		measured := cal.CreatedAt
		ran, err := runCalibration(ctx, s, project, judge.Name, version)
		if err != nil {
			return err
		}
		if ran != nil && ran.JudgeVersion == version {
			measured = ran.CreatedAt
		}
		if now.Sub(measured) < driftAge {
			return nil
		}
		busy, err := calibrating(ctx, s, project, judge.Name, now.Add(-driftAge))
		if err != nil || busy {
			return err
		}
		p := core.Principal{Project: project, Name: "evals", Kind: "key", Role: core.RoleChange}
		_, err = s.Start(ctx, p, core.StartRun{Kind: core.RunKindCalibration, Judge: judge.Name, Split: core.SplitHoldout, Fresh: true})
		return err
	})
}

// calibrating reports whether a calibration run of the judge is running or paused, or of any status was
// started after since. The last keeps a check that ended with no calibration (stopped or failed) from
// starting again every round: it is tried again a driftAge later.
func calibrating(ctx context.Context, s *Service, project, judge string, since time.Time) (bool, error) {
	for _, status := range []string{core.RunRunning, core.RunPaused, ""} {
		f := core.RunFilter{Kind: core.RunKindCalibration, Status: status, Limit: 200}
		for {
			runs, next, err := s.store.ListEvalRuns(ctx, project, f)
			if err != nil {
				return false, err
			}
			for _, r := range runs {
				if status == "" && !r.CreatedAt.After(since) {
					next = "" // newest first: the rest started before since
					break
				}
				if _, ok := r.Specs.Judges[judge]; ok {
					return true, nil
				}
			}
			if next == "" {
				break
			}
			f.Cursor = next
		}
	}
	return false, nil
}
