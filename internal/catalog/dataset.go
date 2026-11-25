// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The dataset commands: a dataset of cases for an operation, its cases from a file, and an export.
// A labels dataset (labels.<rubric>) is written only by the label queue and label import.

// exportLimit is the page size of bobr dataset export: the most cases one request answers.
const exportLimit = 5000

func init() {
	register(Command{
		Path:    []string{"dataset", "create"},
		Summary: "Create a dataset of cases for an operation; creating it again with the same settings changes nothing",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, like support-gold"},
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation the cases are for"},
			{Name: "description", Kind: ArgString, Help: "what the cases are, in a line"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "PUT", Path: datasetPath(v.String("name")), Body: map[string]string{
				"kind": core.DatasetCases, "operation": v.String("op"), "description": v.String("description"),
			}}, nil
		},
		Print: printDatasetCreate,
	})
	register(Command{
		Path:    []string{"dataset", "add"},
		Summary: "Add cases to a dataset from a file of JSON lines; a case whose id exists is replaced when it differs",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
			{Name: "file", Kind: ArgString, File: true, Help: "a file of cases, one JSON object per line"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			if !v.Has("file") {
				return Request{}, fmt.Errorf("--file is required")
			}
			cases, err := caseLines(v.String("file"))
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "POST", Path: datasetPath(v.String("name")) + "/cases", Body: cases}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var c core.CaseCounts
			if err := json.Unmarshal(body, &c); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "added %d, changed %d, unchanged %d\nnext: bobr dataset show <name>\n", c.Added, c.Changed, c.Unchanged)
			return err
		},
	})
	register(Command{
		Path:    []string{"dataset", "show"},
		Summary: "Show a dataset and how many of its cases are on the dev and the held-out side",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: datasetPath(v.String("name"))}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var d core.Dataset
			if err := json.Unmarshal(body, &d); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintf(tw, "name\t%s\n", d.Name)
			fmt.Fprintf(tw, "kind\t%s\n", d.Kind)
			if d.Operation != "" {
				fmt.Fprintf(tw, "operation\t%s\n", d.Operation)
			}
			if d.Rubric != "" {
				fmt.Fprintf(tw, "rubric\t%s\n", d.Rubric)
			}
			if d.Description != "" {
				fmt.Fprintf(tw, "description\t%s\n", d.Description)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "cases %d (dev %d, held out %d)\nnext: bobr dataset export %s\n", d.Cases, d.Dev, d.Holdout, d.Name)
			return err
		},
	})
	register(Command{
		Path:    []string{"dataset", "list"},
		Summary: "List the project's datasets with their counts of cases by side",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/eval/datasets"}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Datasets []core.Dataset `json:"datasets"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tKIND\tOPERATION\tCASES\tDEV\tHOLDOUT")
			for _, d := range ans.Datasets {
				op := d.Operation
				if op == "" {
					op = "-"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\n", d.Name, d.Kind, op, d.Cases, d.Dev, d.Holdout)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			_, err := fmt.Fprintln(w, "next: bobr dataset show <name>")
			return err
		},
	})
	register(Command{
		Path:    []string{"dataset", "rm"},
		Summary: "Delete a dataset; its cases stay in its history",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: datasetPath(v.String("name"))}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			return printDatasetChange(w, body, "dataset %s deleted", "dry run: dataset %s would be deleted; nothing was written")
		},
	})
	register(Command{
		Path:    []string{"dataset", "rm-case"},
		Summary: "Delete one case from a dataset; it stays in the dataset's history",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
			{Name: "case", Kind: ArgString, Positional: true, Required: true, Help: "case id, from bobr dataset export"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: datasetPath(v.String("name")) + "/cases/" + url.PathEscape(v.String("case"))}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			return printDatasetChange(w, body, "case deleted from dataset %s", "dry run: a case of dataset %s would be deleted; nothing was written")
		},
	})
	register(Command{
		Path:    []string{"dataset", "export"},
		Summary: "Print a dataset's cases as JSON lines: dev cases only, unless --include-holdout",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
			{Name: "include-holdout", Kind: ArgBool, Help: "print the held-out cases too; needs an admin key or a signed-in person"},
			{Name: "as-of", Kind: ArgString, Help: "the cases as they were at this RFC 3339 time"},
			{Name: "cursor", Kind: ArgString, Help: "print the cases after this case id, for a dataset of more than 5000 cases"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"limit": {fmt.Sprint(exportLimit)}}
			if v.Bool("include-holdout") {
				q.Set("include_holdout", "true")
			}
			if s := v.String("as-of"); s != "" {
				q.Set("as_of", s)
			}
			if s := v.String("cursor"); s != "" {
				q.Set("cursor", s)
			}
			return Request{Method: "GET", Path: datasetPath(v.String("name")) + "/cases", Query: q}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Cases      []json.RawMessage `json:"cases"`
				NextCursor string            `json:"next_cursor"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			for _, c := range ans.Cases {
				var line bytes.Buffer
				if err := json.Compact(&line, c); err != nil {
					return err
				}
				line.WriteByte('\n')
				if _, err := w.Write(line.Bytes()); err != nil {
					return err
				}
			}
			if ans.NextCursor != "" {
				return fmt.Errorf("the dataset has more than %d cases: run it again with --cursor %s and append", exportLimit, ans.NextCursor)
			}
			return nil
		},
	})
}

// datasetPath is the path of one dataset.
func datasetPath(name string) string {
	return "/admin/v1/eval/datasets/" + url.PathEscape(name)
}

// caseLines is a file of cases as the JSON array putCases takes: each non-blank line, as it is.
func caseLines(file string) ([]json.RawMessage, error) {
	cases := []json.RawMessage{}
	for i, line := range strings.Split(file, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			return nil, fmt.Errorf("line %d is not JSON", i+1)
		}
		cases = append(cases, json.RawMessage(line))
	}
	return cases, nil
}

// printDatasetCreate prints putDataset's answer: {"dataset": ..., "change": ...}, the change null when
// the dataset existed with the same settings and ID 0 on a dry run.
func printDatasetCreate(w io.Writer, body []byte) error {
	var ans struct {
		Dataset core.Dataset `json:"dataset"`
		Change  *core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	name := ans.Dataset.Name
	var err error
	switch {
	case ans.Change == nil:
		_, err = fmt.Fprintf(w, "dataset %s exists, unchanged\n", name)
	case ans.Change.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: dataset %s would be created; nothing was written\n", name)
	default:
		_, err = fmt.Fprintf(w, "dataset %s created\n", name)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "next: bobr dataset add %s --file cases.jsonl\n", name)
	return err
}

// printDatasetChange prints the answer of a dataset delete: {"change": ...}, with ID 0 on a dry run.
// done and dry each take the dataset's name.
func printDatasetChange(w io.Writer, body []byte, done, dry string) error {
	var ans struct {
		Change *core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if ans.Change == nil {
		return fmt.Errorf("the answer holds no change")
	}
	format := done
	if ans.Change.ID == 0 {
		format = dry
	}
	_, err := fmt.Fprintf(w, format+"\n", ans.Change.Name)
	return err
}
