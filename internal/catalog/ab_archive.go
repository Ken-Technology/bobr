// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"ab", "archive", "list"},
		Summary: "List archived experiments, imported to read: newest first, with their readout and assignment counts",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Help: "only this tenant's experiments"},
			{Name: "kind", Kind: ArgString, Help: "only experiments of this kind"},
			{Name: "limit", Kind: ArgInt, Help: "how many, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page: the cursor the page before printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"tenant", "kind", "cursor"} {
				if v.Has(k) {
					q.Set(k, v.String(k))
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			req := Request{Method: "GET", Path: "/admin/v1/ab/archive"}
			if len(q) > 0 {
				req.Query = q
			}
			return req, nil
		},
		Print: printABArchiveList,
	})
	register(Command{
		Path:    []string{"ab", "archive", "show"},
		Summary: "Show one archived experiment: its fields, its arms with their assignments, and a page of its readouts, oldest first",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "archived experiment name"},
			{Name: "after", Kind: ArgString, Help: "the next page of readouts: the next_after the page before gave"},
		},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "GET", Path: "/admin/v1/ab/archive/" + url.PathEscape(v.String("name"))}
			if v.Has("after") {
				req.Query = url.Values{"after": {v.String("after")}}
			}
			return req, nil
		},
		PrintArgs: printABArchiveShow,
	})
}

// printABArchiveList prints NAME TENANT KIND STATUS ARMS READOUTS ASSIGNMENTS STARTED (started_at, else origin_at, as
// a date), then "<shown> of <total> archived experiments; read-only" and "more: --cursor <c>" when there is more.
func printABArchiveList(w io.Writer, body []byte) error {
	var p core.ABArchivePage
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	if len(p.Experiments) == 0 {
		_, err := fmt.Fprintln(w, "no archived experiments")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTENANT\tKIND\tSTATUS\tARMS\tREADOUTS\tASSIGNMENTS\tSTARTED")
	for _, e := range p.Experiments {
		started := e.OriginAt
		if e.StartedAt != nil {
			started = *e.StartedAt
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\n", e.Name, cell(e.Tenant), cell(e.Kind), cell(e.Status), e.Arms, e.Readouts,
			e.Assignments, started.UTC().Format(time.DateOnly))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "%d of %d archived experiments; read-only\n", len(p.Experiments), p.Total)
	if p.NextCursor != "" {
		fmt.Fprintf(w, "more: --cursor %s\n", p.NextCursor)
	}
	return nil
}

// printABArchiveShow prints one archived experiment: its fields, each arm with its assignments, then a page of its
// readouts and "more: --after <c>" when more are stored.
func printABArchiveShow(w io.Writer, v Values, body []byte) error {
	var d core.ABArchiveDetail
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s (archived, read-only)\n", d.Name)
	when := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	for _, f := range [][2]string{{"tenant", d.Tenant}, {"kind", d.Kind}, {"title", d.Title}, {"hypothesis", d.Hypothesis},
		{"primary metric", d.PrimaryMetric}, {"status", d.Status}, {"decision", string(d.Decision)},
		{"started", when(d.StartedAt)}, {"ended", when(d.EndedAt)},
		{"origin", d.OriginAt.UTC().Format(time.RFC3339) + " by " + cell(d.OriginBy)},
		{"external id", d.ExternalID},
		{"imported", d.ImportedAt.UTC().Format(time.RFC3339) + " by " + d.ImportedBy}} {
		if f[1] != "" {
			fmt.Fprintf(w, "%-16s%s\n", f[0]+":", f[1])
		}
	}
	if len(d.Meta) > 0 && string(d.Meta) != "{}" {
		fmt.Fprintf(w, "%-16s%s\n", "meta:", d.Meta)
	}
	fmt.Fprintln(w, "arms:")
	named := map[string]bool{}
	for _, arm := range d.Arms {
		named[arm.Name] = true
		control := ""
		if arm.Control {
			control = " (control)"
		}
		fmt.Fprintf(w, "  %s%s: %d assignments\n", arm.Name, control, d.AssignmentsByArm[arm.Name])
	}
	for _, arm := range slices.Sorted(maps.Keys(d.AssignmentsByArm)) {
		if !named[arm] {
			fmt.Fprintf(w, "  %s (not an arm of the experiment): %d assignments\n", arm, d.AssignmentsByArm[arm])
		}
	}
	more := ""
	switch {
	case d.ReadoutsTruncated && !v.Has("after"):
		more = fmt.Sprintf(" (the oldest %d; more are stored)", len(d.Readouts))
	case d.ReadoutsTruncated:
		more = " (more are stored)"
	}
	fmt.Fprintf(w, "readouts: %d%s\n", len(d.Readouts), more)
	for _, r := range d.Readouts {
		fmt.Fprintf(w, "  %s %s\n", r.At.UTC().Format(time.RFC3339), r.Payload)
	}
	if d.NextAfter != "" {
		fmt.Fprintf(w, "more: --after %s\n", d.NextAfter)
	}
	return nil
}
