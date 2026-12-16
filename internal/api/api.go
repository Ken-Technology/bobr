// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package api is bobr's HTTP API: the gateway routes and the admin routes.
package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/inbox"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/signin"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/tenancy"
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

	// Jobs is the background work Server.Background runs.
	Jobs []Job
	// Closers run once at stop, after the ledger has closed, last added first, in one shared
	// 10-second window.
	Closers []func(ctx context.Context)
	// Bind funcs run once in New, in order, with the built API: for a part that calls back into it.
	Bind []func(a *API)
	// Notifier sends notifications to a project's channels. simple.Notifier drops every one.
	Notifier core.Notifier

	// Each workstream's fields go in one block under its own slot below, so two workstreams that each
	// add fields merge cleanly. Keep the blank line before each slot: gofmt then aligns each block alone.

	// cache: the response cache's parts.
	// Nil until the cache task that builds it merges; its routes answer notBuilt while it is nil.
	CacheAdmin      core.CacheAdmin
	CacheReporter   core.CacheReporter
	CacheAlerts     core.CacheAlerts
	CacheCalibrator core.CacheCalibrator
	CacheSimulator  core.CacheSimulator
	CachePlans      core.CachePlans
	CachePredictor  core.CachePredictor // the batch workstream reads it as a.Parts().CachePredictor
	CacheExplainer  core.CacheExplainer

	// budgets: the budgets' parts.
	QualityFloor core.QualityFloor // nil: no operation has a quality floor; the evals workstream sets it

	// batch: the batch lane's parts.
	Batch BatchParts // the batch workstream's handler parts; each nil one answers "not built yet"

	// prompts: the prompt store's parts.

	// evals: the eval runner's parts.
	Evals    core.EvalRunner // the eval service; nil leaves the eval routes answering "not built"
	EvalKeys core.EvalKeys   // the keys handlers pass to the eval store's text methods
	EvalHTTP *http.Client    // outbound calls of eval imports; wire.go sets it

	// ab: the experiments' parts.

	// catalog: the model catalog's parts.
	// Catalog is the model catalog; nil: every catalog route answers 404 not built yet.
	Catalog *modelcat.Service

	// adapters: the vendor adapters' parts.
	MediaMaxBytes  int64            // BOBR_MEDIA_MAX_BYTES: the largest media route body; 0 means 100 MiB, or BodyBudget when smaller
	SpeechMaxBytes int64            // BOBR_SPEECH_MAX_BYTES: the largest speech answer bobr buffers; 0 means 25 MiB
	MediaFetchOff  bool             // BOBR_MEDIA_FETCH=off: a media URL a vendor cannot fetch itself is refused
	MediaClient    *http.Client     // fetches media URLs; nil means outbound.NewClient(true): private ranges refused
	RealtimeDialer *net.Dialer      // dials realtime vendor sockets; nil means outbound.NewDialer(false)
	RealtimeOpen   time.Duration    // bounds a realtime dial (TCP, TLS, the 101) when its route entry sets no timeout_ms; 0 means 30 s
	Verdicts       core.VerdictSink // takes each evaluation call's verdicts; nil means simple.Verdicts{}
	// BOBR_REALTIME_MAX_SOCKETS: the realtime sockets the process holds at once; 0 means 256
	RealtimeMaxSockets int

	// observability: the spans' and the analytics feed's parts.
	Spans   core.SpanExporter    // span export; nil reads as simple.Spans
	Ingest  core.SpanIngester    // OTLP ingest; nil reads as simple.Ingest
	Metrics []core.MetricsSource // what GET /metrics reads
	// TraceMedia seals span media (secretbox purpose "trace_media"); nil answers GET /admin/v1/media/{id} as not built.
	TraceMedia core.SecretBox

	TraceComments core.SecretBox // seals comment bodies (secretbox purpose "trace_comments"); nil answers the comment routes as not built

	MediaUploadKey []byte // signs Langfuse media upload links (secretbox purpose "trace_media_upload"); nil answers the media routes as not built
	// BOBR_PUBLIC_URL: the base of those links, where "" uses the host the media start came to, and of the channel
	// test's link, where "" links relatively.
	PublicURL string

	// tenancy: the tenants' parts.
	TenantKeyBox core.SecretBox   // the box that seals tenant keys, of purpose secretbox.PurposeTenantKeys
	KeyVerifier  core.KeyVerifier // checks a tenant key with its vendor when it is set; nil is tenancy.Unverified

	// surfaces: the CLI's, MCP's and web app's parts.

	// rate limits: the call path's step 3b, after the cache lookup and before the cache plan, once per gateway
	// call; and the rate limits at entry, read at step 3a (Room) and taken at each try of an entry that names one
	// (TakeTry). nil is simple.RateLimiter, which limits nothing.
	RateLimiter core.RateLimiter
}

