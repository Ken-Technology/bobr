// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"notice", "list"},
		Summary: "List the project's notices, newest first: family moves, price changes and the rest, with their delivery",
		Args: []Arg{
			{Name: "type", Kind: ArgString, Help: "only notices of this type, such as family.moved"},
			{Name: "since", Kind: ArgString, Help: "only notices made at or after this RFC 3339 time, like 2026-01-02T15:04:05Z"},
			{Name: "limit", Kind: ArgInt, Help: "notices per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the cursor a previous page printed, for the next page"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"type", "since", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/notices", Query: q}, nil
		},
		Print: printNotices,
	})
	register(Command{
		Path:    []string{"notice", "show"},
		Summary: "Show one notice: its text and its delivery to each channel",
		Args: []Arg{
			{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the id of the notice, from bobr notice list"},
		},
		Build: func(v Values) (Request, error) {
			id, err := strconv.ParseInt(v.String("id"), 10, 64)
			if err != nil || id < 1 {
				return Request{}, fmt.Errorf("the notice id must be a positive number, not %q", v.String("id"))
			}
			return Request{Method: "GET", Path: "/admin/v1/notices/" + strconv.FormatInt(id, 10)}, nil
		},
		Print: printNotice,
	})
}

// printNotices prints one line per notice, then how to get the next page when there is one.
func printNotices(w io.Writer, body []byte) error {
	var ans struct {
		Notices    []core.Notice `json:"notices"`
		NextCursor string        `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tWHEN\tTYPE\tSUBJECT\tDELIVERY")
	for _, n := range ans.Notices {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", n.ID, n.CreatedAt.UTC().Format(time.RFC3339), n.Type, n.Subject, n.Delivery)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintf(w, "next: --cursor %s\n", ans.NextCursor)
		return err
	}
	return nil
}

// printNotice prints the notice's text, a blank line, its delivery, then one line per channel, sorted.
func printNotice(w io.Writer, body []byte) error {
	var n core.Notice
	if err := json.Unmarshal(body, &n); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s\n\ndelivery: %s\n", n.Text, n.Delivery)
	channels := make([]string, 0, len(n.Deliveries))
	for ch := range n.Deliveries {
		channels = append(channels, ch)
	}
	slices.Sort(channels)
	for _, ch := range channels {
		d := n.Deliveries[ch]
		line := fmt.Sprintf("%s: %s, %d attempt", ch, d.State, d.Attempts)
		if d.Attempts != 1 {
			line += "s"
		}
		if d.LastError != "" {
			line += ": " + d.LastError
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}
