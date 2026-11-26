// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

// The rounds of the demote and drift loops, and the reason of a demotion for a model change, for the
// external tests.
var (
	DemoteRound, DriftRound = demoteRound, driftRound
	ModelReason             = modelReason
)
