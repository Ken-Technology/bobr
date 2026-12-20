// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The switch: when the budgets leave a call no vendor, so it would go over a soft budget or be blocked
// by a hard one, the resolver wrapper runs it on a cheaper model instead: the model the spent budgets'
// switch_to names, else the operation's budget_model. The budgets switched for still count the call,
// and never act on it. Every other budget acts on the cheaper model's route as usual.

// testSwitchHook, when set, is called at the start of the switch step. Tests set it to make the step panic.
var testSwitchHook func()

// switchFor decides the switch for one resolved call: the model to run on and the budgets that
// switched it, or ok false.
//
// It plans the call's route as the router wrapper does, for the call's tenant. Only a plan marked over
// or blocked switches, and only when its cover (the spent budgets that match every entry of the route)
// is not empty, every budget in it gives the same model (its switch_to, else the operation's
// budget_model), the model it runs (a family's current model) is not the call's own, and the quality
// floor cache clears that model. A call that asked for its settings (in.Override set), or that a
// resolver already switched, never switches.
func (s *Service) switchFor(snap *core.Snapshot, res *core.Resolved, in core.ResolveInput, now time.Time) (model string, budgets []string, ok bool) {
	if in.Override != nil || res.BudgetSwitch != nil || !hasEnforced(snap) {
		return "", nil, false
	}
	plan, err := s.planRoute(snap, res, in.Tenant, in.Caller, now)
	if err != nil || plan.Mark == nil || (plan.Mark.Action != core.BudgetOver && plan.Mark.Action != core.BudgetBlocked) || len(plan.Cover) == 0 {
		return "", nil, false
	}
	opModel := ""
	if op, known := snap.Operations[res.Operation]; known && res.Operation != "" {
		opModel = op.BudgetModel
	}
	for _, name := range plan.Cover {
		m := snap.Budgets[name].SwitchTo
		if m == "" {
			m = opModel
		}
		if m == "" || (model != "" && m != model) {
			return "", nil, false
		}
		model = m
	}
	if runs := runsOn(snap, model); runs == res.ModelName || !s.floorClears(snap.Project, res.Operation, runs) {
		return "", nil, false
	}
	return model, slices.Clone(plan.Cover), true
}

// runsOn answers the model a switch model runs: the current model of the family it names, else itself.
// A model of the same name wins over a family, as in the family resolver.
func runsOn(snap *core.Snapshot, name string) string {
	if _, isModel := snap.Models[name]; isModel {
		return name
	}
	if fam, isFamily := snap.Families[name]; isFamily && fam.Current != "" {
		return fam.Current
	}
	return name
}

// switchCall is the switch step of the resolver wrapper, after its no_direct_fallback step: first is
// that step's answer. When switchFor answers a model, it resolves the call again through inner on that
// model, with the call's variant, and answers a copy of that answer with BudgetSwitch set and
// no_direct_fallback by the same rule. Otherwise, after an error from the second resolve (logged at
// Warn once a minute per registered operation), after a panic (logged at Warn), when the second
// answer runs the call's own model, and when another budget blocks the second answer's route, it
// answers first.
func (r *resolver) switchCall(ctx context.Context, snap *core.Snapshot, in core.ResolveInput, first *core.Resolved) (out *core.Resolved) {
	s := r.s
	defer func() {
		if p := recover(); p != nil {
			s.log.Warn("budget: the budget switch panicked; the call keeps its model",
				"project", snap.Project, "operation", first.Operation, "panic", fmt.Sprint(p))
			out = first
		}
	}()
	if testSwitchHook != nil {
		testSwitchHook()
	}
	now := s.clock.Now()
	model, budgets, ok := s.switchFor(snap, first, in, now)
	if !ok {
		return first
	}
	again := in
	again.Override = &core.Settings{Model: model}
	// A variant exists only on a registered operation, and a named variant does not go with fallback.
	if _, known := snap.Operations[in.Operation]; known && in.Operation != "" {
		again.Variant, again.Fallback = first.Variant, false
	}
	res, err := r.inner.Resolve(registry.WithoutRegistering(ctx), snap, again)
	if err != nil || res == nil {
		// One log key per registered operation, and one for all the rest: a caller names those, so
		// they must not grow the key map.
		key := "switch " + snap.Project + " "
		if _, known := snap.Operations[first.Operation]; known {
			key += first.Operation
		}
		if s.logs.ok(key, now) {
			s.log.Warn(fmt.Sprintf("budget switch for %s to %s failed: %s", first.Operation, model, resolveErrClass(err)),
				"project", snap.Project, "operation", first.Operation, "model", model)
		}
		return first
	}
	// The switch model resolved to the call's own model (a family on it, say): switching would only
	// leave the budgets switched for out, and so lift a hard budget's cap.
	if res.ModelName == first.ModelName {
		return first
	}
	cp := *res
	cp.BudgetSwitch = &core.BudgetSwitch{From: first.ModelName, To: res.ModelName, Budgets: budgets}
	cp.NoDirectFallback = res.NoDirectFallback || hardBudgetCanMatch(snap, &cp)
	// A switch never turns a call into a block: when another budget blocks the cheaper model's route,
	// the call keeps its model, and goes over a soft budget or is blocked by a hard one as before.
	if after, err := s.planRoute(snap, &cp, in.Tenant, in.Caller, now); err != nil || after.Block != nil {
		return first
	}
	return &cp
}

// resolveErrClass names a resolve error's kind for a log line, never its text: the vendor error kind,
// else the core error it wraps.
func resolveErrClass(err error) string {
	if err == nil {
		return "no answer"
	}
	var ve *core.VendorError
	if errors.As(err, &ve) {
		return string(ve.Kind)
	}
	for _, kind := range []error{core.ErrInvalid, core.ErrNotFound, core.ErrUnreadable, core.ErrForbidden, core.ErrConflict} {
		if errors.Is(err, kind) {
			return kind.Error()
		}
	}
	return "error"
}
