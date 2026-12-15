// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// RunListItem is one row of GET /admin/v1/eval/runs: the run, the operation its suite tests and its headline
// verdict - the first candidate's result against the baseline, else the baseline's own; nil on a calibration run.
type RunListItem struct {
	EvalRun
	Operation string      `json:"operation,omitempty"`
	Verdict   *RunVerdict `json:"verdict,omitempty"`
}
