// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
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

	"github.com/Ken-Technology/bobr/internal/core"
)

// The dataset commands: a dataset of cases for an operation, its cases from a file or from production
// calls, a revert, and an export. A labels dataset (labels.<rubric>) is written only by the label queue
// and label import.

// exportLimit is the page size of bobr dataset export: the most cases one request answers.
const exportLimit = 5000

func init() {
	register(Command{
		Path:    []string{"dataset", "create"},
		Summary: "Create a dataset of cases for an operation; creating it again with the same settings changes nothing",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, like support-gold"},
			{Name: "op", Kind: ArgString, Help: "the operation the cases are for; required for a call dataset"},
			{Name: "subject", Kind: ArgString, Help: "call (the default), trace or session"},
			{Name: "description", Kind: ArgString, Help: "what the cases are, in a line"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			subject := v.String("subject")
			switch {
			case subject != "" && subject != core.SubjectCall && subject != core.SubjectTrace && subject != core.SubjectSession:
				return Request{}, fmt.Errorf("--subject takes call, trace or session")
			case (subject == "" || subject == core.SubjectCall) && v.String("op") == "":
				return Request{}, fmt.Errorf("--op is required for a call dataset")
			}
			body := map[string]string{"kind": core.DatasetCases, "operation": v.String("op"), "description": v.String("description")}
			if subject != "" {
				body["subject"] = subject
			}
			return Request{Method: "PUT", Path: datasetPath(v.String("name")), Body: body}, nil
		},
		Print: printDatasetCreate,
	})
	register(Command{
		Path: []string{"dataset", "add"},
		Summary: "Add cases to a dataset from a file of JSON lines, with --from-calls from the operation's production calls, " +
			"or with --from-traces from traces; a case whose id exists is replaced when it differs",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
			{Name: "file", Kind: ArgString, File: true, Help: "a file of cases, one JSON object per line"},
			{Name: "from-calls", Kind: ArgBool, Help: "make cases from production calls that kept a capture, never sensitive or zero-retention ones"},
			{Name: "op", Kind: ArgString, Help: "with --from-calls: the operation (default: the dataset's)"},
			{Name: "since", Kind: ArgString, Help: "with --from-calls (required unless --trace) or --from-traces (required with --where): calls or traces since this time: 7d or 24h ago, a date like 2026-10-01, or an RFC 3339 time"},
			{Name: "until", Kind: ArgString, Help: "with --from-calls or --from-traces: calls or traces before this time, in the forms of --since (default: now)"},
			{Name: "sample", Kind: ArgInt, Help: "with --from-calls or --from-traces: take this many, the same ones on every run, at most 10000 calls or 500 traces (default: every one found, up to that)"},
			{Name: "status", Kind: ArgString, Help: "with --from-calls: only calls with this status, like ok"},
			{Name: "variant", Kind: ArgString, Help: "with --from-calls: only calls of this variant"},
			{Name: "tenant", Kind: ArgString, Help: "with --from-calls: only calls of this tenant"},
			{Name: "experiment", Kind: ArgString, Help: "with --from-calls: only calls drawn for this A/B experiment"},
			{Name: "expected", Kind: ArgString, Help: "with --from-calls or --from-traces: recorded makes each recorded answer the case's expected answer too"},
			{Name: "trace", Kind: ArgList, Help: "a trace id; repeat it with --from-traces (--from-calls takes one: only the calls of that trace; a sensitive trace is refused)"},
			{Name: "trace-where", Kind: ArgString, Help: "with --from-calls: only the calls of the traces this trace filter matches, like name:support-bot; at most 1000 traces, sensitive ones skipped"},
			{Name: "from-traces", Kind: ArgBool, Help: "make one case of each trace, or of each session on a session dataset"},
			{Name: "where", Kind: ArgString, Help: "the trace filter that picks the traces, with --since; at most 1000 traces read"},
			{Name: "at", Kind: ArgString, Help: "with --file: date the cases at this RFC 3339 time, for history from another tool; an empty dataset is dated then too. Needs an admin key"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			fromCalls, fromTraces := v.Bool("from-calls"), v.Bool("from-traces")
			sources := 0
			for _, on := range []bool{v.Has("file"), fromCalls, fromTraces} {
				if on {
					sources++
				}
			}
			switch {
			case sources > 1:
				return Request{}, fmt.Errorf("give one of --file, --from-calls and --from-traces")
			case len(v.List("trace")) > 0 && !fromCalls && !fromTraces:
				return Request{}, fmt.Errorf("--trace goes with --from-calls or --from-traces")
			case v.String("trace-where") != "" && !fromCalls:
				return Request{}, fmt.Errorf("--trace-where goes with --from-calls")
			case v.String("where") != "" && !fromTraces:
				return Request{}, fmt.Errorf("--where goes with --from-traces")
			case v.String("at") != "" && (fromCalls || fromTraces):
				return Request{}, fmt.Errorf("--at goes with --file")
			case fromCalls:
				return fromCallsRequest(v, time.Now())
			case fromTraces:
				return fromTracesRequest(v, time.Now())
			case !v.Has("file"):
				return Request{}, fmt.Errorf("--file, --from-calls or --from-traces is required")
			}
			for _, f := range fromCallsFlags {
				if x, ok := v[f]; ok && x != "" {
					return Request{}, fmt.Errorf("--%s needs --from-calls", f)
				}
			}
			cases, err := caseLines(v.String("file"))
			if err != nil {
				return Request{}, err
			}
			req := Request{Method: "POST", Path: datasetPath(v.String("name")) + "/cases", Body: cases}
			if at := v.String("at"); at != "" {
				if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
					return Request{}, fmt.Errorf("--at must be an RFC 3339 time, like 2025-03-01T10:00:00Z")
				}
				req.Query = url.Values{"at": {at}}
			}
			return req, nil
		},
		Print: printDatasetAdd,
	})
	register(Command{
		Path:    []string{"dataset", "revert"},
		Summary: "Put a dataset's cases back as they were at a time; with no --to, undo its newest write",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
			{Name: "to", Kind: ArgString, Help: "the time to go back to: 7d or 24h ago, a date like 2026-10-01, or an RFC 3339 time (default: just before the newest write)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			body := map[string]string{}
			if v.String("to") != "" {
				to, err := agoTime("to", v.String("to"), time.Now())
				if err != nil {
					return Request{}, err
				}
				body["to"] = to
			}
			return Request{Method: "POST", Path: datasetPath(v.String("name")) + "/revert", Body: body}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var c core.CaseCounts
			if err := json.Unmarshal(body, &c); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "added %d, changed %d, removed %d, unchanged %d\nnext: bobr dataset show <name>\n",
				c.Added, c.Changed, c.Removed, c.Unchanged)
			return err
		},
	})
	register(Command{
		Path:    []string{"dataset", "rename"},
		Summary: "Rename a dataset; its cases, runs and history move with it, and every suite that names it follows",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "dataset name, from bobr dataset list"},
			{Name: "to", Kind: ArgString, Positional: true, Required: true, Help: "the dataset's new name"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: datasetPath(v.String("name")) + "/rename", Body: map[string]string{"to": v.String("to")}}, nil
		},
		// The answer is the object rename's: printRename prints it, with the kind this command leaves out.
		PrintArgs: func(w io.Writer, v Values, body []byte) error {
			withKind := maps.Clone(v)
			withKind["kind"] = string(core.KindDataset)
			return printRename(w, withKind, body)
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
			if d.Subject != "" {
				fmt.Fprintf(tw, "subject\t%s\n", d.Subject)
			}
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

// fromCallsFlags are the flags of bobr dataset add that only --from-calls takes.
var fromCallsFlags = []string{"op", "since", "until", "sample", "status", "variant", "tenant", "experiment", "expected"}

// fromCallsRequest is bobr dataset add --from-calls: a POST to the dataset's from-calls route.
func fromCallsRequest(v Values, now time.Time) (Request, error) {
	trace := v.List("trace")
	switch {
	case len(trace) > 1:
		return Request{}, fmt.Errorf("--from-calls takes one --trace")
	case v.String("since") == "" && len(trace) == 0:
		return Request{}, fmt.Errorf("--since is required with --from-calls, unless --trace is given")
	}
	body := map[string]any{}
	if len(trace) == 1 {
		body["trace"] = trace[0]
	}
	for flag, key := range map[string]string{"op": "operation", "status": "status", "variant": "variant", "tenant": "tenant",
		"experiment": "experiment", "expected": "expected", "trace-where": "trace_where"} {
		if s := v.String(flag); s != "" {
			body[key] = s
		}
	}
	for _, flag := range []string{"since", "until"} {
		if v.String(flag) != "" {
			t, err := agoTime(flag, v.String(flag), now)
			if err != nil {
				return Request{}, err
			}
			body[flag] = t
		}
	}
	if v.Has("sample") {
		body["sample"] = v.Int("sample")
	}
	return Request{Method: "POST", Path: datasetPath(v.String("name")) + "/from-calls", Body: body}, nil
}

// fromTracesRequest is bobr dataset add --from-traces: a POST to the dataset's from-traces route.
func fromTracesRequest(v Values, now time.Time) (Request, error) {
	for _, f := range []string{"op", "status", "variant", "tenant", "experiment"} {
		if v.String(f) != "" {
			return Request{}, fmt.Errorf("--%s goes with --from-calls", f)
		}
	}
	if v.String("where") != "" && v.String("since") == "" {
		return Request{}, fmt.Errorf("--since is required with --where")
	}
	body := map[string]any{}
	if ids := v.List("trace"); len(ids) > 0 {
		body["trace_ids"] = ids
	}
	for flag, key := range map[string]string{"where": "where", "expected": "expected"} {
		if s := v.String(flag); s != "" {
			body[key] = s
		}
	}
	for _, flag := range []string{"since", "until"} {
		if v.String(flag) != "" {
			t, err := agoTime(flag, v.String(flag), now)
			if err != nil {
				return Request{}, err
			}
			body[flag] = t
		}
	}
	if v.Has("sample") {
		body["sample"] = v.Int("sample")
	}
	return Request{Method: "POST", Path: datasetPath(v.String("name")) + "/from-traces", Body: body}, nil
}

// agoTime turns a --since, --until or --to value into RFC 3339: <n>d is n days before now, a Go
// duration (24h, 90m) is that long before now, and a date or an RFC 3339 time is read by spendTime.
// Anything else is an error naming the flag.
func agoTime(flag, value string, now time.Time) (string, error) {
	if n, ok := strings.CutSuffix(value, "d"); ok {
		if days, err := strconv.Atoi(n); err == nil && days >= 0 {
			return now.AddDate(0, 0, -days).UTC().Format(time.RFC3339), nil
		}
	}
	if d, err := time.ParseDuration(value); err == nil && d >= 0 {
		return now.Add(-d).UTC().Format(time.RFC3339), nil
	}
	if t, err := spendTime(flag, value); err == nil {
		return t, nil
	}
	return "", fmt.Errorf("--%s must be a time ago like 7d, 24h or 90m, a date like 2026-10-01 or an RFC 3339 time like 2026-10-01T15:04:05Z, not %q",
		flag, value)
}

// printDatasetAdd prints bobr dataset add's answer: the case counts, and with --from-calls how the
// calls read became cases.
func printDatasetAdd(w io.Writer, body []byte) error {
	var ans struct {
		core.CaseCounts
		Calls                *int           `json:"calls"`
		SkippedNoCapture     int            `json:"skipped_no_capture"`
		SkippedZeroRetention int            `json:"skipped_zero_retention"`
		Sampled              int            `json:"sampled"`
		Capped               bool           `json:"capped"`
		SkippedSensitive     int            `json:"skipped_sensitive_traces"`
		Skipped              map[string]int `json:"skipped"` // --from-traces: the traces or sessions skipped by reason
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "added %d, changed %d, unchanged %d\n", ans.Added, ans.Changed, ans.Unchanged); err != nil {
		return err
	}
	if len(ans.Skipped) > 0 {
		var parts []string
		for _, reason := range slices.Sorted(maps.Keys(ans.Skipped)) {
			parts = append(parts, fmt.Sprintf("%s %d", reason, ans.Skipped[reason]))
		}
		if _, err := fmt.Fprintf(w, "skipped: %s\n", strings.Join(parts, ", ")); err != nil {
			return err
		}
	}
	if ans.Calls != nil {
		if _, err := fmt.Fprintf(w, "calls read %d: %d made cases, %d skipped with no capture, %d skipped for zero retention\n",
			*ans.Calls, ans.Sampled, ans.SkippedNoCapture, ans.SkippedZeroRetention); err != nil {
			return err
		}
		if ans.SkippedSensitive > 0 {
			if _, err := fmt.Fprintf(w, "%d sensitive traces skipped: no case is made from them\n", ans.SkippedSensitive); err != nil {
				return err
			}
		}
		if ans.Capped {
			if _, err := fmt.Fprintln(w, "the read stopped at 100000 rows or 1000 traces: narrow --since and --until to read the rest"); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintln(w, "next: bobr dataset show <name>")
	return err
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
	if s := ans.Dataset.Subject; s == core.SubjectTrace || s == core.SubjectSession { // a trace dataset takes no file
		_, err = fmt.Fprintf(w, "next: bobr dataset add %s --from-traces --where 'tag:vip' --since 24h\n", name)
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
