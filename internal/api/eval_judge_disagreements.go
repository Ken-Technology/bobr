// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Where a judge disagreed with people: the labelled examples of its newest calibration run where its choice
// differs from people's. The eval service reads them from the calibration run.

// The examples one disagreements read lists, when the caller sets no limit, and at most.
const (
	defaultDisagreements = 20
	maxDisagreements     = 200
)

// JudgeDisagreements is where a judge chose differently from people on its newest calibration that has a run.
type JudgeDisagreements struct {
	Judge          string         `json:"judge"`
	Version        int64          `json:"version"`                 // the judge version the calibration measured; the current one when there is none
	CurrentVersion int64          `json:"current_version"`         // the judge's current version: Version is older when that one has no calibration run
	Run            string         `json:"run,omitempty"`           // the calibration run read; "" when there is none, or it or its labelled examples are gone
	CalibratedAt   *time.Time     `json:"calibrated_at,omitempty"` // when that calibration was measured; nil only when the judge was never calibrated
	Compared       int            `json:"compared"`                // (example, criterion) pairs with both people's and the judge's choice
	Agreed         int            `json:"agreed"`
	Hidden         int            `json:"hidden"` // held-out disagreements this caller may not see
	Examples       []Disagreement `json:"examples"`
}

// Disagreement is one labelled example and criterion where the judge chose differently from people.
type Disagreement struct {
	Case         string `json:"case"`
	Split        string `json:"split"` // the label split: dev or holdout
	Criterion    string `json:"criterion"`
	Input        string `json:"input"`  // the first line of what was asked
	Answer       string `json:"answer"` // the first line of the answer that was judged
	PeopleChoice string `json:"people_choice"`
	JudgeChoice  string `json:"judge_choice"`
	Reason       string `json:"reason,omitempty"` // the judge's reason
	Result       string `json:"result"`           // the calibration run's result id
}

// judgeDisagreementService is the eval service's disagreement side.
type judgeDisagreementService interface {
	JudgeDisagreements(ctx context.Context, p core.Principal, judge string, limit int) (*JudgeDisagreements, error)
}

// listJudgeDisagreements answers where a judge disagreed with people: GET /admin/v1/eval/judges/{name}/disagreements.
func (a *API) listJudgeDisagreements(w http.ResponseWriter, r *http.Request) {
	js, ok := a.p.Evals.(judgeDisagreementService)
	if !ok {
		a.notBuilt(w, r)
		return
	}
	limit, ok := evalLimit(w, r, defaultDisagreements, maxDisagreements)
	if !ok {
		return
	}
	ans, err := js.JudgeDisagreements(r.Context(), principal(r), r.PathValue("name"), limit)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}
