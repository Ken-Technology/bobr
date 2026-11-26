// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// capJob is a job with the cap maxUSD and the cost so far costUSD.
func capJob(maxUSD, costUSD float64) core.BatchJob {
	return core.BatchJob{ID: "job-1", Spec: core.BatchJobSpec{Operation: "support.reply", MaxCostUSD: maxUSD}, CostUSD: costUSD}
}

// budgetMessage is err's message when err is a *core.VendorError of kind budget; ok is false otherwise.
func budgetMessage(err error) (msg string, ok bool) {
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBudget {
		return "", false
	}
	return ve.Message, true
}

// A start is refused only when the job has a cap and the plan's estimate is over it by more than the slack; the
// refusal is a money refusal that names the estimate and the cap.
func TestCapperStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cap, est float64
		want     string // "" means the start is allowed
	}{
		{"no cap, no estimate", 0, 0, ""},
		{"no cap, any estimate", 0, 1e6, ""},
		{"at the cap", 1, 1, ""},
		{"within the slack", 1, 1 + 1e-10, ""},
		{"under the cap", 1, 0.5, ""},
		{"over the cap", 1, 1.000001, "job job-1 is planned at 1.000001 USD, over its max_cost_usd of 1 USD"},
		{"a tiny cap", 0.000001, 0.0042, "job job-1 is planned at 0.0042 USD, over its max_cost_usd of 0.000001 USD"},
	} {
		err := capper{}.Start(capJob(tc.cap, 0), tc.est)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v, want the start allowed", tc.name, err)
			}
			continue
		}
		if msg, ok := budgetMessage(err); !ok || msg != tc.want {
			t.Errorf("%s: %#v, want a budget refusal %q", tc.name, err, tc.want)
		}
	}
}

// An escalation is allowed while the cost so far plus the move stays within the cap; one past it, or of a job
// with no cap, is refused with kind budget.
func TestCapperEscalate(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cap, cost, add float64
		want           string // "" means allowed; else a part of the refusal's message
	}{
		{"up to the cap", 1, 0.6, 0.4, ""},
		{"past the cap", 1, 0.6, 0.41, "the move would take job job-1 to 1.01"},
		{"at the cap, adding nothing", 1, 1, 0, ""},
		{"no cap", 0, 0, 0, "job job-1 has no max_cost_usd: escalation needs one"},
		{"a NaN move", 1, 0.6, math.NaN(), "the move would take job job-1 to NaN"},
	} {
		err := capper{}.Escalate(capJob(tc.cap, tc.cost), tc.add)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v, want the move allowed", tc.name, err)
			}
			continue
		}
		msg, ok := budgetMessage(err)
		if !ok || !strings.Contains(msg, tc.want) || !strings.Contains(msg, "max_cost_usd") {
			t.Errorf("%s: %#v, want a budget refusal naming max_cost_usd and holding %q", tc.name, err, tc.want)
		}
	}
	// The whole message past the cap: the total, then the cap.
	err := capper{}.Escalate(capJob(2, 1.5), 1)
	if msg, _ := budgetMessage(err); msg != "the move would take job job-1 to 2.5 USD, over its max_cost_usd of 2 USD" {
		t.Errorf("past the cap: %q", msg)
	}
}

// The steps the scheduler is built with hold the capper, not the default that allows everything.
func TestCapperRegistered(t *testing.T) {
	s := buildSteps(Deps{})
	if _, ok := s.Capper.(capper); !ok {
		t.Fatalf("the scheduler's Capper is %T, want capper", s.Capper)
	}
	if _, ok := defaultSteps().Capper.(noCap); !ok {
		t.Fatalf("the default Capper is %T, want noCap", defaultSteps().Capper)
	}
}
