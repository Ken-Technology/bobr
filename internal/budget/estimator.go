// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The hold estimate: what one try is expected to cost before it is sent, from what similar tries
// really cost, else from the price table.

func init() {
	// Every process seeds its own samples from the ledger, at start and once a day.
	register("estimator", 24*time.Hour, true, func(ctx context.Context, s *Service, a *api.API) error {
		costs, err := s.store.RecentTryCosts(ctx, s.clock.Now().Add(-7*24*time.Hour), sampleSize)
		if err != nil {
			return err
		}
		s.est.Seed(costs)
		return nil
	})
}

// defaultMaxOut is the output tokens a hold assumes when neither the call, the route entry nor the
// model sets a maximum.
const defaultMaxOut = 4096

// Estimator says how much to hold for one try before it is sent.
type Estimator interface {
	Hold(in core.AdmitInput, metric core.BudgetMetric) float64
	Observe(c core.TryCost)    // one settled try; Tokens -1 when not known
	Seed(costs []core.TryCost) // replaces the samples with the ledger's recent tries
}

// sampler is NewEstimator's Estimator: the last tries' dollars and tokens, per key.
type sampler struct {
	mu     sync.RWMutex
	usd    *samples
	tokens *samples
}

// NewEstimator holds the p95 of what similar tries cost, and the price table's worst case
// while fewer than 5 are known.
func NewEstimator() Estimator { return &sampler{usd: newSamples(), tokens: newSamples()} }

// Hold answers 1 for calls. For usd and tokens it answers the p95 of the last tries at (project,
// operation, model, vendor), else (project, model, vendor), else (project, model), the first that
// holds 5 tries or more; else the price table's worst case. With no resolved config it answers 0.
func (e *sampler) Hold(in core.AdmitInput, metric core.BudgetMetric) float64 {
	if metric == core.BudgetCalls {
		return 1
	}
	if in.Resolved == nil {
		return 0
	}
	project, op, model, vendor := in.Project, in.Resolved.Operation, in.Resolved.ModelName, in.Target.Vendor
	e.mu.RLock()
	set := e.usd
	if metric == core.BudgetTokens {
		set = e.tokens
	}
	v, ok := set.p95(project, op, model, vendor)
	e.mu.RUnlock()
	switch {
	case ok:
		return v
	case metric == core.BudgetTokens:
		return worstTokens(in)
	}
	return worstUSD(in)
}

// Observe adds one settled try: its dollars always, its tokens when known.
func (e *sampler) Observe(c core.TryCost) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.usd.add(c.Project, c.Operation, c.Model, c.Vendor, c.CostUSD)
	if c.Tokens >= 0 {
		e.tokens.add(c.Project, c.Operation, c.Model, c.Vendor, float64(c.Tokens))
	}
}

// Seed replaces every sample with costs, oldest first, so each ring ends with the newest.
func (e *sampler) Seed(costs []core.TryCost) {
	usd, tokens := newSamples(), newSamples()
	for _, c := range costs {
		usd.add(c.Project, c.Operation, c.Model, c.Vendor, c.CostUSD)
		if c.Tokens >= 0 {
			tokens.add(c.Project, c.Operation, c.Model, c.Vendor, float64(c.Tokens))
		}
	}
	e.mu.Lock()
	e.usd, e.tokens = usd, tokens
	e.mu.Unlock()
}

// maxOut is the most output tokens the try may use: the call's max tokens, else the route entry's
// max_output_tokens, else the model's, else 4,096.
func maxOut(in core.AdmitInput) int {
	switch {
	case in.MaxTokens > 0:
		return in.MaxTokens
	case in.Target.Route.Capabilities != nil && in.Target.Route.Capabilities.MaxOutputTokens > 0:
		return in.Target.Route.Capabilities.MaxOutputTokens
	case in.Resolved.Model.Capabilities.MaxOutputTokens > 0:
		return in.Resolved.Model.Capabilities.MaxOutputTokens
	}
	return defaultMaxOut
}

// worstUSD is the price table's worst case: the input tokens at the input price plus maxOut at the
// output price, with the route entry's price over the model's. A price with no token prices and a
// unit price holds one unit.
func worstUSD(in core.AdmitInput) float64 {
	p := in.Resolved.Model.Price
	if in.Target.Route.Price != nil {
		p = *in.Target.Route.Price
	}
	if p.Input == 0 && p.Output == 0 && p.PerUnit > 0 {
		return p.PerUnit
	}
	return (float64(in.InputTokens)*p.Input + float64(maxOut(in))*p.Output) / 1e6
}

// worstTokens is the input tokens plus maxOut.
func worstTokens(in core.AdmitInput) float64 { return float64(in.InputTokens + maxOut(in)) }
