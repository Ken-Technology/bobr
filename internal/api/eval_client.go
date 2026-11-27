// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Client runs: bobr eval run executes a run with executor client on the person's machine and posts its
// results and its runner call rows here, then finishes it. The eval service checks and writes them.

// maxClientBody is the largest body of a post: 200 results with their outputs and 200 call rows.
const maxClientBody = 16 << 20

// clientRuns is what the eval service does for client runs (internal/eval/client_runs.go).
type clientRuns interface {
	PostClientResults(ctx context.Context, p core.Principal, runID string, results []core.EvalResult,
		calls []core.CallRow, reuse []core.ReuseKey, resume bool) (inserted int, reused []core.EvalResult, err error)
	FinishClient(ctx context.Context, p core.Principal, runID, status, reason string, resumeAt *time.Time) (*core.EvalRun, error)
}

// postResultsRequest is the body of POST /admin/v1/eval/runs/{id}/results (PostResultsRequest).
type postResultsRequest struct {
	Results []core.EvalResult `json:"results"`
	Calls   []core.CallRow    `json:"calls"`
	Reuse   []reuseKey        `json:"reuse"`
	Resume  bool              `json:"resume"`
}

// reuseKey is one key of a post's reuse list (ReuseKey).
type reuseKey struct {
	CaseID        string     `json:"case_id"`
	CaseValidFrom *time.Time `json:"case_valid_from"`
	ConfigHash    string     `json:"config_hash"`
	Repeat        int        `json:"repeat"`
}

// finishRunRequest is the body of POST /admin/v1/eval/runs/{id}/finish (FinishRunRequest).
type finishRunRequest struct {
	Status     string     `json:"status"`
	StopReason string     `json:"stop_reason"`
	ResumeAt   *time.Time `json:"resume_at"`
}

// clientRunsOf answers the eval service's client run side; ok is false, with the answer written, when
// it is not built.
func (a *API) clientRunsOf(w http.ResponseWriter, r *http.Request) (clientRuns, bool) {
	c, ok := a.p.Evals.(clientRuns)
	if !ok {
		a.notBuilt(w, r)
	}
	return c, ok
}

func (a *API) postResults(w http.ResponseWriter, r *http.Request) {
	svc, ok := a.clientRunsOf(w, r)
	if !ok {
		return
	}
	var in postResultsRequest
	if err := readJSON(w, r, maxClientBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	keys := make([]core.ReuseKey, len(in.Reuse))
	for i, k := range in.Reuse {
		keys[i] = core.ReuseKey{CaseID: k.CaseID, ConfigHash: k.ConfigHash, Repeat: k.Repeat}
		if k.CaseValidFrom != nil {
			keys[i].CaseValidFrom = *k.CaseValidFrom
		}
	}
	p := principal(r)
	inserted, reused, err := svc.PostClientResults(r.Context(), p, r.PathValue("id"), in.Results, in.Calls, keys, in.Resume)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if reused == nil {
		reused = []core.EvalResult{}
	}
	writeJSON(w, http.StatusOK, struct {
		Inserted int               `json:"inserted"`
		Reused   []core.EvalResult `json:"reused"`
	}{inserted, reused})
}

func (a *API) finishRun(w http.ResponseWriter, r *http.Request) {
	svc, ok := a.clientRunsOf(w, r)
	if !ok {
		return
	}
	var in finishRunRequest
	if err := readJSON(w, r, maxClientBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p := principal(r)
	run, err := svc.FinishClient(r.Context(), p, r.PathValue("id"), in.Status, in.StopReason, in.ResumeAt)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, redactRun(run, p))
}
