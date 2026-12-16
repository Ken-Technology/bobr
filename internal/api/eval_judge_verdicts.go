// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The verdicts one page lists, when the caller sets no limit, and at most.
const (
	defaultJudgeVerdicts = 20
	maxJudgeVerdicts     = 100
)

// listJudgeVerdicts answers one judge version's newest verdicts across every run, the current version unless the
// query names one: GET /admin/v1/eval/judges/{name}/verdicts.
func (a *API) listJudgeVerdicts(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	limit, ok := evalLimit(w, r, defaultJudgeVerdicts, maxJudgeVerdicts)
	if !ok {
		return
	}
	var version int64
	if v := r.URL.Query().Get("version"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			adminBadRequest(w, "version must be a whole number of 1 or more")
			return
		}
		version = n
	}
	p, judge := principal(r), r.PathValue("name")
	// The judge's current version, read as getCalibration reads it (judgeNow); a missing judge is 404.
	obj, err := a.p.Store.GetObject(r.Context(), p.Project, core.KindJudge, judge)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if version == 0 {
		version = obj.Version
	}
	rows, next, err := a.p.Store.RecentJudgeScores(r.Context(), a.p.EvalKeys, p.Project, judge, version,
		r.URL.Query().Get("cursor"), limit)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	sees, now := core.SeesHoldout(p), a.p.Clock.Now()
	out := core.JudgeVerdicts{Judge: judge, Version: version, Verdicts: make([]core.JudgeVerdict, 0, len(rows)), NextCursor: next}
	for _, row := range rows {
		out.Verdicts = append(out.Verdicts, judgeVerdict(row, sees, now))
	}
	writeJSON(w, http.StatusOK, out)
}

// judgeVerdict is one judge score as a verdict. A held-out verdict, for a caller that does not see held-out detail,
// loses its case, call, reason and answer. Past its result's output expiry at now, the answer and the reason are left
// out, as a run's cases leave them out (caseAnswer), before the expire loop deletes them.
func judgeVerdict(row core.JudgeScoreRow, sees bool, now time.Time) core.JudgeVerdict {
	sc := row.Score
	v := core.JudgeVerdict{At: sc.CreatedAt, Version: sc.JudgeVersion, Run: sc.RunID, Case: row.CaseID,
		Candidate: row.Candidate, Call: sc.CallID, Criterion: sc.Criterion, Choice: sc.Choice, Value: sc.Value,
		State: sc.State, Reason: sc.Reason, Answer: core.ResponseLine(row.Output), HeldOut: row.Split == core.SplitHoldout}
	if row.OutputExpiresAt != nil && !row.OutputExpiresAt.After(now) {
		v.Reason, v.Answer = "", ""
	}
	if v.HeldOut && !sees {
		v.Case, v.Call, v.Reason, v.Answer = "", "", "", ""
	}
	return v
}
