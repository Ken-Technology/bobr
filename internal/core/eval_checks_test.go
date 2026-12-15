// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// The JSON contract of a run's results by check. They join contractCases here, so the cases live with their types.
func init() { contractCases = append(contractCases, evChecksContractCases...) }

var (
	evCheckSide = RunCheckSide{Candidate: "variant:concise", Cases: 3, Passed: 2, Errors: 1, Mean: f(0.667)}
	evCheckRow  = RunCheckRow{Name: "helpful", Criterion: "answers", Kind: CheckKindJudge, Sides: []RunCheckSide{evCheckSide}}
)

var evChecksContractCases = []contractCase{
	// mean has no omitempty: a side no case scored writes "mean": null.
	{name: "RunCheckSide", value: evCheckSide, keys: "candidate cases passed errors mean", always: "candidate cases passed errors mean"},
	{name: "RunCheckRow", value: evCheckRow, keys: "name criterion kind sides", always: "name kind sides"},
	{name: "RunCheckResults", value: RunCheckResults{Run: "run-1", ItemPass: 0.5, Checks: []RunCheckRow{evCheckRow}},
		keys: "run item_pass checks", always: "run item_pass checks"},
}
