// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"audit", "undo-set"},
		Summary: "Undo a change set: write every object of the set back to its state before it, as one new change set",
		Args: []Arg{
			{Name: "set-id", Kind: ArgString, Positional: true, Required: true, Help: "the id of the change set, from bobr audit sets"},
			{Name: "force", Kind: ArgBool, Help: "undo even when an object changed after the set, writing its state from before the set"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			id, err := changeSetID(v.String("set-id"))
			if err != nil {
				return Request{}, err
			}
			req := Request{Method: "POST", Path: "/admin/v1/change-sets/" + strconv.FormatInt(id, 10) + "/revert"}
			if v.Bool("force") {
				req.Query = url.Values{"force": {"true"}}
			}
			return req, nil
		},
		PrintArgs: printUndoSet,
	})
	register(Command{
		Path:    []string{"audit", "sets"},
		Summary: "List change sets, newest first: each bulk edit that changed two or more objects together",
		Args: []Arg{
			{Name: "actor", Kind: ArgString, Help: "only the sets of this actor, matched exactly"},
			{Name: "limit", Kind: ArgInt, Help: "change sets per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the cursor a previous page printed, for the next page"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"actor", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/change-sets", Query: q}, nil
		},
		Print: printChangeSets,
	})
}

// changeSetID parses a change set id the caller gave.
func changeSetID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("the change set id must be a positive number, not %q", s)
	}
	return id, nil
}

// changeSetLabel is a set as history shows it: "set 12: Edit 5 operations (5 changes)".
func changeSetLabel(cs core.ChangeSet) string {
	return fmt.Sprintf("set %d: %s (%s)", cs.ID, cs.Title, plural(cs.Size, "change"))
}

// printUndoSet prints an undo: "undid change set 12 as change set 15 (5 changes)" and the change lines apply
// prints; on a dry run, the change lines and then "dry run: undoing change set 12 would write 5 changes; nothing was
// written". Each object that was already at its state before the set gets "<kind> <name> is unchanged".
func printUndoSet(w io.Writer, v Values, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Changes   []core.Change   `json:"changes"`
		Unchanged []string        `json:"unchanged"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	id := v.String("set-id")
	n := plural(len(ans.Changes), "change")
	dryRun := v.Bool("dry-run")
	var err error
	switch {
	case dryRun:
	case len(ans.Changes) == 0:
		_, err = fmt.Fprintf(w, "undoing change set %s changed nothing: every object is at its state before it\n", id)
	case ans.ChangeSet != nil && ans.ChangeSet.ID > 0:
		_, err = fmt.Fprintf(w, "undid change set %s as change set %d (%s)\n", id, ans.ChangeSet.ID, n)
	default:
		_, err = fmt.Fprintf(w, "undid change set %s (%s)\n", id, n)
	}
	if err != nil {
		return err
	}
	if _, err := printChangeLines(w, ans.Changes); err != nil {
		return err
	}
	for _, u := range ans.Unchanged {
		if _, err := fmt.Fprintf(w, "%s is unchanged\n", u); err != nil {
			return err
		}
	}
	if dryRun {
		if _, err := fmt.Fprintf(w, "dry run: undoing change set %s would write %s; nothing was written\n", id, n); err != nil {
			return err
		}
	}
	return printWarnings(w, body)
}

// printChangeSets prints one line per change set, then how to get the next page when there is one.
func printChangeSets(w io.Writer, body []byte) error {
	var ans struct {
		ChangeSets []core.ChangeSet `json:"change_sets"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tWHEN\tACTOR\tCHANGES\tTITLE")
	for _, cs := range ans.ChangeSets {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\n", cs.ID, cs.CreatedAt.UTC().Format("2006-01-02 15:04"), cs.Actor, cs.Size, cs.Title)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	return printNextPage(w, ans.NextCursor)
}
