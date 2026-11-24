// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// ResolveStandIn answers GET /admin/v1/resolve for srv the way task 04's route does: the Bearer key must be
// srv.AdminKey (else 401 unauthorized), then Parts.Resolver on Parts.Registry.Snapshot(srv.Project) with the
// query as a core.ResolveInput; ErrInvalid is 400 invalid, ErrNotFound 404 not_found, other errors 500 internal,
// all as {"error": {"code", "message"}}; success is 200 with the core.Resolved JSON.
//
// It calls the resolver bobr has wired through its interface, so it answers what bobr would, whichever
// resolver that is. The gateway installs it only while bobr does not serve the route itself.
func ResolveStandIn(srv *servertest.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			writeAdminError(w, http.StatusUnauthorized, "unauthorized", "missing API key")
			return
		}
		if subtle.ConstantTimeCompare([]byte(auth), []byte("Bearer "+srv.AdminKey)) != 1 {
			writeAdminError(w, http.StatusUnauthorized, "unauthorized", "invalid API key")
			return
		}
		q := r.URL.Query()
		typ := core.OperationType(q.Get("type"))
		if typ == "" {
			typ = core.TypeChat
		}
		if !core.KnownType(typ) {
			writeAdminError(w, http.StatusBadRequest, "invalid",
				"type must be one of chat, embedding, rerank, transcription, speech, image, video, ocr, evaluation, external")
			return
		}
		snap, err := srv.Parts.Registry.Snapshot(srv.Project)
		var res *core.Resolved
		if err == nil {
			// As on the real route, an unknown operation is resolved and not registered.
			res, err = srv.Parts.Resolver.Resolve(registry.WithoutRegistering(r.Context()), snap, core.ResolveInput{
				Project: srv.Project, Operation: q.Get("operation"), RequestedModel: q.Get("model"), Type: typ,
				Tenant: q.Get("tenant"), Entity: q.Get("entity"), UnitKey: q.Get("unit"),
				Variant: q.Get("variant"), Fallback: q.Get("fallback") == "true",
			})
		}
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, res)
		case errors.Is(err, core.ErrInvalid):
			writeAdminError(w, http.StatusBadRequest, "invalid", err.Error())
		case errors.Is(err, core.ErrNotFound):
			writeAdminError(w, http.StatusNotFound, "not_found", err.Error())
		default:
			writeAdminError(w, http.StatusInternalServerError, "internal", err.Error())
		}
	}
}

// writeAdminError writes bobr's admin error format: {"error": {"code", "message"}}.
func writeAdminError(w http.ResponseWriter, status int, code, message string) {
	type detail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	writeJSON(w, status, struct {
		Error detail `json:"error"`
	}{detail{code, message}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
