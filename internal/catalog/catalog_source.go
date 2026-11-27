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
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "source", "list"},
		Summary: "List the catalog's sources, their settings and how their last runs went",
		Build: func(Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/catalog/sources"}, nil
		},
		Print: printSourceList,
	})
	for _, on := range []bool{true, false} {
		verb, word := "enable", "on"
		if !on {
			verb, word = "disable", "off"
		}
		register(Command{
			Path: []string{"catalog", "source", verb},
			Summary: "Turn a catalog source " + word + " for every project on the server; needs the admin role in the catalog " +
				"admin project",
			Args: []Arg{
				{Name: "name", Kind: ArgString, Positional: true, Required: true,
					Help: "the source: a built-in one (modelsdev, litellm, openrouter, vercel, vendors) or a file source's name"},
			},
			Write: true,
			Build: func(v Values) (Request, error) {
				return Request{Method: "PUT", Path: "/admin/v1/catalog/sources/" + url.PathEscape(v.String("name")),
					Body: map[string]bool{"enabled": on}}, nil
			},
			Print: printWrite,
		})
	}
	register(Command{
		Path:    []string{"catalog", "runs"},
		Summary: "List the catalog's runs, newest first: the server's sources and this project's vendor lists",
		Args: []Arg{
			{Name: "source", Kind: ArgString, Help: "only this source's runs"},
			{Name: "limit", Kind: ArgInt, Help: "runs per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page, as the last page printed it"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"source", "cursor"} {
				if s := strings.TrimSpace(v.String(k)); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/runs", Query: q}, nil
		},
		Print: printRuns,
	})
}

// sourceInfo is one source as GET /admin/v1/catalog/sources answers it (CatalogSourceInfo).
type sourceInfo struct {
	Name         string           `json:"name"`
	Kind         string           `json:"kind"`
	Location     string           `json:"location"`
	Enabled      bool             `json:"enabled"`
	EverySeconds int              `json:"every_seconds"`
	BuiltIn      bool             `json:"built_in"`
	State        core.SourceState `json:"state"`
	LastStatus   string           `json:"last_status"`
	Skipped      string           `json:"skipped"`
}

// everyText is an interval in seconds as a short duration: 6h, 10m, 90s.
func everyText(seconds int) string {
	switch {
	case seconds <= 0:
		return "-"
	case seconds%3600 == 0:
		return strconv.Itoa(seconds/3600) + "h"
	case seconds%60 == 0:
		return strconv.Itoa(seconds/60) + "m"
	}
	return strconv.Itoa(seconds) + "s"
}

// minuteUTC is t as "2026-11-23 14:05 UTC", or "-" when it is zero.
func minuteUTC(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format("2006-01-02 15:04") + " UTC"
}

// printSourceList prints one line per source: its name, kind, on or off, interval, whether it is built in, why
// it does not run, how its last run ended (guarded: it wrote nothing), its last good run and its failures in a row.
func printSourceList(w io.Writer, body []byte) error {
	var ans struct {
		Sources []sourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Sources) == 0 {
		_, err := fmt.Fprintln(w, "no catalog sources")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tON\tEVERY\tBUILT-IN\tSKIPPED\tLAST RUN\tLAST GOOD\tFAILURES")
	for _, s := range ans.Sources {
		on, builtIn := "off", "-"
		if s.Enabled {
			on = "on"
		}
		if s.BuiltIn {
			builtIn = "built-in"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\n", s.Name, s.Kind, on, everyText(s.EverySeconds), builtIn, dash(s.Skipped),
			dash(s.LastStatus), minuteUTC(s.State.LastOKAt), s.State.Failures)
	}
	return tw.Flush()
}

// maxRunError is the most characters of a run's error the runs list prints.
const maxRunError = 80

// printRuns prints one line per run: id, source, project (server for a server source), status, start, the counts
// that are not 0, and the error cut to 80 characters; then the cursor of the next page when there is one.
func printRuns(w io.Writer, body []byte) error {
	var ans struct {
		Runs       []core.CatalogRun `json:"runs"`
		NextCursor string            `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Runs) == 0 {
		_, err := fmt.Fprintln(w, "no catalog runs")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSOURCE\tPROJECT\tSTATUS\tSTARTED\tCOUNTS\tERROR")
	for _, r := range ans.Runs {
		project := r.Project
		if project == "" {
			project = "server"
		}
		var counts []string
		for _, k := range slices.Sorted(maps.Keys(r.Counts)) {
			if n := r.Counts[k]; n != 0 {
				counts = append(counts, fmt.Sprintf("%s %d", k, n))
			}
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Source, project, r.Status, minuteUTC(r.StartedAt),
			dash(strings.Join(counts, ", ")), dash(cutRunes(oneLine(r.Error), maxRunError)))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintln(w, "next: --cursor "+ans.NextCursor)
		return err
	}
	return nil
}

// oneLine is s with each run of white space, line breaks too, made one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cutRunes is s cut to n characters, the cut marked with "...".
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-3]) + "..."
}
