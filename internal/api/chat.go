// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// chatCompletions is POST /v1/chat/completions, not streamed: OpenAI's format in and out.
func (a *API) chatCompletions(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBody(w, r, FormatOpenAI, core.TypeChat)
	if !ok {
		return
	}
	in := callInputFrom(r)
	req, model, err := openai.DecodeRequest(body)
	if err != nil {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	in.Request, in.Model = req, model
	if req.Stream {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", "streaming arrives in a later release")
		return
	}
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
