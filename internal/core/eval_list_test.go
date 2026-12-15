// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// The JSON contract of a row of the runs list: the run's own keys, then the operation its suite tests and its
// headline verdict, both left out when empty. It joins contractCases here, so the list's case lives with its type.
func init() { contractCases = append(contractCases, evListContractCase) }

var evListContractCase = contractCase{name: "RunListItem",
	value: RunListItem{EvalRun: EvalRun{ID: "run-1", Project: "p", Kind: RunKindRun, Candidates: []Candidate{evCand}, Status: RunDone,
		SpentUSD: 0.25}, Operation: "support.reply", Verdict: &evVerdict},
	keys:   "id project kind specs split repeats candidates executor status cap_usd spent_usd created_by created_by_kind created_at operation verdict",
	always: "id project kind specs split repeats candidates executor status cap_usd spent_usd created_by created_by_kind created_at"}
