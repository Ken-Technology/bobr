// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/thinking"
)

func init() {
	register(Command{
		Path:    []string{"thinking", "levels"},
		Summary: "Show each chat model's thinking levels, and the word each vendor of its route is sent for each level",
		Args:    []Arg{{Name: "model", Kind: ArgString, Help: "a model's or a family's name: show that one alone"}},
		Build: func(v Values) (Request, error) {
			var q url.Values
			if name := v.String("model"); name != "" {
				q = url.Values{"model": {name}}
			}
			return Request{Method: "GET", Path: "/admin/v1/thinking/levels", Query: q}, nil
		},
		Print: printThinkingLevels,
	})
}

// printThinkingLevels prints each model as "model <name>: <levels>" ("family <name> (now model <m>): ..." for a
// family, "no thinking control" for none), then one line per route entry: "  <vendor>, tier <n>: <level> -> <word>"
// for the six levels, "nothing" where nothing is sent.
func printThinkingLevels(w io.Writer, body []byte) error {
	var ans struct {
		Models []thinking.ModelThinking `json:"models"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	for _, m := range ans.Models {
		head := "model " + m.Name
		if m.Name != m.Model {
			head = fmt.Sprintf("family %s (now model %s)", m.Name, m.Model)
		}
		levels := "no thinking control"
		if len(m.Levels) > 0 {
			words := make([]string, len(m.Levels))
			for i, l := range m.Levels {
				words[i] = string(l)
			}
			levels = joinAnd(words)
		}
		if _, err := fmt.Fprintf(w, "%s: %s\n", head, levels); err != nil {
			return err
		}
		for _, v := range m.Vendors {
			sends := make([]string, len(v.Sends))
			for i, s := range v.Sends {
				word := s.Word
				if word == "" {
					word = "nothing"
				}
				sends[i] = fmt.Sprintf("%s -> %s", s.Level, word)
			}
			if _, err := fmt.Fprintf(w, "  %s, tier %d: %s\n", v.Vendor, v.Tier, strings.Join(sends, ", ")); err != nil {
				return err
			}
		}
	}
	return nil
}

// joinAnd joins words as a sentence lists them: "a", "a and b", "a, b and c".
func joinAnd(ws []string) string {
	if len(ws) <= 1 {
		return strings.Join(ws, "")
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}
