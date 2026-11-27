// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestTestSpendStopOnlyOwnRunCap: the stop rule stops a run on a blocked mark of its own run cap, and ignores the
// run cap of another tag, a mark that did not block and a budget that is not a test cap.
func TestTestSpendStopOnlyOwnRunCap(t *testing.T) {
	x := &Exec{Run: &core.EvalRun{ID: "r1"}}
	others := []core.BudgetMark{
		{Action: core.BudgetBlocked, Budget: core.TestRunBudgetPrefix + "r2"}, // another tag's run cap
		{Action: core.BudgetOver, Budget: core.TestRunBudgetPrefix + "r1"},    // its own, but not blocked
		{Action: core.BudgetBlocked, Budget: "support-monthly"},               // a budget of the project
	}
	for _, m := range others {
		if got := testSpendStop(x, &Outcome{Budgets: []core.BudgetMark{m}}); got != nil {
			t.Errorf("mark %+v: the rule answered %+v, want none", m, got)
		}
	}
	own := core.BudgetMark{Action: core.BudgetBlocked, Budget: core.TestRunBudgetPrefix + "r1"}
	got := testSpendStop(x, &Outcome{Budgets: append(others, own)})
	if got == nil || got.Status != core.RunStopped || got.Reason != core.StopBudget || got.ResumeAt != nil {
		t.Errorf("with its own run cap's mark after the others: %+v, want stopped by budget", got)
	}
}
