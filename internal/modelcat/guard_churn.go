// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"fmt"
	"strings"
)

func init() {
	registerGuard(20, "churn", guardChurn)
}

// The most one run of a public source may create, leave out and change.
const (
	churnCreated      = 10   // models created
	churnGone         = 10   // models the last good run had and the batch lacks
	churnChanged      = 15   // models and offers changed, at least
	churnChangedShare = 0.01 // models and offers changed, as a share of the batch's offers, when that is more
)

// guardChurn trips when one run of a public source would create, leave out or change more than its cap. A
// source's first run creates everything, so it is not checked. A price's as_of alone is no change: a source stamps
// it with the day of each run.
func guardChurn(in guardInput) []guardProblem {
	if !in.Public || in.LastOK.ID == 0 {
		return nil
	}
	createdSet, changedSet := map[string]bool{}, map[string]bool{}
	for _, c := range in.Diff.Changes {
		switch {
		case c.Field == "*":
			if strings.HasPrefix(c.Subject, "model:") {
				createdSet[c.Subject] = true
			}
		case c.Field == "price.as_of": // the day the source read the price, not a change of it
		default:
			changedSet[c.Subject] = true
		}
	}
	changedCap := max(churnChanged, int(churnChangedShare*float64(len(in.Batch.Offers))))
	gone := 0
	for _, s := range in.Diff.Missing {
		if strings.HasPrefix(s, "model:") {
			gone++
		}
	}
	var problems []guardProblem
	if n := len(createdSet); n > churnCreated {
		problems = append(problems, guardProblem{Subject: "churn created",
			Text: fmt.Sprintf("the run would create %d models, more than %d in one run of a public source", n, churnCreated)})
	}
	if gone > churnGone {
		problems = append(problems, guardProblem{Subject: "churn gone",
			Text: fmt.Sprintf("the run would leave out %d models its last good run had, more than %d in one run of a public source", gone, churnGone)})
	}
	if n := len(changedSet); n > changedCap {
		problems = append(problems, guardProblem{Subject: "churn changed",
			Text: fmt.Sprintf("the run would change %d models and offers, more than %d in one run of a public source", n, changedCap)})
	}
	return problems
}
