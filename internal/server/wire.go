// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"cmp"
	"context"
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/alerts"
	"github.com/Ken-Technology/bobr/internal/ab/assign"
	abjob "github.com/Ken-Technology/bobr/internal/ab/job"
	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/adapter/bedrock"
	"github.com/Ken-Technology/bobr/internal/adapter/deepgram"
	"github.com/Ken-Technology/bobr/internal/adapter/elevenlabs"
	"github.com/Ken-Technology/bobr/internal/adapter/gemini"
	"github.com/Ken-Technology/bobr/internal/adapter/mapped"
	"github.com/Ken-Technology/bobr/internal/adapter/mistral"
	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/adapter/wire"
	obsalerts "github.com/Ken-Technology/bobr/internal/alerts"
	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/budget"
	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/testspend"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/hold"
	"github.com/Ken-Technology/bobr/internal/ledger"
	"github.com/Ken-Technology/bobr/internal/media"
	"github.com/Ken-Technology/bobr/internal/metrics"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/notify"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/pool"
	"github.com/Ken-Technology/bobr/internal/pricing"
	"github.com/Ken-Technology/bobr/internal/promptcache"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/ratelimit"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/respcache"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/sessionpin"
	"github.com/Ken-Technology/bobr/internal/signin"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/tenancy"
	"github.com/Ken-Technology/bobr/internal/thinking"
	"github.com/Ken-Technology/bobr/internal/traces"
	"github.com/Ken-Technology/bobr/internal/verdict"
	"github.com/Ken-Technology/bobr/web"
)

