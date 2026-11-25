// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The outcome metrics compare arms on the business results apps report (spec section 8):
//
//   - outcome:<name> is the share of units that had the outcome inside their window: 1 or 0 per unit, over 1.
//   - outcome_value:<name> is the outcome's values per unit: their sum inside the window, over 1. A unit with
//     no outcome counts 0.
//
// A unit's window is [its first call in the phase, that call + outcome_window_seconds). Both metrics are unit
// metrics: each answers every unit of the phase with whether its window has passed, and the report counts the
// matured ones only, so an arm ramped later is not compared on fewer days of outcomes. Higher is better.
func init() {
	Default.RegisterFamily(outcomePrefix, func(name string) ab.Metric {
		return outcomeMetric{name: outcomePrefix + name, outcome: name}
	})
	Default.RegisterFamily(outcomeValuePrefix, func(name string) ab.Metric {
		return outcomeMetric{name: outcomeValuePrefix + name, outcome: name, value: true}
	})
}

// The outcome metric families, each followed by an outcome's name.
const (
	outcomePrefix      = "outcome:"
	outcomeValuePrefix = "outcome_value:"
)

// outcomeMetric is outcome:<outcome>, or outcome_value:<outcome> when value is set.
type outcomeMetric struct {
	name    string // the metric's full name, such as outcome:reply
	outcome string // the outcome's name, such as reply
	value   bool   // sum the values instead of counting whether the unit has one
}

func (m outcomeMetric) Name() string      { return m.name }
func (m outcomeMetric) Better() string    { return core.BetterHigher }
func (m outcomeMetric) Descriptive() bool { return false }

// UnitValues answers one value per unit of the phase, matured or not: the report keeps the matured ones. The
// note gives the matured units of each arm out of its units in the phase. A store that has not built outcome
// sums yet (an error wrapping core.ErrNotFound) answers no units; any other error is returned.
func (m outcomeMetric) UnitValues(ctx context.Context, st core.Store, project string, q core.SumsQuery) (ab.UnitResult, error) {
	rows, err := st.OutcomeSums(ctx, project, q, m.outcome)
	if errors.Is(err, core.ErrNotFound) {
		rows, err = nil, nil
	}
	if err != nil {
		return ab.UnitResult{}, err
	}
	res := ab.UnitResult{Values: make([]ab.UnitValue, 0, len(rows))}
	type count struct{ matured, units int }
	arms := map[string]count{}
	for _, r := range rows {
		x := r.Value
		if !m.value {
			x = 0
			if r.Has {
				x = 1
			}
		}
		res.Values = append(res.Values, ab.UnitValue{Unit: r.Unit, Variant: r.Variant, X: x, Y: 1, Matured: r.Matured})
		c := arms[r.Variant]
		c.units++
		if r.Matured {
			c.matured++
		}
		arms[r.Variant] = c
	}
	res.Note = "matured units 0 of 0"
	if len(arms) > 0 {
		parts := make([]string, 0, len(arms))
		for _, a := range slices.Sorted(maps.Keys(arms)) {
			parts = append(parts, fmt.Sprintf("%s %d of %d", a, arms[a].matured, arms[a].units))
		}
		res.Note = "matured units " + strings.Join(parts, ", ")
	}
	return res, nil
}
