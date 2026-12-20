// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// EvalRunPreview is what starting a run would do, answered by POST /admin/v1/eval/runs?dry_run=true: the run as it
// would start (not stored: ID ""), what it would test, Tested.Cases being the cases it would score, and Items, the
// cases times the candidates times the repeats. Notes are lines in plain words a person should read before starting
// it, such as that its result will read undecided.
type EvalRunPreview struct {
	Run    EvalRun   `json:"run"`
	Tested RunTested `json:"tested"`
	Items  int       `json:"items"`
	Notes  []string  `json:"notes,omitempty"`
}
