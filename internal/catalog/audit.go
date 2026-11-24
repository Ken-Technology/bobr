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
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"audit", "list"},
		Summary: "List config changes, newest first, with who made them and why",
		Args: []Arg{
			{Name: "kind", Kind: ArgString, Help: "only changes of this kind: settings, vendor, model, group, operation, override, key or secret"},
			{Name: "name", Kind: ArgString, Help: "only changes of this object; use it with --kind"},
			{Name: "limit", Kind: ArgInt, Help: "changes per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the cursor a previous page printed, for the next page"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"kind", "name", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/changes", Query: q}, nil
		},
		Print: printChanges,
	})
	register(Command{
		Path:    []string{"audit", "revert"},
		Summary: "Write an object back to the state before a change",
		Args: []Arg{
			{Name: "change-id", Kind: ArgString, Positional: true, Required: true, Help: "the id of the change, from bobr audit list"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			id, err := strconv.ParseInt(v.String("change-id"), 10, 64)
			if err != nil || id < 1 {
				return Request{}, fmt.Errorf("the change id must be a positive number, not %q", v.String("change-id"))
			}
			return Request{Method: "POST", Path: "/admin/v1/changes/" + strconv.FormatInt(id, 10) + "/revert"}, nil
		},
		Print: printWrite,
	})
}

// printChanges prints one line per change, then how to get the next page when there is one.
func printChanges(w io.Writer, body []byte) error {
	var ans struct {
		Changes    []core.Change `json:"changes"`
		NextCursor string        `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tWHEN\tKIND\tNAME\tVERSION\tACTOR\tREASON")
	for _, c := range ans.Changes {
		reason := c.Reason
		if c.RevertOf != nil {
			reason += fmt.Sprintf(" (revert of %d)", *c.RevertOf)
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%d\t%s\t%s\n", c.ID, c.CreatedAt.UTC().Format(time.RFC3339), c.Kind, c.Name,
			c.Version, c.Actor, reason)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		// Only the flag: the same command with its filters and --cursor asks for the next page.
		_, err := fmt.Fprintf(w, "next page: --cursor %s\n", ans.NextCursor)
		return err
	}
	return nil
}
