// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package hold

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

type fakeRouter struct{ core.Router }

func TestPassThrough(t *testing.T) {
	h := New(Options{Node: "n1", Fire: func(core.BudgetAlert) { t.Error("a hold fired an alert") }})
	inner := &fakeRouter{}
	if got := h.Wrap(inner); got != inner {
		t.Errorf("Wrap(inner) = %v, want inner", got)
	}
	if jobs := h.Jobs(); len(jobs) != 0 {
		t.Errorf("Jobs() = %v, want none", jobs)
	}
	h.Close(context.Background())
}
