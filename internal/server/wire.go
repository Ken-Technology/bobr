// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// Wire builds every part of bobr. It is the only place that constructs a part:
// a task that replaces a part changes that part's one line here.
func Wire(cfg config.Config, st core.Store, log *slog.Logger, version string) (api.Parts, error) {
	box, err := secretbox.New(cfg.MasterKey, secretbox.PurposeSecrets)
	if err != nil {
		return api.Parts{}, err
	}
	p := api.Parts{Store: st, Box: box, Clock: systemClock{}, Log: log, Version: version, BootstrapToken: cfg.BootstrapToken, SignIn: "key"}
	if cfg.OIDCIssuer != "" {
		p.SignIn = "oidc"
	}
	p.Registry = registry.New(st, 2*time.Second, log)
	p.Resolver = simple.Resolver{}
	p.Gate = simple.Gate{}
	p.Router = simple.Router{Gate: p.Gate}
	p.Thinking = simple.Thinking{}
	p.Pricer = simple.Pricer{}
	p.Ledger = simple.NewLedger(st, log)
	p.Capturer = simple.Capturer{}
	p.Adapters = map[string]core.Adapter{
		"openai": openai.New(vendorHTTPClient()),
	}
	return p, nil
}

// vendorHTTPClient is the one HTTP client the adapters share. It has no overall timeout: each call's context holds its deadline.
func vendorHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 64
	return &http.Client{Transport: t}
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }
