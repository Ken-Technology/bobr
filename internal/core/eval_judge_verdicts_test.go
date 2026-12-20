// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// The JSON contract of a judge's recent verdicts. They join contractCases here, so the cases live with their types.
func init() { contractCases = append(contractCases, jvContractCases...) }

var jvVerdict = JudgeVerdict{At: t0, Version: 2, Run: "run-1", Case: "c14", Candidate: "variant:default", Call: "call-1",
	Criterion: "helpful", Choice: "yes", Value: f(1), State: StateScored, Reason: "answers it", Answer: "GOOD reply", HeldOut: true}

var jvContractCases = []contractCase{
	{name: "JudgeVerdict", value: jvVerdict,
		keys:   "at version run case candidate call criterion choice value state reason answer held_out",
		always: "at version state"},
	{name: "JudgeVerdicts", value: JudgeVerdicts{Judge: "helpful", Version: 2, Verdicts: []JudgeVerdict{jvVerdict}, NextCursor: "s3"},
		keys:   "judge version verdicts next_cursor",
		always: "judge version verdicts"},
}
