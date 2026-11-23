// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
)

// maxCallBody is the largest request body a call route reads.
const maxCallBody = 32 << 20

// chatCompletions is POST /v1/chat/completions, not streamed: OpenAI's format in and out.
func (a *API) chatCompletions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCallBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, FormatOpenAI, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 32 MiB")
			return
		}
		writeError(w, FormatOpenAI, http.StatusBadRequest, "invalid", "the body could not be read")
		return
	}
	req, model, err := openai.DecodeRequest(body)
	if err != nil {
		writeError(w, FormatOpenAI, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if req.Stream {
		writeError(w, FormatOpenAI, http.StatusBadRequest, "invalid", "streaming arrives in a later release")
		return
	}
	in := callInputFrom(r)
	in.Request, in.Model = req, model
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	out, err := openai.EncodeResponse(res.Response, res.Resolved.ModelName, a.p.Clock.Now().Unix())
	if err != nil {
		a.p.Log.Error("encode answer", "call_id", res.CallID, "err", err)
		writeError(w, FormatOpenAI, http.StatusInternalServerError, "internal", "internal error; the server log has the details")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// listModels is GET /v1/models: the registry's models in OpenAI's list format, sorted by id.
func (a *API) listModels(w http.ResponseWriter, r *http.Request) {
	snap, err := a.p.Registry.Snapshot(principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatOpenAI, err)
		return
	}
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	data := make([]model, 0, len(snap.Models))
	for name := range snap.Models {
		data = append(data, model{ID: name, Object: "model", OwnedBy: "bobr"})
	}
	slices.SortFunc(data, func(x, y model) int { return strings.Compare(x.ID, y.ID) })
	writeJSON(w, http.StatusOK, struct {
		Object string  `json:"object"`
		Data   []model `json:"data"`
	}{"list", data})
}
