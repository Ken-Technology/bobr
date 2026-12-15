// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"refs"},
		Summary: "List where an object is used: every field of another object that names it",
		Args:    []Arg{kindArg, nameArg},
		Build: func(v Values) (Request, error) {
			kind, name, err := kindAndName(v, "refs")
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "GET", Path: objectPath(kind, name) + "/references"}, nil
		},
		PrintArgs: printRefs,
	})
}

// printRefs prints one line per reference, and under the table, for a default model, the operations that take it.
func printRefs(w io.Writer, v Values, body []byte) error {
	var ans struct {
		References []core.Reference `json:"references"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.References) == 0 {
		name := v.String("name")
		if name == "" && core.Kind(v.String("kind")) == core.KindSettings {
			name = settingsName
		}
		_, err := fmt.Fprintf(w, "nothing names %s %s\n", v.String("kind"), name)
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "OBJECT\tFIELD\tID")
	for _, r := range ans.References {
		fmt.Fprintf(tw, "%s %s\t%s\t%s\n", r.Kind, r.Name, r.Field, r.ID)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	// After the table: a line with no tab would end tabwriter's column block and misalign the rows below it.
	for _, r := range ans.References {
		if len(r.Follows) == 0 {
			continue
		}
		ops := make([]string, len(r.Follows))
		for i, op := range r.Follows {
			ops[i] = strings.Replace(op, "/", " ", 1)
		}
		if _, err := fmt.Fprintf(w, "follow %s %s's %s: %s\n", r.Kind, r.Name, r.Field, strings.Join(ops, ", ")); err != nil {
			return err
		}
	}
	return nil
}
