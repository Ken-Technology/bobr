// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import "github.com/Ken-Technology/bobr/internal/core"

// A row's attempts toward core.BatchMaxAttempts are its call's ledger rows less its limited refusals: bobr's own
// limiter refused those with nothing sent, so they used no placement (spec 3.7). The planner, the executor, the
// Outcome step and the store's stale-row pass (RequeueStaleRows) all count this way, from the row's attempt log,
// so a row one of them sends back to the queue is a row the planner still places.

// limitedRefusal reports whether an attempt of kind and HTTP status was a limited refusal: kind limited with no
// vendor answer, as core.CallRow.Sent reads it.
func limitedRefusal(kind core.ErrorKind, httpStatus int) bool {
	return kind == core.ErrLimited && httpStatus == 0
}

// refusals counts the limited refusals in log.
func refusals(log []core.BatchAttempt) int {
	n := 0
	for _, a := range log {
		if limitedRefusal(a.ErrorKind, a.HTTPStatus) {
			n++
		}
	}
	return n
}

// placements is how many of the row's attempts count toward core.BatchMaxAttempts, with more, its call's newest
// ledger rows, added.
func placements(row core.BatchRow, more ...core.CallRow) int {
	n := row.Attempts - refusals(row.AttemptLog) + len(more)
	for _, cr := range more {
		if limitedRefusal(cr.ErrorKind, cr.HTTPStatus) {
			n--
		}
	}
	return n
}
