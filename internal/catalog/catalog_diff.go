// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// diffValueMax is the most characters a printed value keeps.
const diffValueMax = 120

// diffLimitDefault is --limit's default. A run's changes come whole, so with --run only the default is taken:
// the command cannot tell a typed 50 from the default.
const diffLimitDefault = 50

func init() {
	register(Command{
		Path:    []string{"catalog", "diff"},
		Summary: "Show what changed in the catalog: each field a run changed, newest first",
		Args: []Arg{
			{Name: "since", Kind: ArgString, Help: "a run id or an RFC 3339 time; default 7 days ago"},
			{Name: "run", Kind: ArgInt, Help: "show one run's changes instead"},
			{Name: "limit", Kind: ArgInt, Default: strconv.Itoa(diffLimitDefault), Help: "1 to 500"},
		},
		Build: func(v Values) (Request, error) {
			if v.Has("run") {
				if v.Has("since") {
					return Request{}, errors.New("use --run or --since, not both")
				}
				if v.Has("limit") && v.Int("limit") != diffLimitDefault {
					return Request{}, errors.New("--limit applies to --since, not to --run")
				}
				return Request{Method: "GET", Path: "/admin/v1/catalog/runs/" + strconv.Itoa(v.Int("run"))}, nil
			}
			since := v.String("since")
			if !v.Has("since") {
				since = time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339)
			}
			q := url.Values{"since": {since}}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/diff", Query: q}, nil
		},
		Print: printCatalogDiff,
	})
}

// printCatalogDiff prints one line per change, "run <id>  <subject>  <field>  <before> -> <after>", or "added"
// for a row the run created. It reads the diff route's answer and the run route's, whose changes are under
// diff.
func printCatalogDiff(w io.Writer, body []byte) error {
	var ans struct {
		Changes []core.CatalogChange `json:"changes"`
		Diff    *core.CatalogDiff    `json:"diff"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	changes := ans.Changes
	if ans.Diff != nil {
		changes = ans.Diff.Changes
	}
	if len(changes) == 0 {
		_, err := fmt.Fprintln(w, "No catalog changes.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range changes {
		if c.Field == "*" {
			fmt.Fprintf(tw, "run %d\t%s\tadded\n", c.RunID, diffText(c.Subject))
			continue
		}
		fmt.Fprintf(tw, "run %d\t%s\t%s\t%s -> %s\n", c.RunID, diffText(c.Subject), diffText(c.Field), diffValue(c.Before), diffValue(c.After))
	}
	return tw.Flush()
}

// diffValue is a history value as plain text: compact JSON, a string without its quotes, an empty string as "".
func diffValue(raw json.RawMessage) string {
	var s string
	var buf bytes.Buffer
	switch {
	case len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null":
		return "null"
	case json.Unmarshal(raw, &s) == nil:
		if s == "" {
			return `""`
		}
		return diffText(s)
	case json.Compact(&buf, raw) == nil:
		return diffText(buf.String())
	}
	return diffText(string(raw))
}

// diffText is fetched text made safe to print: control and format characters, line and paragraph separators
// and invalid UTF-8 become "?", and text longer than 120 characters is cut to 120, ending in "...".
func diffText(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(text, "?"))
	if utf8.RuneCountInString(text) > diffValueMax {
		text = string([]rune(text)[:diffValueMax-3]) + "..."
	}
	return text
}
