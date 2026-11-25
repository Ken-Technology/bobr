// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

func init() {
	register(Command{
		Path:    []string{"skills", "list"},
		Summary: "List the agent skills the server carries: each one's name and when to use it",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/skills"}, nil
		},
		Print: printSkills,
	})
	register(Command{
		Path:    []string{"skills", "show"},
		Summary: "Show one agent skill: its SKILL.md and the paths of its other files, or one file of it",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the skill's name, as bobr skills list prints it"},
			{Name: "file", Kind: ArgString, Help: "only this file of the skill, by its path in the skill's folder, printed as it is"},
		},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "GET", Path: "/admin/v1/skills/" + url.PathEscape(v.String("name"))}
			if f := v.String("file"); f != "" {
				req.Query = url.Values{"file": {f}}
			}
			return req, nil
		},
		Print: printSkill,
	})
}

// printSkills prints one line per skill: its name, a tab and its description.
func printSkills(w io.Writer, body []byte) error {
	var ans struct {
		Skills []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	for _, s := range ans.Skills {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", s.Name, s.Description); err != nil {
			return err
		}
	}
	return nil
}

// printSkill prints a skill's SKILL.md, then a blank line, "Files:" and the paths of its other files,
// one per line, when it has any. An answer that holds one file other than SKILL.md is an answer to
// --file: that file's content, as it is.
func printSkill(w io.Writer, body []byte) error {
	var ans struct {
		Files []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Files) == 1 {
		_, err := io.WriteString(w, ans.Files[0].Content)
		return err
	}
	var main string
	var others []string
	for _, f := range ans.Files {
		if f.Path == "SKILL.md" {
			main = f.Content
		} else {
			others = append(others, f.Path)
		}
	}
	var b strings.Builder
	b.WriteString(main)
	if len(others) > 0 {
		if main != "" && !strings.HasSuffix(main, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("\nFiles:\n")
		for _, p := range others {
			b.WriteString(p + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
