// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("review.opened", renderReviewOpened)
}

// renderReviewOpened is the review.opened text, from its data:
//
//	Run 41 of source vendors opened 3 review items: 3 unmatched.
//	See them: bobr catalog review list
func renderReviewOpened(n core.Notice) string {
	var d struct {
		RunID  int64          `json:"run_id"`
		Source string         `json:"source"`
		Opened int            `json:"opened"`
		Kinds  map[string]int `json:"kinds"`
	}
	if err := json.Unmarshal(n.Data, &d); err != nil {
		return n.Type + ": " + n.Subject
	}
	var kinds []string
	for _, k := range slices.Sorted(maps.Keys(d.Kinds)) {
		kinds = append(kinds, fmt.Sprintf("%d %s", d.Kinds[k], k))
	}
	items := "review items"
	if d.Opened == 1 {
		items = "review item"
	}
	return fmt.Sprintf("Run %d of source %s opened %d %s: %s.\nSee them: bobr catalog review list",
		d.RunID, d.Source, d.Opened, items, strings.Join(kinds, ", "))
}
