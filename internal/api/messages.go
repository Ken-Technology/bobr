// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

// messages is POST /v1/messages: the Anthropic-format route, not streamed yet. Its answer is in Anthropic's
// format whatever format the vendor behind the operation speaks.
func (a *API) messages(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBody(w, r, FormatAnthropic, core.TypeChat)
	if !ok {
		return
	}
	in := callInputFrom(r)
	req, model, err := anthropic.DecodeRequest(body)
	if err != nil {
		a.refuse(w, FormatAnthropic, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	in.Request, in.Model = req, model
	if req.Stream {
		a.refuse(w, FormatAnthropic, in, http.StatusBadRequest, "invalid", "streaming arrives in a later release")
		return
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatAnthropic, res)
		return
	}
	out, err := anthropic.EncodeResponse(res.Response, res.Resolved.ModelName)
	if err != nil {
		a.p.Log.Error("encode answer", "call_id", res.CallID, "err", err)
		writeError(w, FormatAnthropic, http.StatusInternalServerError, "internal", "internal error; the server log has the details")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
