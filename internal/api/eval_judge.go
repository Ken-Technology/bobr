// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A judge's overview: what its page leads with. The eval service fills it from the calibration answer, the
// judge's and its rubric's current specs, the labels dataset and the suites that name the judge.

// JudgeOverview is what a judge's page leads with: whether its scores count and why, what it judges, the suites
// that use it, and its calibration answer for the numbers lower down.
type JudgeOverview struct {
	Judge       string            `json:"judge"`
	Version     int64             `json:"version"`
	Trust       JudgeTrust        `json:"trust"`
	What        JudgeWhat         `json:"what"`
	UsedBy      []string          `json:"used_by"`
	Calibration CalibrationAnswer `json:"calibration"`
}

// JudgeTrust says whether a judge's scores count, why, and what is left to do.
type JudgeTrust struct {
	Counts        bool       `json:"counts"` // status gate: its scores count toward a run's result
	Status        string     `json:"status"` // core.JudgeGate, core.JudgeAdvisory or core.JudgeUncalibrated
	Reason        string     `json:"reason,omitempty"`
	Labels        int        `json:"labels"` // the held-out labels the status rule compares with MinLabels: the fewest of any criterion; with no calibration of this version, those people gave so far
	Agreed        int        `json:"agreed"` // of Labels, the ones where the judge chose what people chose
	MinLabels     int        `json:"min_labels"`
	Kappa         *float64   `json:"kappa"`          // the lowest kappa lower bound of any criterion: the number held to MinKappa
	KappaEstimate *float64   `json:"kappa_estimate"` // the kappa of the criterion whose lower bound is Kappa; nil when Kappa is nil
	MinKappa      float64    `json:"min_kappa"`
	LabelsNow     int        `json:"labels_now"`              // labelled examples in labels.<rubric> now, both label splits
	ToGo          int        `json:"to_go"`                   // core.LabelsToGo: max(MinLabels - Labels, 0); 0 with no CalibratedAt means calibrating is the next step
	CalibratedAt  *time.Time `json:"calibrated_at,omitempty"` // when the version's newest calibration that has a run was measured
	Run           string     `json:"run,omitempty"`           // that calibration's run
}

// JudgeWhat is what a judge judges and what answers for it.
type JudgeWhat struct {
	Rubric        string             `json:"rubric"`
	RubricVersion int64              `json:"rubric_version"`
	Criteria      []core.Criterion   `json:"criteria"`
	Kind          string             `json:"kind"`
	Model         string             `json:"model,omitempty"`
	Panel         []string           `json:"panel,omitempty"`
	Runner        string             `json:"runner,omitempty"`
	Thinking      core.ThinkingLevel `json:"thinking,omitempty"`
	Reasoning     bool               `json:"reasoning"`
}

// judgeOverviewService is the eval service's judge overview.
type judgeOverviewService interface {
	JudgeOverview(ctx context.Context, p core.Principal, judge string) (*JudgeOverview, error)
}

// getJudge answers a judge's overview: GET /admin/v1/eval/judges/{name}.
func (a *API) getJudge(w http.ResponseWriter, r *http.Request) {
	js, ok := a.p.Evals.(judgeOverviewService)
	if !ok {
		a.notBuilt(w, r)
		return
	}
	ans, err := js.JudgeOverview(r.Context(), principal(r), r.PathValue("name"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}
