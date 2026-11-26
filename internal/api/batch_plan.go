// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// planBatch is POST /v1/batch/plan: the plan of a job create's rows, which are not stored. The body is read as a
// create's is (at most 32 MiB, no unknown field), Parts.Batch.Planner checks and plans it, and an error answers
// as the job routes answer one. A nil planner answers not built.
func (a *API) planBatch(w http.ResponseWriter, r *http.Request) {
	planner := a.Parts().Batch.Planner
	if planner == nil {
		a.notBuilt(w, r)
		return
	}
	var in core.BatchJobCreate
	if err := readBatchBody(w, r, core.BatchMaxAddBytes, false, &in); err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	plan, err := planner.Plan(r.Context(), principal(r), in)
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}
