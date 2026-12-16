// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Judge calibration. Calibrating starts a run of kind calibration and waits for it a while, so one
// request can answer the calibration it made; a longer run is answered as the run, and the status
// route reads the result later. The eval service measures and sets the status.

const (
	// calibrateWait is how long a calibrate request waits for its run.
	calibrateWait = 50 * time.Second
	// calibratePoll is how often a calibrate request reads its run while it waits.
	calibratePoll = 200 * time.Millisecond
	// calibrationsRead is how many of a judge's newest calibrations a calibrate request looks through
	// for the one its run wrote.
	calibrationsRead = 20
)

// CalibrationAnswer is a judge's status: its current version, the status of that version and why, the
// calibration bar of its rubric with its defaults filled, the version's newest calibration (nil when it
// has none) and the judge's newest calibrations of every version, newest first.
type CalibrationAnswer struct {
	Judge       string             `json:"judge"`
	Version     int64              `json:"version"`
	Status      string             `json:"status"`
	Reason      string             `json:"reason,omitempty"`
	MinLabels   int                `json:"min_labels"`
	MinKappa    float64            `json:"min_kappa"`
	Calibration *core.Calibration  `json:"calibration"`
	History     []core.Calibration `json:"history"`
}

// calibrationService is the eval service's calibration side.
type calibrationService interface {
	CalibrationAnswer(ctx context.Context, p core.Principal, judge string) (*CalibrationAnswer, error)
}

// calibrations answers the eval service's calibration side; ok is false, with not built answered, when
// there is none.
func (a *API) calibrations(w http.ResponseWriter, r *http.Request) (calibrationService, bool) {
	cs, ok := a.p.Evals.(calibrationService)
	if !ok {
		a.notBuilt(w, r)
	}
	return cs, ok
}

func (a *API) getCalibration(w http.ResponseWriter, r *http.Request) {
	cs, ok := a.calibrations(w, r)
	if !ok {
		return
	}
	ans, err := cs.CalibrationAnswer(r.Context(), principal(r), r.PathValue("name"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

func (a *API) calibrateJudge(w http.ResponseWriter, r *http.Request) {
	cs, ok := a.calibrations(w, r)
	if !ok {
		return
	}
	ctx, p, name := r.Context(), principal(r), r.PathValue("name")
	// A missing judge is not found here; Start would answer it as a bad request.
	judge, err := a.p.Store.GetObject(ctx, p.Project, core.KindJudge, name)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	// A calibration of this judge version that is running or paused already measures it: answer that run, as a
	// slow calibration is answered, so a second click or a second person does not pay for the same judge calls
	// twice. One of an older version measures what the judge no longer is, so it does not stop this one.
	going, err := goingCalibration(ctx, a.p.Store, p.Project, name, judge.Version)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if going != nil {
		writeJSON(w, http.StatusAccepted, redactRun(going, p))
		return
	}
	run, err := a.p.Evals.Start(ctx, p, core.StartRun{Kind: core.RunKindCalibration, Judge: name})
	if err != nil {
		a.writeEvalError(w, err)
		return
	}

	deadline := time.NewTimer(calibrateWait)
	defer deadline.Stop()
	tick := time.NewTicker(calibratePoll)
	defer tick.Stop()
wait:
	for run.Status == core.RunRunning {
		select {
		case <-ctx.Done():
			return // the caller left: nothing to answer
		case <-deadline.C:
			break wait
		case <-tick.C:
		}
		got, err := a.p.Store.GetEvalRun(ctx, p.Project, run.ID)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		run = got
	}

	if run.Status != core.RunRunning {
		list, err := a.p.Store.ListCalibrations(ctx, p.Project, name, calibrationsRead)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		if slices.ContainsFunc(list, func(c core.Calibration) bool { return c.RunID == run.ID }) {
			ans, err := cs.CalibrationAnswer(ctx, p, name)
			if err != nil {
				a.writeEvalError(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, ans)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, redactRun(run, p))
}

// goingCalibration answers a calibration run of judge's version that is running, else one that is paused; nil when
// there is none. It reads as the demote loop's calibrating does, 200 runs a page.
func goingCalibration(ctx context.Context, st core.Store, project, judge string, version int64) (*core.EvalRun, error) {
	for _, status := range []string{core.RunRunning, core.RunPaused} {
		f := core.RunFilter{Kind: core.RunKindCalibration, Status: status, Limit: 200}
		for {
			runs, next, err := st.ListEvalRuns(ctx, project, f)
			if err != nil {
				return nil, err
			}
			for i := range runs {
				if rj, ok := runs[i].Specs.Judges[judge]; ok && rj.Version == version {
					return &runs[i], nil
				}
			}
			if next == "" {
				break
			}
			f.Cursor = next
		}
	}
	return nil, nil
}
