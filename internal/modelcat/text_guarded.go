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

// renderGuarded is the catalog.guarded text, from its data. A guarded run: a first line, one line per problem, the
// share line when refused prices held it, and how to go on. A run that held prices one by one: a first line, one
// line per held price, and how to go on. Data that does not decode to a run of a source is "catalog.guarded: <subject>".
//
//	Catalog source demo was guarded: run 41 wrote nothing, and the catalog keeps its last good data.
//	- the source shrank from 4 to 2 models and from 8 to 4 offers, below 80% of its last good run 40
//	Each problem is an open guard item (bobr catalog review list). Accepting one, ...
//
//	Catalog source demo held 1 price: run 42 wrote the rest of its batch, and each held offer keeps its stored price.
//	- offer demo-a/swift-3 price.input would change from 2.4 to 24: more than 3x
//	Each held price is an open guard item (bobr catalog review list). Accepting one, ...
func renderGuarded(n core.Notice) string {
	var d struct {
		RunID    int64    `json:"run_id"`
		Source   string   `json:"source"`
		Problems []string `json:"problems"`
		Held     []string `json:"held"`
		Refused  int      `json:"refused"`
		Written  int      `json:"written"`
	}
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Source == "" {
		return n.Type + ": " + n.Subject
	}
	if len(d.Held) > 0 {
		prices := fmt.Sprintf("%d prices", len(d.Held))
		if len(d.Held) == 1 {
			prices = "1 price"
		}
		lines := []string{fmt.Sprintf("Catalog source %s held %s: run %d wrote the rest of its batch, and each held offer keeps its stored price.",
			d.Source, prices, d.RunID)}
		for _, h := range d.Held {
			lines = append(lines, "- "+h)
		}
		lines = append(lines, "Each held price is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, "+
			"writes that price.")
		return strings.Join(lines, "\n")
	}
	lines := []string{fmt.Sprintf("Catalog source %s was guarded: run %d wrote nothing, and the catalog keeps its last good data.", d.Source, d.RunID)}
	for _, p := range d.Problems {
		lines = append(lines, "- "+p)
	}
	switch {
	case d.Refused > 0 && d.Written == 1:
		lines = append(lines, "The price guards refused the one offer price this run writes, so they hold the whole run.")
	case d.Refused > 0:
		lines = append(lines, fmt.Sprintf("The price guards refused %d of the %d offer prices this run writes, more than a tenth, so they hold the whole run.",
			d.Refused, d.Written))
	}
	lines = append(lines, "Each problem is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, "+
		"runs the source again without its guards.")
	return strings.Join(lines, "\n")
}
