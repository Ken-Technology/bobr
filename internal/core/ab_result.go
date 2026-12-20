// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// ExperimentResult is a report's result in one sentence, with the numbers the sentence reads: the verdict's
// status, the arm it is about and that arm's change against the control. The report route works it out on
// every read, so a stored report has one too; it is never stored.
type ExperimentResult struct {
	Status       string   `json:"status"` // the verdict's status: better, worse, equivalent, undecided, untrustworthy, guardrail, no_control
	Winner       string   `json:"winner,omitempty"`
	Control      string   `json:"control"`
	Arm          string   `json:"arm,omitempty"`    // the treatment the sentence is about
	Metric       string   `json:"metric,omitempty"` // the primary metric, or the broken guardrail's
	Change       *float64 `json:"change,omitempty"` // the arm's value minus the control's
	Low          *float64 `json:"low,omitempty"`
	High         *float64 `json:"high,omitempty"`
	Relative     *float64 `json:"relative,omitempty"` // the arm's value over the control's, minus 1
	RelativeLow  *float64 `json:"relative_low,omitempty"`
	RelativeHigh *float64 `json:"relative_high,omitempty"`
	UnitsNeeded  *int64   `json:"units_needed,omitempty"` // the units per arm that would settle an undecided arm
	Sentence     string   `json:"sentence"`
}

// ArmSent is one group of an arm's calls by what they sent: the model, thinking level and prompt version of each
// call's last attempt. A call row holds version 0 both for a draft and for no prompt at all, so PromptVersion is
// set exactly when Prompt is: nil for no prompt, 0 for a draft, which the JSON then carries as 0.
type ArmSent struct {
	Model         string        `json:"model"`
	Thinking      ThinkingLevel `json:"thinking,omitempty"` // the level sent (calls.thinking_sent); "" when none was sent
	Prompt        string        `json:"prompt,omitempty"`
	PromptVersion *int64        `json:"prompt_version,omitempty"` // nil with no prompt; 0 for a draft
	Calls         int64         `json:"calls"`
}
