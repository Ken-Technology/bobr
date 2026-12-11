// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The eval imports and the export: bobr eval import, bobr eval export and bobr label import. A file is sent
// in base64, so a binary file arrives whole. None is a Write: these routes are not audited registry writes.

// importAnswer is ImportResult.
type importAnswer struct {
	Runs     []core.EvalRun `json:"runs"`
	Results  int            `json:"results"`
	Scores   int            `json:"scores"`
	Labels   int            `json:"labels"`
	Examples int            `json:"examples"`
	Skipped  []string       `json:"skipped"`
}

// importBody is the ImportRequest of a file, with the mapping when it is not "".
func importBody(file, mapping string) map[string]string {
	body := map[string]string{"file": base64.StdEncoding.EncodeToString([]byte(file)), "encoding": "base64"}
	if mapping != "" {
		body["map"] = mapping
	}
	return body
}

func init() {
	register(Command{
		Path:    []string{"eval", "import"},
		Summary: "Import eval results from a file as runs of kind import; their scores never decide a gate",
		Args: []Arg{
			{Name: "format", Kind: ArgString, Required: true, Help: "the file's format: bobr (bobr eval export) or json (any JSON results file, with --map)"},
			{Name: "file", Kind: ArgString, Required: true, File: true, Help: "the results file, or - for standard input"},
			{Name: "map", Kind: ArgString, File: true, Help: "the mapping YAML of the json format: where each field of a result is"},
			{Name: "at", Kind: ArgString, Help: "when the runs were made, an RFC 3339 time; needs an admin key (default: the file's run_at, else now)"},
			{Name: "by", Kind: ArgString, Help: "who made the runs; needs an admin key (default: the file's run_by, else your key)"},
			{Name: "external-id", Kind: ArgString, Help: "the runs' id in the tool they come from, unique across the project's tenants: a run bobr already holds by that id is skipped, or refused when it has another tenant"},
			{Name: "tenant", Kind: ArgString, Help: "the tenant the runs belong to; needs an admin key (default: the file's run_tenant, else none)"},
		},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			body := importBody(v.String("file"), v.String("map"))
			if at := v.String("at"); at != "" {
				if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
					return Request{}, fmt.Errorf("--at must be an RFC 3339 time, like 2025-03-01T10:00:00Z")
				}
				body["at"] = at
			}
			if by := v.String("by"); by != "" {
				body["by"] = by
			}
			if id := v.String("external-id"); id != "" {
				body["external_id"] = id
			}
			if tenant := v.String("tenant"); tenant != "" {
				body["tenant"] = tenant
			}
			return Request{Method: "POST", Path: "/admin/v1/eval/import", Query: url.Values{"format": {v.String("format")}}, Body: body}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans importAnswer
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "imported %d runs, %d results, %d scores\n", len(ans.Runs), ans.Results, ans.Scores); err != nil {
				return err
			}
			if len(ans.Skipped) > 0 {
				if _, err := fmt.Fprintf(w, "skipped %d runs imported before: %s\n", len(ans.Skipped), strings.Join(ans.Skipped, ", ")); err != nil {
					return err
				}
			}
			for _, r := range ans.Runs {
				var names []string
				n := 0
				for _, c := range r.Candidates {
					names = append(names, c.Raw)
				}
				if r.Summary != nil {
					for _, c := range r.Summary.Candidates {
						n += c.N
					}
				}
				if _, err := fmt.Fprintf(w, "%s  %s  %d results\n", r.ID, strings.Join(names, ","), n); err != nil {
					return err
				}
			}
			if len(ans.Runs) == 0 {
				return nil
			}
			_, err := fmt.Fprintf(w, "next: bobr eval show %s\n", ans.Runs[0].ID)
			return err
		},
	})
	register(Command{
		Path:    []string{"eval", "export"},
		Summary: "Print an eval run, its cases and its results as JSON lines, the file bobr eval import --format bobr reads",
		Args:    []Arg{{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"), "export"), Header: map[string]string{"Accept": "application/json"}}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var lines []json.RawMessage
			if err := json.Unmarshal(body, &lines); err != nil {
				return err
			}
			for _, l := range lines {
				var line bytes.Buffer
				if err := json.Compact(&line, l); err != nil {
					return err
				}
				line.WriteByte('\n')
				if _, err := w.Write(line.Bytes()); err != nil {
					return err
				}
			}
			return nil
		},
	})
	register(Command{
		Path:    []string{"label", "import"},
		Summary: "Import people's labels from a CSV or NDJSON file as scores on calls and labelled examples; needs an admin key",
		Args: []Arg{
			{Name: "file", Kind: ArgString, Required: true, File: true, Help: "the labels file, or - for standard input"},
			{Name: "format", Kind: ArgString, Default: "csv", Help: "the file's format: csv (a header row; subject, rubric and labeler columns) or ndjson"},
		},
		Mutates: true,
		CLIOnly: true, // labels come only from people: no agent imports them through MCP
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/eval/labels/import", Query: url.Values{"format": {v.String("format")}},
				Body: importBody(v.String("file"), "")}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans importAnswer
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "imported %d labels: %d scores on calls, %d examples\nnext: bobr dataset list\n", ans.Labels, ans.Scores, ans.Examples)
			return err
		},
	})
}
