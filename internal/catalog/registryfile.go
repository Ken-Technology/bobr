// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

func init() {
	register(Command{
		Path:    []string{"export"},
		Summary: "Print the whole registry as a YAML file, one document per object: bobr export > registry.yaml",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/export", Header: map[string]string{"Accept": "application/json"}}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var docs []registryfile.Document
			if err := json.Unmarshal(body, &docs); err != nil {
				return err
			}
			out, err := registryfile.Encode(docs)
			if err != nil {
				return err
			}
			_, err = w.Write(out)
			return err
		},
	})
	register(Command{
		Path:    []string{"apply"},
		Summary: "Apply a registry file in one transaction: write each object that differs, and with --prune delete the ones it leaves out",
		Args: []Arg{
			{Name: "file", Kind: ArgString, Positional: true, Required: true, File: true,
				Help: "the registry file, as bobr export writes it, or - for standard input"},
			{Name: "prune", Kind: ArgBool, Help: "also delete every object the file does not name"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			docs, err := registryfile.Decode([]byte(v.String("file")))
			if err != nil {
				return Request{}, err
			}
			req := Request{Method: "POST", Path: "/admin/v1/apply", Body: docs}
			if v.Bool("prune") {
				req.Query = url.Values{"prune": {"true"}}
			}
			return req, nil
		},
		Print: printApply,
	})
}

// printApply prints apply's changes, each as one line and then its Diff lines indented by two spaces:
// "would update model small-1 to version 2" on a dry run, then "dry run: nothing was written";
// "updated model small-1 to version 2 (change 7)" on a write; "no changes" when there are none.
func printApply(w io.Writer, body []byte) error {
	var changes []core.Change
	if err := json.Unmarshal(body, &changes); err != nil {
		return err
	}
	if len(changes) == 0 {
		_, err := fmt.Fprintln(w, "no changes")
		return err
	}
	dry, err := printChangeLines(w, changes)
	if err != nil {
		return err
	}
	if dry {
		_, err := fmt.Fprintln(w, "dry run: nothing was written")
		return err
	}
	return nil
}

// printChangeLines prints each change as one line and then its Diff lines indented by two spaces, as bobr apply
// does: "created group billing (change 7)", "updated model small-1 to version 2 (change 8)", "deleted ...",
// "renamed group support to help at version 4 (change 9)"; on a dry run "would create ...", "would update ... to
// version 2", "would delete ...", "would rename ...". dry is true when any change is a dry run's (ID 0).
func printChangeLines(w io.Writer, changes []core.Change) (dry bool, err error) {
	absent := func(spec json.RawMessage) bool { return len(spec) == 0 || string(spec) == "null" }
	for _, c := range changes {
		var line string
		switch {
		case c.ID == 0 && c.RenamedFrom != "":
			line = fmt.Sprintf("would rename %s %s to %s at version %d", c.Kind, c.RenamedFrom, c.Name, c.Version)
		case c.RenamedFrom != "":
			line = fmt.Sprintf("renamed %s %s to %s at version %d (change %d)", c.Kind, c.RenamedFrom, c.Name, c.Version, c.ID)
		case c.ID == 0 && absent(c.Before):
			line = fmt.Sprintf("would create %s %s", c.Kind, c.Name)
		case c.ID == 0 && absent(c.After):
			line = fmt.Sprintf("would delete %s %s", c.Kind, c.Name)
		case c.ID == 0:
			line = fmt.Sprintf("would update %s %s to version %d", c.Kind, c.Name, c.Version)
		case absent(c.Before):
			line = fmt.Sprintf("created %s %s (change %d)", c.Kind, c.Name, c.ID)
		case absent(c.After):
			line = fmt.Sprintf("deleted %s %s (change %d)", c.Kind, c.Name, c.ID)
		default:
			line = fmt.Sprintf("updated %s %s to version %d (change %d)", c.Kind, c.Name, c.Version, c.ID)
		}
		dry = dry || c.ID == 0
		if _, err := fmt.Fprintln(w, line); err != nil {
			return dry, err
		}
		for _, d := range registryfile.Diff(c.Before, c.After) {
			if _, err := fmt.Fprintln(w, "  "+d); err != nil {
				return dry, err
			}
		}
	}
	return dry, nil
}
