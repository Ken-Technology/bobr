// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// admitter records each attempt's money in flight on the enforced budgets it adds to, until its ledger
// row is counted. It refuses nothing yet: holds and leases for hard budgets come later.
type admitter struct{ s *Service }

func newAdmitter(s *Service) *admitter { return &admitter{s: s} }

// Admit records the attempt's expected cost on every bucket of every enforced budget it adds to, and
// answers a Settle that replaces it with the priced cost. A panic is logged and answers the zero
// Admission: budget code never fails a call by itself.
func (a *admitter) Admit(ctx context.Context, in core.AdmitInput) (adm core.Admission) {
	s := a.s
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("budget: admit panicked; the attempt goes ahead", "call_id", in.CallID, "panic", fmt.Sprint(p))
			adm = core.Admission{}
		}
	}()
	if s.store == nil || s.reg == nil || in.Resolved == nil {
		return core.Admission{}
	}
	snap, err := s.reg.Snapshot(in.Project)
	if err != nil || !hasEnforced(snap) {
		return core.Admission{}
	}
	now := s.clock.Now()
	r := in.Resolved
	scope := core.CallScope{Project: in.Project, Group: r.Group, Operation: r.Operation, Variant: r.Variant, Model: r.ModelName, Tenant: in.Tenant}
	payer, _ := core.PayerOf(in.Target.Route)
	hashes := s.hashesOf(snap)
	var parts []flightPart
	for name, spec := range snap.Budgets {
		if !enforced(spec) || !spec.MatchesCall(scope, in.Target.Vendor, payer) {
			continue
		}
		start, end := spec.WindowAt(now)
		bucket, ok := spec.BucketOf(scope, in.Target.Vendor)
		if !ok {
			s.fire(core.BudgetAlert{Project: in.Project, Budget: name, DefHash: hashes[name], WindowStart: start,
				Kind: core.BudgetAlertUnbucketed, Limit: spec.Limit, Metric: spec.Metric, Mode: spec.Mode}, end)
			continue
		}
		parts = append(parts, flightPart{key: bucketKey{budget: name, hash: hashes[name], bucket: bucket, window: start},
			metric: spec.Metric, amount: s.est.Hold(in, spec.Metric)})
	}
	if len(parts) == 0 {
		return core.Admission{}
	}
	f := &flight{until: now.Add(holdFor(in.HoldFor)), parts: parts}
	s.exp.add(in.Project, flightKey{callID: in.CallID, vendor: in.Target.Vendor}, f)
	return core.Admission{Settle: func(costUSD float64) {
		defer func() {
			if p := recover(); p != nil {
				s.log.Error("budget: settle panicked", "call_id", in.CallID, "panic", fmt.Sprint(p))
			}
		}()
		s.exp.settle(f, costUSD)
		s.est.Observe(core.TryCost{Project: in.Project, Operation: r.Operation, Model: r.ModelName, Vendor: in.Target.Vendor,
			CostUSD: costUSD, Tokens: -1, StartedAt: now})
	}}
}

// Admitter is the service's admitter, for the admitter chain in wire.go.
func (s *Service) Admitter() core.Admitter { return s.adm }

// enforced reports whether a budget acts on calls: mode enforce, or unset.
func enforced(spec core.BudgetSpec) bool { return spec.Mode != core.BudgetObserve }

// hasEnforced reports whether the snapshot holds a budget that acts on calls.
func hasEnforced(snap *core.Snapshot) bool {
	if snap == nil {
		return false
	}
	for _, spec := range snap.Budgets {
		if enforced(spec) {
			return true
		}
	}
	return false
}