// Wire builds every part of bobr. It is the only place that constructs a part: a task that replaces a
// part changes that part's one line here. It has eight sections, each with its rule, and a slot for each
// workstream where its lines go: a slot is a comment with a blank line before it, so gofmt never aligns
// across two slots and two workstreams that each add lines under their own slot merge cleanly.
func Wire(cfg config.Config, st core.Store, log *slog.Logger, version string) (api.Parts, error) {
	box, err := secretbox.New(cfg.MasterKey, secretbox.PurposeSecrets)
	if err != nil {
		return api.Parts{}, err
	}

	// Store wrappers, innermost first, inside changehook.Wrap. Each embeds core.Store, so every core.Store
	// method it does not change passes through. changehook.Wrap stays outermost: Background finds the
	// change webhook delivery (its Run) on Parts.Store, and a wrapper outside it would hide it. Every
	// part below is built on the wrapped store.

	// prompts: the prompt guard.
	st = prompts.Wrap(st, log, append(prompts.DefaultChecks(), eval.PromotionCheck(st))...)

	// ab: the experiment state guard.
	st = ab.Guard(st)

	st = changehook.Wrap(st, box, outbound.NewClient(cfg.OutboundPrivate == "deny"), log)

	// The parts every request needs, and how a person signs in.
	p := api.Parts{Store: st, Box: box, Clock: systemClock{}, Log: log, Version: version, BootstrapToken: cfg.BootstrapToken, SignIn: "key"}
	if cfg.OIDCIssuer != "" {
		p.OIDC, err = signin.New(signin.Config{Issuer: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID, ClientSecret: cfg.OIDCClientSecret,
			PublicURL: cfg.PublicURL, AllowedDomains: cfg.AllowedDomains, MasterKey: cfg.MasterKey, Clock: p.Clock})
		if err != nil {
			return api.Parts{}, err
		}
		p.SignIn = "oidc"
	}

	// Foundation parts, one per line. A blank line parts the lines, so two tasks that each change one
	// part merge cleanly.

	p.BodyBudget = cfg.BodyBudget

	p.Registry = registry.New(st, 2*time.Second, log)

	p.Resolver = registry.NewResolver(st, p.Registry, log)

	p.Gate = gate.New(monoClock{}, log, gate.Options{})

	p.Router = &route.Engine{Gate: p.Gate, Log: log}

	p.Thinking = thinking.Ladder{}

	p.Pricer = pricing.Pricer{}

	p.Ledger = ledger.New(st, log, ledger.Options{SpillPath: cfg.LedgerSpill})

	capBox, err := secretbox.New(cfg.MasterKey, capture.BoxPurpose)
	if err != nil {
		return api.Parts{}, err
	}
	p.Capturer = capture.New(st, capBox, p.Registry, p.Clock, log, capture.Options{})

	// The one HTTP client for the vendor adapters. The change webhook has its own (above), so a slow receiver never holds the adapters' connections.
	client := outbound.NewClient(cfg.OutboundPrivate == "deny")

	p.Adapters = map[string]core.Adapter{

		"openai": sessionpin.CacheKeys(openai.New(client)),

		"anthropic": sessionpin.CacheKeys(anthropic.New(client)),
	}

	p.StreamIdleTimeout = cfg.StreamIdleTimeout

	p.Web = web.Handler()

	// Transport wrappers on the shared client. A wrapper changes client.Transport in place, so the
	// adapters built above see it.

	// budgets: the vendor rate-limit reader.
	client.Transport = pool.RateLimitTransport(client.Transport)

	// Workstream parts. A workstream builds its parts, store views, jobs (p.Jobs = append(p.Jobs, ...)),
	// closers and bind funcs in one block under its slot. Its store methods are on p.Store (each
	// workstream's store interface is embedded in core.Store), so it takes no type assertion and no copy
	// of the store from before the wrappers.

	// cache: the response cache.
	// The response cache (internal/respcache). Cache tasks 03 (single flight) and 05 (buckets) each add one option line.
	cacheOpts := []respcache.Option{
		respcache.WithSingleFlight(0),
		respcache.WithBuckets(),
	}
	respCache, err := respcache.New(respcache.Config{Store: p.Store, Registry: p.Registry, Master: cfg.MasterKey,
		Clock: p.Clock, Log: log}, cacheOpts...)
	if err != nil {
		return api.Parts{}, err
	}
	p.Jobs = append(p.Jobs, respCache.HitsJob())
	p.Closers = append(p.Closers, respCache.Close)
	p.CacheAdmin = respcache.NewAdmin(p.Store, p.Clock, respCache)
	p.Jobs = append(p.Jobs, respcache.SweepJob())
	// The plan in force per operation variant, reloaded every minute (cache task 12).
	cachePlanSource := promptcache.NewPlanCache(p.Store, log)
	p.Jobs = append(p.Jobs, cachePlanSource.Job())
	cacheKeyer, err := respcache.NewKeyer(cfg.MasterKey)
	if err != nil {
		return api.Parts{}, err
	}
	// Prompt fingerprints (cache task 07): computed on the call path, written off it.
	cacheFingerprints := promptcache.NewFingerprinter(cacheKeyer.NewMAC, cacheKeyer.ComponentHashes, p.Clock)
	cacheRecorder := promptcache.NewRecorder(promptcache.RecorderConfig{Store: p.Store, Registry: p.Registry,
		Fingerprint: cacheFingerprints, Clock: p.Clock, Log: log})
	p.Jobs = append(p.Jobs, cacheRecorder.Job())
	p.Closers = append(p.Closers, cacheRecorder.Close)
	// Prompt-cache affinity headers (cache task 08): every adapter built so far, outside sessionpin.CacheKeys.
	for name, ad := range p.Adapters {
		p.Adapters[name] = promptcache.AffinityHeaders(ad)
	}
	// The cache planner (internal/promptcache): one step per line. Cache tasks 07 (Fingerprint, Record),
	// 12 (Source, Apply) and 13 (Hold) each change their own lines.
	cachePlanner := promptcache.Chain{
		Fingerprint: cacheFingerprints,
		Source:      cachePlanSource,
		Apply:       promptcache.NewApplier(cacheKeyer.NewMAC),
		Hold:        promptcache.NewHold(p.Clock, p.Log),
		Record:      cacheRecorder,
	}
	p.CachePredictor = promptcache.NewLanes(p.Store, p.Registry, cachePlanner, p.Clock, log)
	// The alerter (cache task 22): claims each event once and sends it to the cache_notify channels. Cache tasks 16 and 21 raise through cacheAlerter.
	cacheAlerts := promptcache.NewAlerts(p.Store, p.Registry, p.Clock, log)
	var cacheAlerter promptcache.Alerter = cacheAlerts
	p.CacheAlerts = cacheAlerts
	// Cache task 16: prediction rows, tiers, the report and the job cache.predict.
	cacheReporter := promptcache.NewReporter(p.Store, p.Registry, cacheAlerter, p.Clock, p.Log)
	p.CacheReporter = cacheReporter
	p.Jobs = append(p.Jobs, cacheReporter.Job())
	p.Bind = append(p.Bind, cacheReporter.Bind)
	// Cache task 17: vendor fits and the job cache.calibrate.
	cacheCalibrator := promptcache.NewCalibrator(p.Store, p.Registry, p.Clock, p.Log)
	p.CacheCalibrator = cacheCalibrator
	p.Jobs = append(p.Jobs, cacheCalibrator.Job())
	p.CacheExplainer = promptcache.NewExplainer(p.Store, p.Registry, log)
	// Cache task 18: the levers engine behind simulate; cache task 21 calls cacheLevers.Choose.
	cacheLevers := promptcache.NewLevers(p.Store, p.Registry, p.Clock, p.Log)
	p.CacheSimulator = cacheLevers
	cachePlans := promptcache.NewPlanner(p.Store, p.Registry, cacheLevers, cacheAlerter, p.Clock, log)
	p.CachePlans = cachePlans
	p.Jobs = append(p.Jobs, cachePlans.Job())
	p.Bind = append(p.Bind, cachePlans.Bind)

	// budgets: the budget tracker and its jobs.
	node := budget.NewNodeID()
	bsvc := budget.New(budget.Options{Store: p.Store, Registry: p.Registry, Clock: p.Clock, Log: log, Node: node, Version: version})
	pl := pool.New(pool.Options{Store: p.Store, Box: p.Box, Clock: p.Clock, Log: log, Node: node})
	gateCloser, _ := p.Gate.(hold.VendorCloser)
	hl := hold.New(hold.Options{Store: p.Store, Clock: p.Clock, Log: log, Node: node, Fire: bsvc.Fire, Gate: gateCloser})
	p.Jobs = append(p.Jobs, bsvc.Jobs()...)
	p.Jobs = append(p.Jobs, pl.Jobs()...)
	p.Jobs = append(p.Jobs, hl.Jobs()...)
	p.Closers = append(p.Closers, bsvc.Close, pl.Close, hl.Close)

	// rate limits: per-bucket requests a minute, in memory, shared over the live processes.
	rl := ratelimit.New(ratelimit.Options{Nodes: p.Store, Node: node, Clock: p.Clock, Log: log})
	p.RateLimiter = rl
	p.Jobs = append(p.Jobs, rl.Jobs()...)

	// batch: the batch lane and its scheduler.
	// A Config built by hand, as tests build one, leaves the tick and the workers 0: those take the defaults.
	bat, err := batch.New(batch.Deps{Store: p.Store, Registry: p.Registry, MasterKey: cfg.MasterKey, Client: client,
		Tick: cmp.Or(cfg.BatchTick, config.DefaultBatchTick), Workers: cmp.Or(cfg.BatchWorkers, config.DefaultBatchWorkers),
		Clock: p.Clock, Log: log})
	if err != nil {
		return api.Parts{}, err
	}
	p.Batch = bat.Parts
	p.Jobs = append(p.Jobs, bat.Job())
	p.Bind = append(p.Bind, bat.Bind)

	// prompts: the prompt store.

	// evals: the eval runner.
	evalBox, err := secretbox.New(cfg.MasterKey, "evals")
	if err != nil {
		return api.Parts{}, err
	}
	p.EvalKeys = core.NewEvalKeys(evalBox, cfg.MasterKey)
	p.EvalHTTP = outbound.NewClient(cfg.OutboundPrivate == "deny")
	evalsvc := eval.New(eval.Options{Store: p.Store, Registry: p.Registry, Ledger: p.Ledger, Pricer: p.Pricer,
		Box: evalBox, MasterKey: cfg.MasterKey, Clock: p.Clock, Log: log})
	p.Evals = evalsvc
	p.Bind = append(p.Bind, evalsvc.Bind)
	p.Jobs = append(p.Jobs, evalsvc.Jobs()...)
	p.QualityFloor = eval.QualityFloor(p.Store)

	// ab: the experiments.
	p.Jobs = append(p.Jobs, abjob.Job(alerts.Notify{}, alerts.AutoStop{}))

	// catalog: the model catalog.
	p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box, Client: client, Clock: p.Clock, Log: log, Config: cfg})
	p.Pricer = modelcat.Pricer{Inner: p.Pricer}
	// catalog: the scheduler runs every source that is due, one process at a time. A process's first round, at
	// start, does nothing: the first fetch waits a minute, so a process that is starting (or a test server whose
	// project is being made) fetches nothing before it is up.
	fetchStarted := false // rounds of one job never overlap in a process
	p.Jobs = append(p.Jobs, api.Job{Name: "catalog.fetch", Every: time.Minute, Run: func(ctx context.Context, a *api.API) error {
		if !fetchStarted {
			fetchStarted = true
			return nil
		}
		if cat := a.Parts().Catalog; cat != nil {
			return cat.FetchDue(ctx, a)
		}
		return nil
	}})
	// catalog: the embedded seed loads into an empty catalog, so an install that is offline has a catalog. Once
	// the catalog holds a model a round is one query. As for catalog.fetch, a process's first round, at start,
	// does nothing: the seed loads a minute after start, or a minute after the first project is made, and a test
	// server whose project is being made loads none.
	seedStarted := false // rounds of one job never overlap in a process
	p.Jobs = append(p.Jobs, api.Job{Name: "catalog.seed", Every: time.Minute, Run: func(ctx context.Context, a *api.API) error {
		if !seedStarted {
			seedStarted = true
			return nil
		}
		if cat := a.Parts().Catalog; cat != nil {
			return cat.Seed(ctx, a)
		}
		return nil
	}})
	// Notice delivery: one round at a time across processes; the notifier is read when the round runs.
	p.Jobs = append(p.Jobs, api.Job{
		Name:  "catalog.notices",
		Every: 10 * time.Second,
		Run: func(ctx context.Context, a *api.API) error {
			ap := a.Parts()
			if ap.Catalog == nil {
				return nil
			}
			return ap.Catalog.Deliver(ctx, ap.Notifier)
		},
	})
	// The 7-day measure: each hour, in one process at a time, the moves made 7 days ago or more and not measured yet.
	p.Jobs = append(p.Jobs, api.Job{
		Name:  "catalog.measure",
		Every: time.Hour,
		Run: func(ctx context.Context, a *api.API) error {
			if c := a.Parts().Catalog; c != nil {
				return c.Measure(ctx)
			}
			return nil
		},
	})
	// Move evals: after a move the catalog compares the old and the new model through the eval service; each
	// minute, in one process at a time, catalog.evals polls the running compares and reports each that ended.
	p.Catalog.Evaluator = evalsvc
	p.Jobs = append(p.Jobs, api.Job{
		Name:  "catalog.evals",
		Every: time.Minute,
		Run: func(ctx context.Context, a *api.API) error {
			if c := a.Parts().Catalog; c != nil {
				return c.PollEvals(ctx)
			}
			return nil
		},
	})

	// adapters: the vendor adapters beyond openai and anthropic.
	p.MediaMaxBytes, p.SpeechMaxBytes, p.MediaFetchOff = cfg.MediaMaxBytes, cfg.SpeechMaxBytes, cfg.MediaFetchOff
	p.RealtimeMaxSockets = cfg.RealtimeMaxSockets
	p.MediaClient = outbound.NewClient(true) // caller URLs: private ranges refused, whatever BOBR_OUTBOUND_PRIVATE says
	// Vendor sockets follow BOBR_OUTBOUND_PRIVATE, as the adapters' client does.
	p.RealtimeDialer = outbound.NewDialer(cfg.OutboundPrivate == "deny")

	p.Adapters["wire"] = wire.New(client)

	p.Adapters["deepgram"] = deepgram.New(client)
	p.Adapters["elevenlabs"] = elevenlabs.New(client)

	p.Adapters["mistral"] = mistral.New(client)

	p.Adapters["mapped"] = mapped.New(client)

	p.Adapters["gemini"] = gemini.New(client)

	p.Adapters["bedrock"] = bedrock.New(client)

	verdicts := verdict.New(p.Store, p.Registry, p.Clock, log, verdict.Options{})
	p.Verdicts = verdicts
	p.Closers = append(p.Closers, func(ctx context.Context) { _ = verdicts.Close(ctx) }) // Close logs what it could not store
	p.Jobs = append(p.Jobs, api.Job{Name: verdict.SweepJobName, Every: verdict.SweepEvery,
		Run: func(ctx context.Context, a *api.API) error {
			return verdict.Sweep(ctx, a.Parts().Store, a.Parts().Clock.Now(), log)
		}})

	// observability: the spans and the analytics feed.
	otelCaptures, _ := p.Capturer.(otel.CaptureReader)
	otelExporter := otel.New(otel.Deps{Store: p.Store, Snapshots: p.Registry, Box: box, Client: client, Captures: otelCaptures,
		Clock: p.Clock, Log: log, PublicURL: cfg.PublicURL, Version: version, Instance: core.NewID()})
	p.Spans = otelExporter
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.export", Every: time.Second, PerProcess: true,
		Run:   func(ctx context.Context, _ *api.API) error { return otelExporter.Flush(ctx) },
		Drain: otelExporter.Drain})
	// Drains run side by side, so this one drains the exporter itself first: the last health row comes after the last send.
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.export_health", Every: time.Minute, PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error { return otelExporter.WriteHealth(ctx) },
		Drain: func(ctx context.Context) {
			otelExporter.Drain(ctx)
			_ = otelExporter.WriteHealth(ctx)
		}})
	p.Metrics = append(p.Metrics, otelExporter)
	// The alerts: one pass a minute in one process at a time (the job lock), with the notifier read on each pass,
	// and the firing gauge every process reports from the stored states.
	firing := &obsalerts.Firing{Store: p.Store}
	p.Metrics = append(p.Metrics, firing)
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.alerts", Every: time.Minute,
		Run: func(ctx context.Context, a *api.API) error {
			ap := a.Parts()
			return obsalerts.Pass(ctx, ap.Store, ap.Notifier, ap.Clock.Now(), cfg.PublicURL, ap.Log)
		}})

	channels := notify.New(p.Store, p.Box, client, p.Log)
	p.Metrics = append(p.Metrics, channels)
	health := notify.NewHealth(p.Log, cfg.PublicURL)
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.health", Every: time.Minute, PerProcess: true,
		Run: func(ctx context.Context, a *api.API) error {
			ap := a.Parts()
			return health.Round(ctx, ap.Store, ap.Notifier, ap.Metrics, ap.Clock.Now(), a.InstanceAdmin)
		}})

	callMetrics := metrics.NewObserver()
	p.Metrics = append(p.Metrics, callMetrics)
	if lw, ok := p.Ledger.(interface{ Stats() ledger.Stats }); ok {
		p.Metrics = append(p.Metrics, metrics.Ledger{Stats: lw.Stats})
	}

	// observability: OTLP ingest (task 08)
	ingest := otlp.New(p.Store, p.Registry, p.Capturer, p.Clock, log, otlp.Options{PublicURL: cfg.PublicURL, Pricer: p.Pricer})
	p.Ingest = ingest
	p.Metrics = append(p.Metrics, ingest)
	p.Metrics = append(p.Metrics, ingest.SpanMetrics()) // observability: trace store outcomes (task 43)
	ingest.SetEvalKeys(p.EvalKeys)                      // observability: imported scores' reasons (task 50)
	// observability: span media (task 44)
	mediaBox, err := secretbox.New(cfg.MasterKey, traces.MediaBoxPurpose)
	if err != nil {
		return api.Parts{}, err
	}
	p.TraceMedia = mediaBox
	ingest.SetMediaBox(mediaBox)
	// observability: the cleanup of capture-off traces a span write had no time to finish, every 5 seconds (locked).
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.capture_off", Every: 5 * time.Second,
		Run: func(ctx context.Context, _ *api.API) error { return ingest.CaptureOffRound(ctx) }})

	// observability: the hourly rollups (task 13), recomputed in one process at a time (the job lock).
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.rollups", Every: time.Minute,
		Run: func(ctx context.Context, a *api.API) error { return analytics.RefreshRound(ctx, a.Parts().Store) }})

	// observability task 45: trace summaries every 5 seconds, trace retention every hour (both locked).
	p.Jobs = append(p.Jobs,
		api.Job{Name: "observability.traces", Every: 5 * time.Second,
			Run: func(ctx context.Context, a *api.API) error { return traces.RefreshRound(ctx, a.Parts().Store) }},
		api.Job{Name: "observability.traces_retention", Every: time.Hour,
			Run: func(ctx context.Context, a *api.API) error {
				return traces.RetentionRound(ctx, a.Parts().Store, a.Parts().Clock.Now(), a.Parts().Log)
			}})
	// observability task 73: the full-text index of trace text, every 5 seconds (locked).
	search := traces.NewSearcher()
	p.Jobs = append(p.Jobs, api.Job{Name: "observability.trace_search", Every: 5 * time.Second,
		Run: func(ctx context.Context, a *api.API) error {
			pp := a.Parts()
			rd, _ := pp.Capturer.(core.CaptureReader)
			return search.Round(ctx, traces.SearchDeps{Store: pp.Store, Snapshots: pp.Registry, Reader: rd, Now: pp.Clock.Now, Log: pp.Log})
		}})

	// observability task 51: the box that seals comments on traces and sessions.
	commentBox, err := secretbox.New(cfg.MasterKey, "trace_comments")
	if err != nil {
		return api.Parts{}, err
	}
	p.TraceComments = commentBox

	// observability task 53: the key that signs Langfuse media upload links.
	mediaUploadKey, err := secretbox.Key(cfg.MasterKey, "trace_media_upload")
	if err != nil {
		return api.Parts{}, err
	}
	p.MediaUploadKey = mediaUploadKey
	p.PublicURL = cfg.PublicURL

	// keys: when each API key was last used, written once a minute by each process.
	p.Jobs = append(p.Jobs, api.KeyUseJob())

	// tenancy: the tenants.
	tkBox, err := secretbox.New(cfg.MasterKey, secretbox.PurposeTenantKeys)
	if err != nil {
		return api.Parts{}, err
	}
	p.TenantKeyBox = tkBox
	p.KeyVerifier = tenancy.HTTPVerifier{Client: outbound.NewClient(cfg.OutboundPrivate == "deny")}

	// surfaces: the CLI, MCP and web app parts.

	// Hooks. Each is its no-op until a workstream builds it: the workstream that builds a hook changes
	// that one line to its part.

	p.Prompts = prompts.Filler{}

	p.Cache = respCache

	p.Planner = cachePlanner

	p.Notifier = channels

	p.Observer = simple.Observers{
		// observability: spans and the analytics feed.
		otelExporter,
		callMetrics,
	}

	p.Admitter = simple.Admitters{
		// evals: the test spend admitter, first: a test run's own cap answers before any budget.
		testspend.New(testspend.Options{Store: p.Store, Registry: p.Registry, Pricer: p.Pricer, Clock: p.Clock, Log: log}),

		// budgets: the budget admitter, second.
		bsvc.Admitter(),
	}

	// Resolver wrappers, each wrapping the resolver above it, innermost first. A wrapper calls the
	// resolver it wraps and never registry.ResolveFrom, so every wrapper sees what the ones inside it
	// decided.

	// catalog: family names to models.
	p.Resolver = modelcat.NewFamilyResolver(p.Resolver)

	// ab: the experiment's assignment.
	p.Resolver = assign.Wrap(p.Resolver)

	// prompts: the prompt fill.
	p.Resolver = prompts.NewResolver(p.Resolver, p.Registry)

	// tenancy: privacy, picks and tenant keys.
	p.Resolver = tenancy.New(p.Resolver)

	// batch: the lane.
	p.Resolver = batch.LaneResolver{Next: p.Resolver}

	// adapters: media timeout defaults.
	p.Resolver = media.TimeoutDefaults(p.Resolver)

	// budgets: the budget filter.
	p.Resolver = bsvc.Resolver(p.Resolver)

	// Router wrappers, each wrapping the router above it, innermost first.

	p.Router = sessionpin.New(p.Router, monoClock{})

	// budgets: the pool, the hold and the budget filter, innermost first.
	p.Router = pl.Wrap(p.Router)
	p.Router = hl.Wrap(p.Router)
	p.Router = bsvc.Router(p.Router)

	// route: the rule on a declined field over the whole call, outermost, so it sees every attempt of every run
	// and every vendor a wrapper inside it left out for a reason a retry can change (route.Opened).
	p.Router = route.Rule(p.Router)

	return p, nil
}

// systemClock stamps what bobr writes, such as call rows, in UTC.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

// monoClock is the clock of the gate and the session pin, which only measure how long until something ends.
// It keeps Go's monotonic reading, which UTC() strips: a system clock set back (an NTP step, a VM resumed)
// would otherwise hold a circuit open past its one-hour cap and stop the rpm and tpm buckets refilling, and
// one set forward would end cool-downs early.
type monoClock struct{}

func (monoClock) Now() time.Time { return time.Now() }
