// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The texts of a family that waits for a newer member (gate 30) and of one held by gate 50. Both render from the
// notice's data only: the keys family, current, model and reason, as holdOrWait sends them.

func init() {
	addText("family.waiting", waitingRender)
	addText("family.held", waitingRenderHeld)
}

// waitingData is a family.waiting or family.held notice's data.
type waitingData struct {
	Family  string `json:"family"`
	Current string `json:"current"`
	Model   string `json:"model"`
	Reason  string `json:"reason"`
}

// waitingDecode reads a notice's data; ok is false when it is not a family's.
func waitingDecode(n core.Notice) (waitingData, bool) {
	var d waitingData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Family == "" || d.Model == "" {
		return waitingData{}, false
	}
	d.Reason = strings.TrimSuffix(d.Reason, ".")
	return d, true
}

// waitingRender: "swift waits for acme/swift-3: no vendor in swift-2's route serves it."
func waitingRender(n core.Notice) string {
	d, ok := waitingDecode(n)
	if !ok {
		return n.Type + ": " + n.Subject
	}
	return d.Family + " waits for " + d.Model + ": " + d.Reason + "."
}

// waitingRenderHeld is three lines: why the family stays, where the hold is, and how to move anyway.
func waitingRenderHeld(n core.Notice) string {
	d, ok := waitingDecode(n)
	if !ok {
		return n.Type + ": " + n.Subject
	}
	return d.Family + " stays on " + d.Current + ": " + d.Reason + ".\n" +
		"Calls through " + d.Family + " would fail on " + d.Model + ", so bobr holds the move. " +
		"The hold is open in the review queue: bobr catalog review list --kind hold\n" +
		"To move anyway: bobr family move " + d.Family + " --to " + d.Model + ` --reason "<why>"`
}
