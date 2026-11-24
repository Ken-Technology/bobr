// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
)

// captureReader is the reading side of the capture writer.
type captureReader interface {
	Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error)
}

// getCapture is GET /admin/v1/calls/{id}/capture: the request and response text kept for a call.
func (a *API) getCapture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rd, ok := a.p.Capturer.(captureReader)
	if !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "no capture for this call")
		return
	}
	req, resp, truncated, err := rd.Read(r.Context(), principal(r).Project, id)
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