// API serves every route.
type API struct {
	p      Parts
	bodies *semaphore.Weighted // the bytes of call bodies being held; see readCallBody
	otlp   *semaphore.Weighted // the OTLP requests being read, unzipped and ingested; see otlpTraces

	metricsAdmin metricsAdmin // the catalog admin project, for GET /metrics and the health job; see InstanceAdmin

	lookups       *keyLookups[core.APIKey]         // the key check's lookups in the database; see authenticate
	tenantLookups *keyLookups[core.TenantKeyState] // the tenant key check's lookups in the database; see checkTenantKeys
	keyUse        *keyUse                          // when each API key was last accepted, until KeyUseJob writes it

	sockets *realtimeSockets // the realtime sockets open in the process: the cap, the gauge, DrainRealtime

	inbox *inbox.Service // the inbox, built in New from the final parts; see Inbox
}

// New returns the API on p. Each call hook and the notifier left nil is its no-op from internal/simple,
// so a test that builds Parts by hand keeps working. Then it calls each Bind func, in order, with the API.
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
	if p.RateLimiter == nil {
		p.RateLimiter = simple.RateLimiter{}
	}
	if p.Observer == nil {
		p.Observer = simple.Observer{}
	}
	if p.Notifier == nil {
		p.Notifier = simple.Notifier{}
	}
	if p.KeyVerifier == nil {
		p.KeyVerifier = tenancy.Unverified{}
	}
	// adapters: no verdict writer keeps nothing; media URLs from callers never reach private ranges.
	if p.Verdicts == nil {
		p.Verdicts = simple.Verdicts{}
	}
	if p.MediaClient == nil {
		p.MediaClient = outbound.NewClient(true)
	}
	if p.RealtimeDialer == nil {
		p.RealtimeDialer = outbound.NewDialer(false)
	}
	a := &API{p: p, bodies: semaphore.NewWeighted(budget)}
	a.sockets = newRealtimeSockets(p.RealtimeMaxSockets)
	a.p.Metrics = append(a.p.Metrics[:len(a.p.Metrics):len(a.p.Metrics)], a.sockets) // a copy: the caller's slice stays as it was
	a.otlp = semaphore.NewWeighted(otlpInFlight)
	a.lookups = newKeyLookups(func(ctx context.Context, sha256Hexes []string) (map[string]core.APIKey, error) {
		return a.p.Store.FindKeys(ctx, sha256Hexes)
	})
	a.tenantLookups = newKeyLookups(func(ctx context.Context, ids []string) (map[string]core.TenantKeyState, error) {
		return a.p.Store.TenantKeyStates(ctx, ids)
	})
	a.keyUse = &keyUse{used: map[string]time.Time{}}
	// inbox: built from a.p, the parts after the defaults and every test tweak. It reads nothing until a request
	// comes, so a nil Store (api.New(api.Parts{}) in the roles test) is fine.
	a.inbox = inbox.New(inbox.Deps{Store: a.p.Store, Registry: a.p.Registry, Catalog: a.p.Catalog, Prober: a, Clock: a.p.Clock, Log: a.p.Log})
	for _, bind := range p.Bind {
		bind(a)
	}
	return a
}

// Parts returns the parts the API runs with, the defaults New filled in included. A part that needs a
// hook part (the resolver, router, admitter, observer or notifier) reads it here when it runs: wire.go
// wraps those parts after the line that builds the part, so a value taken in wire.go is the wrong one.
func (a *API) Parts() Parts { return a.p }

// Inbox returns the inbox service New built from the final parts.
func (a *API) Inbox() *inbox.Service { return a.inbox }

// Handler returns the mux with every route of Routes, each wrapped by wrap, plus a catch-all "/".
// The catch-all hands a GET or HEAD outside the API to Parts.Web when it is set, and answers
// anything else 404 not_found in the admin format.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range a.Routes() {
		h := a.wrap(rt)
		if rt.Pattern == realtimePattern {
			h = withErrorHeaders(h) // outside the key check, so its answers carry the headers too
		}
		mux.Handle(rt.Pattern, h)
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

// notBuilt answers a route whose task has not merged yet: 404 not_found, "<pattern> is not built yet",
// in the error format of the route in Routes whose pattern is r.Pattern (FormatAdmin when none is).
// It reads the pattern from r.Pattern, which the ServeMux of Handler sets.
func (a *API) notBuilt(w http.ResponseWriter, r *http.Request) {
	f := FormatAdmin
	for _, rt := range a.Routes() {
		if rt.Pattern == r.Pattern {
			f = rt.Format
			break
		}
	}
	writeError(w, f, http.StatusNotFound, "not_found", r.Pattern+" is not built yet")
}

// isAPIPath reports whether path belongs to the API: /healthz, /mcp, /metrics, or under /admin/, /auth/, /otlp/,
// /v1/, /v2/ or /api/ (the Langfuse-shaped routes). The bare roots count too, so they keep the JSON 404 an API
// client expects.
func isAPIPath(path string) bool {
	if path == "/healthz" || path == "/mcp" || path == "/metrics" {
		return true
	}
	for _, root := range []string{"/admin", "/auth", "/otlp", "/v1", "/v2", "/api"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}
