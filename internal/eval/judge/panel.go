// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A panel's answers reduce to one per criterion: the majority for a nominal criterion and the lower
// median for an ordinal one. The reducers follow Inspect AI's score reducers, its mode and median
// reducers (MIT, https://github.com/UKGovernmentBEIS/inspect_ai), with a strict majority in place of
// the mode and the median taken over the rubric's order of the choices.

// PanelVerdict is a panel's reduced answer.
type PanelVerdict struct {
	Verdict           // the reduced choices, reasons and codes; Missing: criteria no member answered in the menu
	Unscored []string // nominal criteria with no majority, in rubric order
	Split    []string // criteria whose answering members did not all give the same choice, in rubric order
}

// Reduce reduces the members' verdicts (requirement 5). A member whose call failed is passed as a
// Verdict with every criterion in Missing.
//
// Per criterion, the members that answered it are those with a choice for it that do not list it in
// Missing. Nobody: it is Missing. Nominal: the choice more than half of them gave, else it is Unscored.
// Ordinal: the lower median, the choices ordered as the rubric lists them. When they did not all give
// the same choice it is Split. The reason is the first member's whose choice is the reduced one. A code
// is kept when more than half of the members that answered at least one criterion gave it.
func Reduce(r core.RubricSpec, members []Verdict) PanelVerdict {
	pv := PanelVerdict{Verdict: Verdict{Choices: map[string]string{}, Reasons: map[string]string{}}}
	answeredAny := make([]bool, len(members))
	for _, c := range r.Criteria {
		var who []int        // the members that answered c, in panel order
		var choices []string // their choices
		for i, m := range members {
			key, ok := answer(m, c.Name)
			if !ok {
				continue
			}
			who, choices = append(who, i), append(choices, key)
			answeredAny[i] = true
		}
		if len(who) == 0 {
			pv.Missing = append(pv.Missing, c.Name)
			continue
		}
		if slices.ContainsFunc(choices, func(k string) bool { return k != choices[0] }) {
			pv.Split = append(pv.Split, c.Name)
		}
		var chosen string
		if c.Ordinal {
			chosen = lowerMedian(c, choices)
		} else {
			var ok bool
			if chosen, ok = majority(choices); !ok {
				pv.Unscored = append(pv.Unscored, c.Name)
				continue
			}
		}
		pv.Choices[c.Name] = chosen
		for j, i := range who {
			if choices[j] == chosen {
				if reason := members[i].Reasons[c.Name]; reason != "" {
					pv.Reasons[c.Name] = reason
				}
				break
			}
		}
	}

	voters := 0
	for _, a := range answeredAny {
		if a {
			voters++
		}
	}
	for _, code := range r.Codes {
		n := 0
		for i, m := range members {
			if answeredAny[i] && slices.Contains(m.Codes, code.Key) {
				n++
			}
		}
		if 2*n > voters {
			pv.Codes = append(pv.Codes, code.Key)
		}
	}
	return pv
}

// answer answers the member's choice on the criterion, when it gave one in the menu.
func answer(v Verdict, criterion string) (string, bool) {
	key, ok := v.Choices[criterion]
	if !ok || slices.Contains(v.Missing, criterion) {
		return "", false
	}
	return key, true
}

// majority answers the choice more than half of choices are.
func majority(choices []string) (string, bool) {
	counts := map[string]int{}
	for _, k := range choices {
		counts[k]++
		if 2*counts[k] > len(choices) {
			return k, true
		}
	}
	return "", false
}

// lowerMedian answers the lower median of choices, ordered as c lists its choices.
func lowerMedian(c core.Criterion, choices []string) string {
	rank := func(key string) int {
		return slices.IndexFunc(c.Choices, func(ch core.Choice) bool { return ch.Key == key })
	}
	sorted := slices.Clone(choices)
	slices.SortStableFunc(sorted, func(a, b string) int { return rank(a) - rank(b) })
	return sorted[(len(sorted)-1)/2]
}
