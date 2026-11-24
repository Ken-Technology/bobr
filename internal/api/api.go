// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package api is bobr's HTTP API: the admin routes and, in later work, the gateway routes.
package api

import (
	"log/slog"
	"net/http"

	"golang.org/x/sync/semaphore"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// Parts is every replaceable part the handlers use. internal/server/wire.go is the only place that builds one.
type Parts struct {
	Store          core.Store
	Box            core.SecretBox
	Clock          core.Clock
	Registry       *registry.Memory
	Log            *slog.Logger
	Version        string
	BootstrapToken string
	SignIn         string // how the web app signs in, for GET /healthz: "oidc" when BOBR_OIDC_ISSUER is set, else "key"
	BodyBudget     int64  // BOBR_BODY_BUDGET: the most bytes of call bodies the process holds at once; 0 means 512 MiB

	OIDC *signin.OIDC // OpenID Connect sign-in; nil when BOBR_OIDC_ISSUER is unset

	// The call path. wire.go sets each.
	Resolver core.Resolver
	Router   core.Router
	Gate     core.Gate
	Thinking core.ThinkingMapper
	Pricer   core.Pricer
	Ledger   core.Ledger
	Capturer core.Capturer
	Adapters map[string]core.Adapter // keyed by VendorSpec.Adapter: "openai", "anthropic"
}

// API serves every route.
type API struct {
	p      Parts
	bodies *semaphore.Weighted // the bytes of call bodies being held; see readCallBody
}

// New returns the API on p.
func New(p Parts) *API {
	budget := p.BodyBudget
	if budget <= 0 {
		budget = bodyBudget
	}
	return &API{p: p, bodies: semaphore.NewWeighted(budget)}
}

// Handler returns the mux with every route of Routes, each wrapped by wrap.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range a.Routes() {
		mux.Handle(rt.Pattern, a.wrap(rt))
	}
	mux.Handle("/mcp", a.wrap(Route{Pattern: "/mcp", Role: RoleNone, Format: FormatAdmin, Handler: a.mcpNotAllowed}))
	mux.Handle("/", a.wrap(Route{Pattern: "/", Role: RoleNone, Format: FormatAdmin, Handler: func(w http.ResponseWriter, r *http.Request) {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "no such route")
	}}))
	return mux
}
