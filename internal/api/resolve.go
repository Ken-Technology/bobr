// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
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
	// The caller is the key that asks, as on its own calls, so a budget on that caller switches the model here too.
	in := core.ResolveInput{
		Project: project, Operation: q.Get("operation"), RequestedModel: q.Get("model"), Type: core.OperationType(q.Get("type")),
		Tenant: q.Get("tenant"), Caller: principal(r).Name, Entity: q.Get("entity"), UnitKey: q.Get("unit"), Variant: q.Get("variant"),
	}
	if msg := textFilters(q, "operation", "model", "tenant", "entity", "unit", "variant"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	// tenancy: the call's own pick and privacy requirement, as X-Bobr-Pick and X-Bobr-Privacy give them.
	if msg := textFilters(q, "pick"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	if p := q.Get("pick"); p != "" && !core.ValidModelRef(p) { // a bad pick is refused, never ignored
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "pick must be a model name or alias")
		return
	}
	need, err := core.ParsePrivacy(q.Get("privacy"))
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	in.Pick, in.Privacy = q.Get("pick"), need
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
			"type must be one of chat, embedding, rerank, transcription, speech, image, video, ocr, evaluation, external, realtime")
		return
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// As a call reads them: a former operation name is the operation's current name, and an alias or a former
	// model name is its model. An @level suffix is checked, but the level changes nothing here.
	in.Operation, _ = snap.CurrentName(core.KindOperation, in.Operation)
	for _, name := range []*string{&in.RequestedModel, &in.Pick} {
		if *name == "" {
			continue
		}
		if *name, _, err = snap.CanonicalModel(*name); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return
		}
	}
	if in.Type == "" {
		// The named operation's own type, so a caller need not repeat it; else chat, as on the chat route.
		in.Type = core.TypeChat
		if op, ok := snap.Operations[in.Operation]; ok && op.Type != "" {
			in.Type = op.Type
		}
	}
	// tenancy: with the tenant key check, as a call resolves, so a key revoked on another process shows as gone here too.
	_, res, err := a.resolveLive(registry.WithoutRegistering(r.Context()), snap, in)
	var ve *core.VendorError
	switch {
	case err == nil:
	case refusalOf(err) != nil: // tenancy: a refusal (a pick, a tenant key) is answered as the call would be
		status, code := callErrorStatus(err)
		writeError(w, FormatAdmin, status, code, err.Error())
		return
	case errors.As(err, &ve): // tenancy: privacy_unmet, with the requirement, each vendor and its reason
		status, code := callErrorStatus(err)
		writeError(w, FormatAdmin, status, code, ve.Message)
		return
	default:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
