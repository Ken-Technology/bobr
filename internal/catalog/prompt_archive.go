// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The prompt archive in `bobr prompt list --archived` and `bobr prompt history <name> --archived`.

// promptArchiveListRequest is prompt list --archived: GET /admin/v1/prompts/archive.
func promptArchiveListRequest(v Values) (Request, error) {
	switch {
	case !v.Bool("archived"):
		return Request{}, errors.New("--tenant, --limit and --cursor need --archived")
	case v.Has("label") || v.Has("tag"):
		return Request{}, errors.New("--label and --tag filter the registry, not the archive")
	}
	q := url.Values{}
	for _, k := range []string{"tenant", "prefix", "cursor"} {
		if v.Has(k) {
			q.Set(k, v.String(k))
		}
	}
	if v.Has("limit") {
		q.Set("limit", strconv.Itoa(v.Int("limit")))
	}
	return Request{Method: "GET", Path: "/admin/v1/prompts/archive", Query: q}, nil
}

// promptArchiveHistoryRequest is prompt history --archived: GET /admin/v1/prompts/archive/{name}/versions.
func promptArchiveHistoryRequest(v Values) (Request, error) {
	switch {
	case !v.Bool("archived"):
		return Request{}, errors.New("--tenant and --after need --archived")
	case v.Has("before"):
		return Request{}, errors.New("--before pages the registry's history; the archive's pages with --after")
	}
	q := url.Values{}
	if v.Has("tenant") {
		q.Set("tenant", v.String("tenant"))
	}
	for _, k := range []string{"after", "limit"} {
		if v.Has(k) {
			q.Set(k, strconv.Itoa(v.Int(k)))
		}
	}
	return Request{Method: "GET", Path: "/admin/v1/prompts/archive/" + url.PathEscape(v.String("name")) + "/versions", Query: q}, nil
}

// printPromptListArgs prints the archive's page under --archived; otherwise the registry's list and, when the archive
// holds any prompt, a line that counts it.
func printPromptListArgs(w io.Writer, v Values, body []byte) error {
	if v.Bool("archived") {
		return printPromptArchiveList(w, body)
	}
	if err := printPromptList(w, body); err != nil {
		return err
	}
	var a struct {
		Archived core.PromptArchiveCount `json:"archived"`
	}
	if err := json.Unmarshal(body, &a); err != nil || a.Archived.Prompts == 0 {
		return err
	}
	_, err := fmt.Fprintf(w, "and %s in %s: bobr prompt list --archived\n", plural(int(a.Archived.Prompts), "archived prompt"),
		plural(int(a.Archived.Tenants), "tenant"))
	return err
}

// printPromptHistoryArgs prints the archived versions under --archived, the registry's history otherwise.
func printPromptHistoryArgs(w io.Writer, v Values, body []byte) error {
	if v.Bool("archived") {
		return printPromptArchiveHistory(w, body)
	}
	return printPromptHistory(w, body)
}

// printPromptArchiveList prints PromptArchivePage as TENANT NAME VERSIONS OLDEST NEWEST SOURCE ("-" for none), then
// the counts and "more: --cursor <c>" when another page follows; an empty page prints "no archived prompts".
func printPromptArchiveList(w io.Writer, body []byte) error {
	var a struct {
		Prompts    []core.ArchivedPromptSummary `json:"prompts"`
		Total      int64                        `json:"total"`
		Tenants    int64                        `json:"tenants"`
		NextCursor string                       `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	if len(a.Prompts) == 0 {
		_, err := fmt.Fprintln(w, "no archived prompts")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TENANT\tNAME\tVERSIONS\tOLDEST\tNEWEST\tSOURCE")
	for _, p := range a.Prompts {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\n", orDash(p.Tenant), p.Name, p.Versions, p.OldestAt.UTC().Format(time.DateOnly),
			p.NewestAt.UTC().Format(time.DateOnly), orDash(p.Source))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s in %s, read only\n", plural(int(a.Total), "archived prompt"), plural(int(a.Tenants), "tenant"))
	if a.NextCursor != "" {
		_, err := fmt.Fprintf(w, "more: --cursor %s\n", a.NextCursor)
		return err
	}
	return nil
}

// printPromptArchiveHistory prints ArchivedPromptVersionList as VERSION WHEN (origin_at, UTC, to the minute) BY SOURCE
// EXTERNAL ID, then "more: --after <v>" when another page follows. No versions prints "no versions".
func printPromptArchiveHistory(w io.Writer, body []byte) error {
	var a struct {
		Versions  []core.ArchivedPromptVersion `json:"versions"`
		NextAfter int64                        `json:"next_after"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	if len(a.Versions) == 0 {
		_, err := fmt.Fprintln(w, "no versions")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VERSION\tWHEN\tBY\tSOURCE\tEXTERNAL ID")
	for _, v := range a.Versions {
		fmt.Fprintf(tw, "v%d\t%s\t%s\t%s\t%s\n", v.Version, v.OriginAt.UTC().Format("2006-01-02 15:04"), orDash(v.OriginBy),
			orDash(v.Source), v.ExternalID)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if a.NextAfter > 0 {
		_, err := fmt.Fprintf(w, "more: --after %d\n", a.NextAfter)
		return err
	}
	return nil
}
