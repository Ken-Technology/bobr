// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// The gate: a run's answer from evalgate, the one place it is computed. Its reasons name no case id, so
// the answer has no held-out rule.

func (a *API) gateRun(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	p := principal(r)
	run, err := a.p.Store.GetEvalRun(r.Context(), p.Project, r.PathValue("id"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	d, err := evalgate.DecideCandidate(r.Context(), a.p.Store, run, r.URL.Query().Get("candidate"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
