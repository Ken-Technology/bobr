// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import "github.com/Ken-Technology/bobr/internal/core"

// Estimator says how much to hold for one try before it is sent.
type Estimator interface {
	Hold(in core.AdmitInput, metric core.BudgetMetric) float64
	Observe(c core.TryCost)    // one settled try; Tokens -1 when not known
	Seed(costs []core.TryCost) // replaces the samples with the ledger's recent tries
}

// NewEstimator answers 1 for calls and 0 for usd and tokens, and keeps nothing.
func NewEstimator() Estimator { return flatEstimator{} }

// flatEstimator is NewEstimator's Estimator.
type flatEstimator struct{}

func (flatEstimator) Hold(in core.AdmitInput, metric core.BudgetMetric) float64 {
	if metric == core.BudgetCalls {
		return 1
	}
	return 0
}

func (flatEstimator) Observe(c core.TryCost) {}

func (flatEstimator) Seed(costs []core.TryCost) {}
