// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"slices"
	"time"
)

// budgets: the models a budget does not count until a date, such as a model a vendor gives free during a
// trial. A call on such a model is admitted by the budget without counting: it adds nothing to the
// budget's spend and the budget does not act on it. Every other budget counts and acts on it as usual.

// MaxBudgetExemptions caps the entries of one budget; MaxExemptModels the models of one entry.
const MaxBudgetExemptions, MaxExemptModels = 20, 50

// ExemptAt reports whether a call on model at time at is exempt from s: some entry lists model (read as
// its current name, when it is one of the budget's former names) and at is before its Until.
func (s BudgetSpec) ExemptAt(model string, at time.Time) bool {
	if c, ok := s.FormerNames["model"][model]; ok {
		model = c
	}
	for _, e := range s.Exempt {
		if at.Before(e.until()) && slices.Contains(e.Models, model) {
			return true
		}
	}
	return false
}

// until is the entry's end as Postgres keeps it, to the microsecond: a row's start is stored to the
// microsecond too, so the Go rule and the SQL clause (started_at < until) agree on every row.
func (e BudgetExemption) until() time.Time { return e.Until.UTC().Truncate(time.Microsecond) }

// validateExempt adds the exempt problems; validate calls it.
func (s BudgetSpec) validateExempt(p *problems) {
	if n := len(s.Exempt); n > MaxBudgetExemptions {
		p.add("exempt", "may hold at most %d entries, got %d", MaxBudgetExemptions, n)
	}
	for i, e := range s.Exempt {
		field := fmt.Sprintf("exempt[%d]", i)
		if n := len(e.Models); n < 1 || n > MaxExemptModels {
			p.add(field+".models", "must name 1 to %d models, got %d", MaxExemptModels, n)
		}
		for j, m := range e.Models {
			switch {
			case !ValidName(m):
				p.add(field+".models", "%q is not a model name", m)
			case slices.Contains(e.Models[:j], m):
				p.add(field+".models", "names %s twice", m)
			}
		}
		if e.Until.IsZero() {
			p.add(field+".until", "is required")
		}
	}
}

// sameExemption reports whether a and b list the same models, in any order, until the same time.
func sameExemption(a, b BudgetExemption) bool {
	return a.until().Equal(b.until()) &&
		slices.Equal(slices.Sorted(slices.Values(a.Models)), slices.Sorted(slices.Values(b.Models)))
}

// HoldsExemption reports whether s has an entry equal to e: the same models in any order, the same until.
func (s BudgetSpec) HoldsExemption(e BudgetExemption) bool {
	return slices.ContainsFunc(s.Exempt, func(x BudgetExemption) bool { return sameExemption(x, e) })
}
