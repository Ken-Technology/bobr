// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// BatchParts are the batch workstream's handler parts. A nil part answers a.notBuilt.
type BatchParts struct {
	Jobs      core.Jobs
	Planner   core.JobPlanner
	Explainer core.JobExplainer
	Targets   core.BatchTargets
	Files     core.BatchFiles
}

// codeBatchRefused is the code of a job, file or plan naming an operation that says no_batch.
const codeBatchRefused = "batch_refused"

// writeBatchError answers an error from a batch part in format f: core.ErrBatchRefused is 400
// batch_refused; a *core.VendorError of kind budget is 409 budget_exceeded with its Message alone
// (a job's own cost cap involves no vendor, so no "vendor error" prefix), and kind budget in
// FormatAdmin; core.ErrTooLarge is 413
// invalid; core.ErrNotCreator is 403 forbidden; anything else as writeStoreError answers it. The
// message is err.Error() in every case but the budget one.
func (a *API) writeBatchError(w http.ResponseWriter, f ErrorFormat, err error) {
	var ve *core.VendorError
	switch {
	case errors.Is(err, core.ErrBatchRefused):
		writeError(w, f, http.StatusBadRequest, codeBatchRefused, err.Error())
	case errors.As(err, &ve) && ve.Kind == core.ErrBudget && f == FormatAdmin:
		writeJSON(w, http.StatusConflict, adminError{Error: errorDetail{Code: codeBudget, Message: ve.Message, Kind: ve.Kind}})
	case errors.As(err, &ve) && ve.Kind == core.ErrBudget:
		writeError(w, f, http.StatusConflict, codeBudget, ve.Message)
	case errors.Is(err, core.ErrTooLarge):
		writeError(w, f, http.StatusRequestEntityTooLarge, "invalid", err.Error())
	case errors.Is(err, core.ErrNotCreator):
		writeError(w, f, http.StatusForbidden, "forbidden", err.Error())
	default:
		a.writeStoreError(w, f, err)
	}
}
