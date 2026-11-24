// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package api is bobr's HTTP API: the admin routes and, in later work, the gateway routes.
package api

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/signin"
	"github.com/Ken-Technology/bobr/internal/simple"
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

	StreamIdleTimeout time.Duration // the longest a streamed answer may go without a chunk; 0 means 60 seconds

	OIDC *signin.OIDC // OpenID Connect sign-in; nil when BOBR_OIDC_ISSUER is unset

	// The call path. wire.go sets each.
	Resolver core.Resolver
	Router   core.Router
	Gate     core.Gate
	Thinking core.ThinkingMapper
	Pricer   core.Pricer
	Ledger   core.Ledger
	Capturer core.Capturer
	Prompts  core.PromptFiller       // step 2: fills a bound prompt
	Cache    core.ResponseCache      // step 3: answers from a stored answer
	Planner  core.CachePlanner       // step 4: the vendor prompt-cache plan
	Admitter core.Admitter           // step 5: before each attempt spends money
	Observer core.CallObserver       // step 7: once per call, after its last row
	Adapters map[string]core.Adapter // keyed by VendorSpec.Adapter: "openai", "anthropic"

	Web http.Handler // the web app, for GET and HEAD on paths outside the API; nil answers the JSON 404
}

// API serves every route.
type API struct {
	p      Parts
	bodies *semaphore.Weighted // the bytes of call bodies being held; see readCallBody
}

// New returns the API on p. Each call hook left nil is its no-op from internal/simple, so a test that
// builds Parts by hand keeps working.
func New(p Parts) *API {
	budget := p.BodyBudget
	if budget <= 0 {
		budget = bodyBudget
	}
	if p.Prompts == nil {
		p.Prompts = simple.Prompts{}
	}
	if p.Cache == nil {
		p.Cache = simple.Cache{}
	}
	if p.Planner == nil {
		p.Planner = simple.Planner{}
	}
	if p.Admitter == nil {
		p.Admitter = simple.Admitters{}
	}
	if p.Observer == nil {
		p.Observer = simple.Observer{}
	}
	return &API{p: p, bodies: semaphore.NewWeighted(budget)}
}

// Handler returns the mux with every route of Routes, each wrapped by wrap, plus a catch-all "/".
// The catch-all hands a GET or HEAD outside the API to Parts.Web when it is set, and answers
// anything else 404 not_found in the admin format.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range a.Routes() {
		mux.Handle(rt.Pattern, a.wrap(rt))
	}
	mux.Handle("/mcp", a.wrap(Route{Pattern: "/mcp", Role: RoleNone, Format: FormatAdmin, Handler: a.mcpNotAllowed}))
	mux.Handle("/", a.wrap(Route{Pattern: "/", Role: RoleNone, Format: FormatAdmin, Handler: func(w http.ResponseWriter, r *http.Request) {
		if a.p.Web != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isAPIPath(r.URL.Path) {
			a.p.Web.ServeHTTP(w, r)
			return
		}
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "no such route")
	}}))
	return mux
}

// isAPIPath reports whether path belongs to the API: /healthz, /mcp, or under /admin/, /auth/, /v1/ or /v2/.
// The bare /admin, /auth, /v1 and /v2 count too, so they keep the JSON 404 an API client expects.
func isAPIPath(path string) bool {
	if path == "/healthz" || path == "/mcp" {
		return true
	}
	for _, root := range []string{"/admin", "/auth", "/v1", "/v2"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}
