// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// The JSON contract of a run's preview. It joins contractCases here, so the preview's case lives with its type.
func init() { contractCases = append(contractCases, evPreviewContractCases...) }

var evPreviewContractCases = []contractCase{
	{name: "EvalRunPreview",
		value: EvalRunPreview{Run: EvalRun{Project: "p", Kind: RunKindRun, Candidates: []Candidate{evCand}, Status: RunPaused},
			Tested: evTested, Items: 60, Notes: []string{"this run is on the all split, and the result reads the holdout split: the run will read undecided"}},
		keys:   "run tested items notes",
		always: "run tested items"},
}
