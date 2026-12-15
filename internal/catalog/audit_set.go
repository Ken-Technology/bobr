// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"audit", "write-set"},
		Summary: "Write many registry objects as one change set: all of them or none, one entry in history",
		Args: []Arg{
			{Name: "file", Kind: ArgString, Positional: true, Required: true, File: true,
				Help: `a JSON file {"title": ..., "writes": [{"kind", "name", "spec" | "patch" | "delete", "expected_version"}]}, or - for standard input`},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			raw := []byte(v.String("file"))
			var body map[string]json.RawMessage
			if err := json.Unmarshal(raw, &body); err != nil {
				return Request{}, fmt.Errorf("the file must be a JSON object with writes: %v", err)
			}
			return Request{Method: "POST", Path: "/admin/v1/change-sets", Body: json.RawMessage(raw)}, nil
		},
		Print: printChangeSetResult,
	})
	register(Command{
		Path:    []string{"audit", "set"},
		Summary: "Show one change set and its changes",
		Args: []Arg{
			{Name: "set-id", Kind: ArgString, Positional: true, Required: true, Help: "the id of the change set, from a change's change_set"},
		},
		Build: func(v Values) (Request, error) {
			id, err := strconv.ParseInt(v.String("set-id"), 10, 64)
			if err != nil || id < 1 {
				return Request{}, fmt.Errorf("the change set id must be a positive number, not %q", v.String("set-id"))
			}
			return Request{Method: "GET", Path: "/admin/v1/change-sets/" + strconv.FormatInt(id, 10)}, nil
		},
		Print: printChangeSetDetail,
	})
}

// printChangeSetResult prints the answer of audit write-set: "change set 12: <title> (2 changes)" when a set was
// written, each change as bobr apply prints it, "unchanged: <kind> <name>, ..." when any write changed nothing, and
// on a dry run `dry run: change set "<title>" would hold 2 changes; nothing was written`. Then any warnings.
func printChangeSetResult(w io.Writer, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Changes   []core.Change   `json:"changes"`
		Unchanged []string        `json:"unchanged"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	set := ans.ChangeSet
	if set != nil && set.ID != 0 {
		if _, err := fmt.Fprintf(w, "change set %d: %s (%d changes)\n", set.ID, set.Title, set.Size); err != nil {
			return err
		}
	}
	dry := false
	if len(ans.Changes) == 0 {
		if _, err := fmt.Fprintln(w, "no changes"); err != nil {
			return err
		}
	} else {
		var err error
		if dry, err = printChangeLines(w, ans.Changes); err != nil {
			return err
		}
	}
	if len(ans.Unchanged) > 0 {
		if _, err := fmt.Fprintf(w, "unchanged: %s\n", strings.Join(ans.Unchanged, ", ")); err != nil {
			return err
		}
	}
	switch {
	case dry && set != nil:
		if _, err := fmt.Fprintf(w, "dry run: change set %q would hold %d changes; nothing was written\n", set.Title, set.Size); err != nil {
			return err
		}
	case dry:
		if _, err := fmt.Fprintln(w, "dry run: nothing was written"); err != nil {
			return err
		}
	}
	return printWarnings(w, body)
}

// printChangeSetDetail prints the answer of audit set: "change set 12: <title> (2 changes) by admin, 2026-12-15
// 10:00" (UTC), the set's note on the next line when it has one, then each change as bobr apply prints it.
func printChangeSetDetail(w io.Writer, body []byte) error {
	var ans struct {
		ChangeSet core.ChangeSet `json:"change_set"`
		Changes   []core.Change  `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	set := ans.ChangeSet
	if _, err := fmt.Fprintf(w, "change set %d: %s (%d changes) by %s, %s\n", set.ID, set.Title, set.Size, set.Actor,
		set.CreatedAt.UTC().Format(time.DateOnly+" 15:04")); err != nil {
		return err
	}
	if set.Note != "" {
		if _, err := fmt.Fprintln(w, set.Note); err != nil {
			return err
		}
	}
	_, err := printChangeLines(w, ans.Changes)
	return err
}
