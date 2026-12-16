// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"rename-many"},
		Summary: "Rename many objects of one kind at once, and every place that names them, in one change set; " +
			"bobr audit undo-set undoes them all",
		Args: []Arg{
			{Name: "kind", Kind: ArgString, Positional: true, Required: true, Help: "the object kind: operation, model, prompt, group, vendor, budget, alert, rate_limit, suite or judge"},
			{Name: "pair", Kind: ArgList, Required: true, Help: "OLD=NEW: an object's name now and its new name; repeat for each object, at most 200"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			pairs, err := renamePairs(v.List("pair"))
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "POST", Path: "/admin/v1/renames", Body: map[string]any{"kind": v.String("kind"), "renames": pairs}}, nil
		},
		PrintArgs: printRenameMany,
	})
}

// renamePairs reads --pair OLD=NEW values, in the order given.
func renamePairs(list []string) ([]map[string]string, error) {
	out := make([]map[string]string, 0, len(list))
	for _, p := range list {
		from, to, ok := strings.Cut(p, "=")
		if !ok || from == "" || to == "" {
			return nil, fmt.Errorf("pair must be OLD=NEW, got %q", p)
		}
		out = append(out, map[string]string{"from": from, "to": to})
	}
	return out, nil
}

// printRenameMany prints "renamed 2 operations (change set 12, 5 changes)", or "(change 51)" when one rename changed
// nothing else, and the change lines apply prints; on a dry run, the change lines and then "dry run: renaming 2
// operations would write 5 changes; nothing was written".
func printRenameMany(w io.Writer, v Values, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Changes   []core.Change   `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	what := plural(len(v.List("pair")), strings.ReplaceAll(v.String("kind"), "_", " "))
	n := plural(len(ans.Changes), "change")
	dryRun := v.Bool("dry-run")
	var err error
	switch {
	case dryRun:
	case ans.ChangeSet != nil && ans.ChangeSet.ID > 0:
		_, err = fmt.Fprintf(w, "renamed %s (change set %d, %s)\n", what, ans.ChangeSet.ID, n)
	case len(ans.Changes) == 1:
		_, err = fmt.Fprintf(w, "renamed %s (change %d)\n", what, ans.Changes[0].ID)
	default:
		_, err = fmt.Fprintf(w, "renamed %s (%s)\n", what, n)
	}
	if err != nil {
		return err
	}
	if _, err := printChangeLines(w, ans.Changes); err != nil {
		return err
	}
	if dryRun {
		if _, err := fmt.Fprintf(w, "dry run: renaming %s would write %s; nothing was written\n", what, n); err != nil {
			return err
		}
	}
	return printWarnings(w, body)
}
