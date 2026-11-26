// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Resolver wraps inner with the budgets' resolver step: a config that an enforced hard budget can
// match gets no_direct_fallback, so an SDK never calls a vendor directly for it while the gateway is
// down, and an outage cannot bypass a hard budget; and a call that the budgets leave no vendor runs on
// the cheaper model a spent budget or its operation names (switch.go). With no store it returns inner.
func (s *Service) Resolver(inner core.Resolver) core.Resolver {
	if s.store == nil {
		return inner
	}
	return &resolver{s: s, inner: inner}
}

// resolver is the budgets' step around the resolver. It calls the resolver it wraps and nothing else,
// so it sees what every wrapper inside it decided.
type resolver struct {
	s     *Service
	inner core.Resolver
}

// Unwrap is the resolver it wraps.
func (r *resolver) Unwrap() core.Resolver { return r.inner }

// testResolverHook, when set, is called by the wrapper's own step before it reads the budgets. Tests set
// it to make the step panic.
var testResolverHook func()

// Resolve calls inner once. An error or a nil answer comes back as it is. Otherwise the first answer is
// the inner one when it already has no_direct_fallback, else a copy with no_direct_fallback set when an
// enforced hard budget can match it, or the inner answer itself. Then the switch step (switch.go) may
// resolve the call again on a cheaper model and answer that instead. A panic in either step is logged
// at Warn and answers what the steps before it built: the budgets never fail a resolve.
func (r *resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := r.inner.Resolve(ctx, snap, in)
	if err != nil || res == nil {
		return res, err
	}
	if !res.NoDirectFallback {
		res = r.s.noDirectFallback(snap, res)
	}
	return r.switchCall(ctx, snap, in, res), nil
}

// noDirectFallback answers res, or a copy of it with NoDirectFallback set when an enforced hard budget
// can match it. It never changes res.
func (s *Service) noDirectFallback(snap *core.Snapshot, res *core.Resolved) (out *core.Resolved) {
	defer func() {
		if p := recover(); p != nil {
			s.log.Warn("budget: the resolver wrapper panicked; the config is answered unchanged",
				"project", snap.Project, "operation", res.Operation, "panic", fmt.Sprint(p))
			out = res
		}
	}()
	if testResolverHook != nil {
		testResolverHook()
	}
	if !hardBudgetCanMatch(snap, res) {
		return res
	}
	cp := *res
	cp.NoDirectFallback = true
	return &cp
}
