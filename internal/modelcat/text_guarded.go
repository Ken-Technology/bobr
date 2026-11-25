// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("catalog.guarded", renderGuarded)
}

// renderGuarded is the catalog.guarded text, from its data: a first line, one line per problem, and how to go on.
// Data that does not decode to a run of a source is "catalog.guarded: <subject>".
//
//	Catalog source demo was guarded: run 41 wrote nothing, and the catalog keeps its last good data.
//	- the source shrank from 4 to 2 models and from 8 to 4 offers, below 80% of its last good run 40
//	Each problem is an open guard item (bobr catalog review list). Accepting one, ...
func renderGuarded(n core.Notice) string {
	var d struct {
		RunID    int64    `json:"run_id"`
		Source   string   `json:"source"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Source == "" {
		return n.Type + ": " + n.Subject
	}
	lines := []string{fmt.Sprintf("Catalog source %s was guarded: run %d wrote nothing, and the catalog keeps its last good data.", d.Source, d.RunID)}
	for _, p := range d.Problems {
		lines = append(lines, "- "+p)
	}
	lines = append(lines, "Each problem is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, "+
		"runs the source again without its guards.")
	return strings.Join(lines, "\n")
}
