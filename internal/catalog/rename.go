// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"rename"},
		Summary: "Rename an object, with its live state, and every place that names it, in one change set; " +
			"the old name of an operation, a model or a prompt keeps answering calls",
		Args: []Arg{
			{Name: "kind", Kind: ArgString, Positional: true, Required: true, Help: "the object kind: operation, model, prompt, group, vendor, budget, alert, rate_limit, suite or judge"},
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the object's name now"},
			{Name: "to", Kind: ArgString, Positional: true, Required: true, Help: "the object's new name"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: objectPath(core.Kind(v.String("kind")), v.String("name")) + "/rename",
				Body: map[string]string{"to": v.String("to")}}, nil
		},
		PrintArgs: printRename,
	})
}

// printRename prints a rename: "renamed operation support.reply to support.answer (change set 12, 4 changes)", or
// "(change 51)" when it changed nothing else, and the change lines apply prints; on a dry run, the change lines and
// then "dry run: renaming operation support.reply to support.answer would write 4 changes; nothing was written".
func printRename(w io.Writer, v Values, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Changes   []core.Change   `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	what := fmt.Sprintf("%s %s to %s", v.String("kind"), v.String("name"), v.String("to"))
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
