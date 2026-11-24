// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/ledger"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/pricing"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/sessionpin"
	"github.com/Ken-Technology/bobr/internal/signin"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/thinking"
	"github.com/Ken-Technology/bobr/web"
)

// Wire builds every part of bobr. It is the only place that constructs a part:
// a task that replaces a part changes that part's one line here.
func Wire(cfg config.Config, st core.Store, log *slog.Logger, version string) (api.Parts, error) {
	box, err := secretbox.New(cfg.MasterKey, secretbox.PurposeSecrets)
	if err != nil {
		return api.Parts{}, err
	}
	st = changehook.Wrap(st, box, outbound.NewClient(cfg.OutboundPrivate == "deny"), log)
	p := api.Parts{Store: st, Box: box, Clock: systemClock{}, Log: log, Version: version, BootstrapToken: cfg.BootstrapToken, SignIn: "key"}
	if cfg.OIDCIssuer != "" {
		p.OIDC, err = signin.New(signin.Config{Issuer: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID, ClientSecret: cfg.OIDCClientSecret,
			PublicURL: cfg.PublicURL, AllowedDomains: cfg.AllowedDomains, MasterKey: cfg.MasterKey, Clock: p.Clock})
		if err != nil {
			return api.Parts{}, err
		}
		p.SignIn = "oidc"
	}
	// A blank line parts the lines below, so two tasks that each change one part merge cleanly.

	p.BodyBudget = cfg.BodyBudget

	p.Registry = registry.New(st, 2*time.Second, log)

	p.Resolver = registry.NewResolver(st, p.Registry, log)

	p.Gate = gate.New(monoClock{}, log, gate.Options{})

	p.Router = route.New(p.Gate)

	p.Thinking = thinking.Ladder{}

	p.Pricer = pricing.Pricer{}

	p.Ledger = ledger.New(st, log, ledger.Options{SpillPath: cfg.LedgerSpill})

	capBox, err := secretbox.New(cfg.MasterKey, capture.BoxPurpose)
	if err != nil {
		return api.Parts{}, err
	}
	p.Capturer = capture.New(st, capBox, p.Registry, p.Clock, log, capture.Options{})

	p.Prompts = simple.Prompts{}

	p.Cache = simple.Cache{}

	p.Planner = simple.Planner{}

	p.Admitter = simple.Admitters{}

	p.Observer = simple.Observer{}

	p.Router = sessionpin.New(p.Router, monoClock{})

	// The one HTTP client for the vendor adapters. The change webhook has its own (above), so a slow receiver never holds the adapters' connections.
	client := outbound.NewClient(cfg.OutboundPrivate == "deny")

	p.Adapters = map[string]core.Adapter{

		"openai": sessionpin.CacheKeys(openai.New(client)),

		"anthropic": sessionpin.CacheKeys(anthropic.New(client)),
	}

	p.StreamIdleTimeout = cfg.StreamIdleTimeout

	p.Web = web.Handler()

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
