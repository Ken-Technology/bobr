// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package pool spreads a tier marked as a pool over its vendors by the concurrency limits it
// learns. Until the budgets workstream builds it, it passes everything through and starts nothing.
package pool

import (
	"context"
	"log/slog"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Options is what New builds a Pool from.
type Options struct {
	Store core.Store
	Box   core.SecretBox // the secrets box (api.Parts.Box), to tell vendor keys apart without keeping them
	Clock core.Clock
	Log   *slog.Logger
	Node  string
}

// Pool is the pool router of one process.
type Pool struct{ o Options }

// New returns a Pool. It starts nothing.
func New(o Options) *Pool { return &Pool{o: o} }

// Wrap wraps inner with the pool: it returns inner until the budgets workstream builds it.
func (p *Pool) Wrap(inner core.Router) core.Router { return inner }

// Close saves what the pool learned and leaves. It does nothing yet.
func (p *Pool) Close(ctx context.Context) {}

// Jobs returns the pool's background loops: none yet.
func (p *Pool) Jobs() []api.Job { return nil }
