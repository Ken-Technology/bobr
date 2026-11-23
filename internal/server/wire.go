// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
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
	// The call path, one line per part: Resolver, Gate, Router, Thinking, Pricer, Ledger, Capturer, Adapters.
	return p, nil
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }
