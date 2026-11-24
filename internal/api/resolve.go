// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// resolve is GET /admin/v1/resolve: the config a call with these inputs would run with. SDKs keep it for
// when the gateway is down. It writes nothing: an operation the registry does not know is resolved as a
// call would resolve it, and not registered.
func (a *API) resolve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := principal(r).Project
	in := core.ResolveInput{
		Project: project, Operation: q.Get("operation"), RequestedModel: q.Get("model"), Type: core.OperationType(q.Get("type")),
		Tenant: q.Get("tenant"), Entity: q.Get("entity"), UnitKey: q.Get("unit"), Variant: q.Get("variant"),
	}
	if msg := textFilters(q, "operation", "model", "tenant", "entity", "unit", "variant"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	switch q.Get("fallback") {
	case "", "false":
	case "true":
		in.Fallback = true
	default:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "fallback must be true or false")
		return
	}
	if in.Type != "" && !core.KnownType(in.Type) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"type must be one of chat, embedding, rerank, transcription, speech, image, video, ocr, evaluation, external")
		return
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if in.Type == "" {
		// The named operation's own type, so a caller need not repeat it; else chat, as on the chat route.
		in.Type = core.TypeChat
		if op, ok := snap.Operations[in.Operation]; ok && op.Type != "" {
			in.Type = op.Type
		}
	}
	res, err := a.p.Resolver.Resolve(registry.WithoutRegistering(r.Context()), snap, in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
