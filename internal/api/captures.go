// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
)

// captureReader is the reading side of the capture writer.
type captureReader interface {
	Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error)
}

// getCapture is GET /admin/v1/calls/{id}/capture: the request and response text kept for a call. A caller
// that may not see held-out detail is refused a call that may hold a held-out case (heldOutCall).
func (a *API) getCapture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rd, ok := a.p.Capturer.(captureReader)
	if !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "no capture for this call")
		return
	}
	p := principal(r)
	if !core.SeesHoldout(p) {
		held, err := a.heldOutCall(r.Context(), p.Project, id)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if held {
			writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "held-out case")
			return
		}
	}
	req, resp, truncated, err := rd.Read(r.Context(), p.Project, id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "no capture for this call")
		return
	case errors.Is(err, capture.ErrCannotOpen):
		a.p.Log.Warn("capture cannot be decrypted", "call_id", id)
		writeError(w, FormatAdmin, http.StatusInternalServerError, "internal", "the capture cannot be decrypted")
		return
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Request   string `json:"request"`
		Response  string `json:"response"`
		Truncated bool   `json:"truncated"`
	}{string(req), string(resp), truncated})
}

// heldOutCall reports whether call id may hold a held-out case: it carries the tag of an eval run whose split
// is not dev, and it is not the generation call of one of that run's dev results. A call not found, and a tag
// that names no eval run (a climb, the playground), are not held out.
func (a *API) heldOutCall(ctx context.Context, project, id string) (bool, error) {
	row, err := a.p.Store.GetCall(ctx, project, id)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil || row.Run == "" {
		return false, err
	}
	run, err := a.p.Store.GetEvalRun(ctx, project, row.Run)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil || run.Split == core.SplitDev {
		return false, err
	}
	dev, _, err := a.p.Store.ListResults(ctx, project, core.EvalResultFilter{RunID: run.ID, Split: core.SplitDev})
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(dev, func(res core.EvalResult) bool { return res.GenCallID == id }), nil
}
