// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"
)

func init() {
	register(Command{
		Path:    []string{"prompt", "variables"},
		Summary: "List every template variable across prompts: the prompts that use it, whether they require it and its default",
		Args: []Arg{
			{Name: "prefix", Kind: ArgString, Help: "only prompts whose name starts with this, like support/"},
			{Name: "label", Kind: ArgString, Help: "read each prompt at this label's version, leaving out prompts without it; latest is the newest"},
			{Name: "tag", Kind: ArgString, Help: "only prompts whose newest version has this tag"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"prefix", "label", "tag"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/prompt-variables", Query: q}, nil
		},
		Print: printPromptVariables,
	})
}

// maxDefaultCell is how many characters of a default the table shows; --json has the whole default.
const maxDefaultCell = 40

// printPromptVariables prints one line per variable: whether the prompts that use it require it, its default when
// they agree on one, and the prompts. Errors follow the table. A default is free text, so it prints on one line,
// with control characters replaced and cut to maxDefaultCell characters.
func printPromptVariables(w io.Writer, body []byte) error {
	var l struct {
		Variables []struct {
			Name    string `json:"name"`
			Prompts []struct {
				Prompt   string `json:"prompt"`
				Version  int64  `json:"version"`
				Required bool   `json:"required"`
				Default  string `json:"default"`
			} `json:"prompts"`
		} `json:"variables"`
		Errors []struct {
			Prompt  string `json:"prompt"`
			Version int64  `json:"version"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &l); err != nil {
		return err
	}
	if len(l.Variables) == 0 && len(l.Errors) == 0 {
		_, err := fmt.Fprintln(w, "no variables")
		return err
	}
	if len(l.Variables) > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "VARIABLE\tREQUIRED\tDEFAULT\tPROMPTS")
		for _, v := range l.Variables {
			required, defaults, names := 0, []string{}, make([]string, 0, len(v.Prompts))
			for _, p := range v.Prompts {
				if p.Required {
					required++
				}
				if p.Default != "" && !slices.Contains(defaults, p.Default) {
					defaults = append(defaults, p.Default)
				}
				names = append(names, fmt.Sprintf("%s v%d", p.Prompt, p.Version))
			}
			req := "no"
			switch {
			case required == len(v.Prompts):
				req = "yes"
			case required > 0:
				req = fmt.Sprintf("in %d of %d", required, len(v.Prompts))
			}
			def := "-"
			switch {
			case len(defaults) == 1:
				def = cutRunes(printable(oneLine(defaults[0])), maxDefaultCell)
			case len(defaults) > 1:
				def = "varies"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", v.Name, req, def, strings.Join(names, ", "))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	for _, e := range l.Errors {
		if _, err := fmt.Fprintf(w, "cannot read the variables of %s v%d: %s\n", e.Prompt, e.Version, e.Message); err != nil {
			return err
		}
	}
	return nil
}
