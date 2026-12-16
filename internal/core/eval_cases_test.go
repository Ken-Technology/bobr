// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// The JSON contract of a run's cases: each case's row, each candidate's answer and the judges' reasons. They join
// contractCases here, so the cases' contract lives with its types.
func init() { contractCases = append(contractCases, evCasesContractCases...) }

var (
	evCaseCounts = RunCaseCounts{All: 10, Changed: 3, Failed: 3, Errors: 1, Hidden: 1}
	evJudgeWhy   = JudgeReason{Judge: "helpful", Criterion: "helpful", Choice: "no", Reason: "does not answer"}
	evCaseAnswer = CaseAnswer{Candidate: "model:large-1", Result: "res-1", Status: ResultOK, FirstLine: "BAD reply", Score: f(0),
		Passed: &yes, Failed: []string{"helpful/helpful"}, GraderErrors: []string{"tone/tone"}, Error: "vendor_error", Reasons: []JudgeReason{evJudgeWhy}}
	evCaseRow = RunCaseRow{Case: "c03", Split: SplitDev, Input: "[q03] question 03", Expected: "intent: refund", Changed: true,
		Answers: []CaseAnswer{evCaseAnswer}}
)

var evCasesContractCases = []contractCase{
	{name: "RunCaseCounts", value: evCaseCounts, keys: "all changed failed errors hidden", always: "all changed failed errors hidden"},
	{name: "JudgeReason", value: evJudgeWhy, keys: "judge criterion choice reason", always: "judge reason"},
	{name: "CaseAnswer", value: evCaseAnswer,
		keys:   "candidate result status first_line score passed failed grader_errors error reasons",
		always: "candidate status first_line score passed"},
	{name: "RunCaseRow", value: evCaseRow, keys: "case split input expected changed answers", always: "case split input changed answers"},
	{name: "RunCasePage", value: RunCasePage{Measure: MeasureCodeScore, Counts: evCaseCounts, Cases: []RunCaseRow{evCaseRow}, NextCursor: "Y2FzZXxjMDM"},
		keys: "measure counts cases next_cursor", always: "measure counts cases"},
	{name: "RunCaseSide", value: RunCaseSide{Candidate: "stable", Score: f(1), Errored: true, GraderError: true, Status: ResultError},
		keys: "candidate score errored grader_error status", always: "candidate score errored grader_error status"},
}
