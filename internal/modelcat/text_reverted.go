// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("family.reverted", revertText)
}

// revertMessage is the data of a family.reverted notice. FromModel is the model the family left and ToModel the
// one it is back on: the reverted move's to_model and from_model.
type revertMessage struct {
	MoveID    int64  `json:"move_id"`
	Family    string `json:"family"`
	FromModel string `json:"from_model"`
	ToModel   string `json:"to_model"`
	Identity  string `json:"identity"` // the identity the family left, which the planner now skips
	Actor     string `json:"actor"`
	Reason    string `json:"reason"`
}

// revertReasonMax is how many characters of the reason the text keeps; a longer one is cut and ends with "...".
const revertReasonMax = 200

// revertText is the text of a family.reverted notice, from its data only. Data that does not decode to a revert
// of a family is "family.reverted: <subject>".
func revertText(n core.Notice) string {
	var m revertMessage
	if err := json.Unmarshal(n.Data, &m); err != nil || m.Family == "" {
		return n.Type + ": " + n.Subject
	}
	reason := m.Reason
	if r := []rune(reason); len(r) > revertReasonMax {
		reason = string(r[:revertReasonMax]) + "..."
	}
	by := fmt.Sprintf("Reverted by %s.\n", m.Actor) // a revert without a note
	if reason != "" {
		by = fmt.Sprintf("Reverted by %s: %s\n", m.Actor, reason)
	}
	return fmt.Sprintf("%s moved back from %s to %s.\n", m.Family, m.FromModel, m.ToModel) + by +
		fmt.Sprintf("The catalog will not move %s to %s again by itself. To move it there: bobr family move %s --to %s --reason \"<why>\"",
			m.Family, m.Identity, m.Family, m.FromModel)
}
