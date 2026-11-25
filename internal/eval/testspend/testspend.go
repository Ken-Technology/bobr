// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package testspend is the test spend admitter: it caps what calls with a run tag spend, per tag and
// per UTC day. It imports neither internal/api nor internal/eval.
package testspend

import (
	"context"
	"log/slog"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Options builds the admitter. Registry gives the project's tests settings.
type Options struct {
	Store    core.Store
	Registry *registry.Memory
	Pricer   core.Pricer
	Clock    core.Clock
	Log      *slog.Logger
}

// Admitter is the first admitter of the chain. Until evals task 08 it admits every attempt.
type Admitter struct{ o Options }

var _ core.Admitter = (*Admitter)(nil)

// New builds the admitter on o.
func New(o Options) *Admitter { return &Admitter{o: o} }

// Admit admits every attempt and sets no budget mark. Built by evals task 08.
func (a *Admitter) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	return core.Admission{}
}
