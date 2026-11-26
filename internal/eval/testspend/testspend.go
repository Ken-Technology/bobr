// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package testspend is the test spend admitter: it caps what calls with a run tag spend, per tag and
// per UTC day. It imports neither internal/api nor internal/eval.
package testspend

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// StaleAfter is how long a run counter's reservation may sit untouched before ClearStale drops it.
const StaleAfter = 15 * time.Minute

// defaultOutputTokens is the output an attempt with no max tokens is estimated at.
const defaultOutputTokens = 4096

// settleWait bounds a Settle, which runs after the call's own context may be done.
const settleWait = 5 * time.Second

// Caps answers the project's run cap, daily cap and playground daily cap, each its default (5, 50
// and 5) when t is nil or the value is 0.
func Caps(t *core.TestSettings) (runCapUSD, dailyCapUSD, playgroundCapUSD float64) {
	return t.RunCapOrDefault(), t.DailyCapOrDefault(), t.PlaygroundDailyCapOrDefault()
}

// NextMidnight answers the next UTC midnight strictly after now.
func NextMidnight(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

// Options builds the admitter. Registry gives the project's tests settings.
type Options struct {
	Store    core.Store
	Registry *registry.Memory
	Pricer   core.Pricer
	Clock    core.Clock
	Log      *slog.Logger
}

// Admitter is the first admitter of the chain: every attempt with a run tag is a test call, and it
// reserves its estimated cost on the tag's counter and the project's day, under their caps, before
// the attempt is sent.
type Admitter struct {
	o        Options
	payer    func(core.RouteVendor) (payer, keyID string)     // core.PayerOf; a test replaces it
	settings func(project string) (*core.TestSettings, error) // the registry snapshot's tests; a test replaces it
}

var _ core.Admitter = (*Admitter)(nil)

// New builds the admitter on o.
func New(o Options) *Admitter {
	a := &Admitter{o: o, payer: core.PayerOf}
	a.settings = a.registrySettings
	return a
}

// registrySettings answers the project's tests settings from its registry snapshot.
func (a *Admitter) registrySettings(project string) (*core.TestSettings, error) {
	snap, err := a.o.Registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	return snap.Settings.Tests, nil
}

func (a *Admitter) log() *slog.Logger {
	if a.o.Log != nil {
		return a.o.Log
	}
	return slog.Default()
}

// Admit passes an attempt with no run tag, and one a tenant pays for, untouched. Any other attempt
// reserves its estimate on the tag's counter, the day's and, for a playground tag, the playground's
// daily counter: a cap that refuses answers kind budget with a blocked mark named for it; an admitted
// attempt answers no mark and a Settle that moves the reservation to the priced cost. A store that
// cannot be read answers kind limited, retried after a second.
func (a *Admitter) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	if in.Run == "" {
		return core.Admission{}
	}
	if payer, _ := a.payer(in.Target.Route); payer == core.PayerTenant {
		return core.Admission{} // a tenant's own vendor key counts toward no test cap
	}
	tests, err := a.settings(in.Project)
	if err != nil {
		return a.unreachable(in.Run, err)
	}
	runCap, dailyCap, playgroundCap := Caps(tests)
	est := a.estimate(in)
	now := a.o.Clock.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	refusedBy, err := a.o.Store.Reserve(ctx, in.Project, in.Run, day, est, runCap, dailyCap, playgroundCap)
	if err != nil {
		return a.unreachable(in.Run, err)
	}
	if refusedBy != "" {
		return refusal(refusedBy, now)
	}
	project, run := in.Project, in.Run
	return core.Admission{Settle: func(costUSD float64) {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWait)
		defer cancel()
		if err := a.o.Store.Settle(sctx, project, run, day, est, costUSD); err != nil {
			a.log().Warn("testspend: a reservation could not be settled", "run", run, "err", err)
		}
	}}
}

// estimate is the attempt's priced input with its max tokens of output (4,096 when it has none), 0
// with no resolved model or a price that is not a finite amount of 0 or more.
func (a *Admitter) estimate(in core.AdmitInput) float64 {
	if in.Resolved == nil {
		return 0
	}
	out := in.MaxTokens
	if out <= 0 {
		out = defaultOutputTokens
	}
	est, _ := a.o.Pricer.Cost(in.Resolved.Model, in.Target.Route, core.Usage{InputTokens: int64(in.InputTokens), OutputTokens: int64(out)})
	if !(est >= 0) || math.IsInf(est, 0) {
		return 0
	}
	return est
}

// refusal is the answer for a cap that refused: kind budget and a blocked mark named for the cap. A
// daily cap resets at the next UTC midnight; a run cap never does.
func refusal(name string, now time.Time) core.Admission {
	ve := &core.VendorError{Kind: core.ErrBudget, Message: "test spend cap " + name + " reached"}
	mark := &core.BudgetMark{Action: core.BudgetBlocked, Budget: name}
	if name == core.TestDailyBudget || name == core.TestPlaygroundBudget {
		reset := NextMidnight(now)
		ve.RetryAfter, mark.ResetsAt = reset.Sub(now), &reset
	}
	return core.Admission{Refused: ve, Budget: mark}
}

// unreachable is the answer when the caps or the reservation cannot be read: kind limited, retried
// after a second, no mark. The log line names the run tag and the error, never request text.
func (a *Admitter) unreachable(run string, err error) core.Admission {
	a.log().Warn("testspend: the test spend store cannot be reached", "run", run, "err", err)
	return core.Admission{Refused: &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second,
		Message: "the test spend store cannot be reached"}}
}
