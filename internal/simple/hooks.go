// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The call hooks' no-ops. Each changes nothing a caller sees, except Prompts, which refuses a call
// it cannot fill. A workstream replaces one in wire.go.

// Prompts is no prompt store: it fills nothing, and refuses a call whose settings bind a prompt,
// since sending the request without that prompt would answer a different question.
type Prompts struct{}

var _ core.PromptFiller = Prompts{}

// Fill returns no prompt use, or an error wrapping core.ErrInvalid when r binds a prompt.
func (Prompts) Fill(_ context.Context, r *core.Resolved, _ *core.Request, _ string) (core.PromptUse, error) {
	if p := r.Settings.Prompt; p != nil {
		return core.PromptUse{}, core.Errorf(core.ErrInvalid,
			"operation %s binds prompt %s, and this server has no prompt store", r.Operation, p.Name)
	}
	return core.PromptUse{}, nil
}

// Cache is no response cache: every lookup answers off.
type Cache struct{}

var _ core.ResponseCache = Cache{}

// Lookup answers off.
func (Cache) Lookup(context.Context, core.CacheQuery) core.CacheLookup {
	return core.CacheLookup{Status: core.CacheOff}
}

// Fill stores nothing.
func (Cache) Fill(core.CacheQuery, core.CacheLookup, *core.Response, core.CallRow) {}

// Planner plans nothing.
type Planner struct{}

var _ core.CachePlanner = Planner{}

// Plan changes nothing and returns plan 0 with no done.
func (Planner) Plan(context.Context, core.PlanInput, *core.Request, *core.RouteHints) (int64, func(core.Attempt)) {
	return 0, nil
}

// RateLimiter limits nothing.
type RateLimiter struct{}

var _ core.RateLimiter = RateLimiter{}

// Take lets every call through at once.
func (RateLimiter) Take(context.Context, core.RateLimitInput) core.RateLimitTake {
	return core.RateLimitTake{}
}

// Room says every entry bucket has room.
func (RateLimiter) Room(core.EntryBucket) time.Duration { return 0 }

// TakeTry lets every try through and takes nothing.
func (RateLimiter) TakeTry(core.EntryBucket) (give func(), wait time.Duration) { return func() {}, 0 }

// Admitters asks each admitter in order, all or nothing. The first refusal wins: the admitters
// before it are settled with 0 and the ones after it are not asked. The attempt carries the first
// budget mark any of them set. The returned Settle calls each admitter's Settle once with the
// cost. An empty chain admits everything.
type Admitters []core.Admitter

var _ core.Admitter = Admitters{}

// Admit asks each admitter in order.
func (as Admitters) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	var out core.Admission
	var settles []func(costUSD float64)
	for _, a := range as {
		adm := a.Admit(ctx, in)
		if out.Budget == nil {
			out.Budget = adm.Budget
		}
		if adm.Refused != nil {
			if adm.Settle != nil { // an admitter that refuses holds nothing, but its Settle is still called once
				adm.Settle(0)
			}
			for _, s := range settles {
				s(0)
			}
			out.Refused = adm.Refused
			return out
		}
		if adm.Settle != nil {
			settles = append(settles, adm.Settle)
		}
	}
	if len(settles) > 0 {
		out.Settle = func(costUSD float64) {
			for _, s := range settles {
				s(costUSD)
			}
		}
	}
	return out
}

// Observer hears nothing.
type Observer struct{}

var _ core.CallObserver = Observer{}

// CallEnded does nothing.
func (Observer) CallEnded(core.CallEnd) {}
