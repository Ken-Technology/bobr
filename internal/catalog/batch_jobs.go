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
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The batch job commands: one per job route. A job is not registry config, so none of them is an audited
// write and none has a dry run.

// batchRowsHelp is the help of a --rows argument.
const batchRowsHelp = "a JSONL file of rows, one JSON object per line ({\"custom_id\": ..., \"request\": ...} or " +
	"{\"custom_id\": ..., \"embed\": ...}), or - for standard input"

func init() {
	register(Command{
		Path:    []string{"batch", "create"},
		Summary: "Create a batch job: an operation, a deadline and up to 1000 rows",
		Mutates: true,
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation every row runs, like support.summarize"},
			{Name: "within", Kind: ArgString, Help: "the deadline, counted from the start: a duration from 5m to 168h, like 4h (default 24h); not with --deadline"},
			{Name: "deadline", Kind: ArgString, Help: "the deadline as an RFC 3339 time, 5 minutes to 168 hours ahead; not with --within"},
			{Name: "lanes", Kind: ArgString, Help: "the lanes rows may run on, comma-separated: batch,flex,sync (default all three)"},
			{Name: "escalate", Kind: ArgString, Help: "never or auto: auto moves the rows of a late vendor batch to a faster lane, within --max-cost (default never)"},
			{Name: "max-cost", Kind: ArgFloat, Help: "the most the job may spend, in USD; --escalate auto needs it"},
			{Name: "confidence", Kind: ArgFloat, Help: "the quantile a vendor's turnaround is read at, 0.5 to 0.999 (default 0.95)"},
			{Name: "open", Kind: ArgBool, Help: "keep taking rows after the start, until bobr batch close"},
			{Name: "min-chunk-rows", Kind: ArgInt, Help: "an open job's rows a vendor batch waits for (default 1000)"},
			{Name: "max-wait", Kind: ArgString, Help: "the longest an open job's oldest queued row waits, whole seconds as a duration like 300s (default 300s)"},
			{Name: "max-concurrency", Kind: ArgInt, Help: "the job's sync and flex rows at once (default 8)"},
			{Name: "rows", Kind: ArgString, File: true, Help: batchRowsHelp + "; at most 1000, add more with bobr batch add"},
			{Name: "idempotency-key", Kind: ArgString, Help: "a create repeated with the same key answers the first job instead of a new one"},
		},
		Build: buildBatchCreate,
	})
	register(Command{
		Path:    []string{"batch", "add"},
		Summary: "Add up to 10000 rows to a batch job that takes rows",
		Mutates: true,
		Args: []Arg{
			batchIDArg,
			{Name: "rows", Kind: ArgString, Required: true, File: true, Help: batchRowsHelp + "; at most 10000"},
		},
		Build: func(v Values) (Request, error) {
			rows, err := batchRows(v, core.BatchMaxAddRows)
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "POST", Path: batchJobPath(v, "rows"), Body: map[string]any{"rows": rows}}, nil
		},
	})
	register(Command{
		Path:    []string{"batch", "start"},
		Summary: "Start a batch job: its rows run from now, by its deadline",
		Args:    []Arg{batchIDArg},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: batchJobPath(v, "start")}, nil
		},
	})
	register(Command{
		Path:    []string{"batch", "close"},
		Summary: "Close an open batch job: it takes no more rows and ends once they are done",
		Args:    []Arg{batchIDArg},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: batchJobPath(v, "close")}, nil
		},
	})
	register(Command{
		Path:    []string{"batch", "cancel"},
		Summary: "Cancel a batch job: rows not done yet are canceled",
		// It drops the rows not done yet, so its MCP tool is destructive.
		Destructive: true,
		Args: []Arg{
			batchIDArg,
			{Name: "reason", Kind: ArgString, Help: "why the job is canceled; the job keeps it"},
		},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "POST", Path: batchJobPath(v, "cancel")}
			if v.Has("reason") {
				req.Body = map[string]string{"reason": v.String("reason")}
			}
			return req, nil
		},
	})
	register(Command{
		Path:    []string{"batch", "list"},
		Summary: "List batch jobs, newest first",
		Args: []Arg{
			{Name: "state", Kind: ArgString, Help: "only jobs in this state: draft, running, canceling, completed or canceled"},
			{Name: "operation", Kind: ArgString, Help: "only jobs of this operation"},
			{Name: "cursor", Kind: ArgString, Help: "the next_cursor of the page before"},
			{Name: "limit", Kind: ArgInt, Help: "jobs per page, 1 to 500 (default 50)"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/v1/batch/jobs", Query: batchQuery(v, "state", "operation", "cursor", "limit")}, nil
		},
		Print: printBatchJobs,
	})
	register(Command{
		Path:    []string{"batch", "show"},
		Summary: "Show a batch job: its state, row counts and cost",
		Args:    []Arg{batchIDArg},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: batchJobPath(v, "")}, nil
		},
	})
	register(Command{
		Path:    []string{"batch", "results"},
		Summary: "Show a batch job's results, row by row, in the order they were added",
		Args: []Arg{
			batchIDArg,
			{Name: "state", Kind: ArgString, Help: "only rows in this state: queued, running, succeeded, failed or canceled (default every ended row)"},
			{Name: "after", Kind: ArgString, Help: "the next_cursor of the page before"},
			{Name: "limit", Kind: ArgInt, Help: "rows per page, 1 to 1000 (default 1000)"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: batchJobPath(v, "results"), Query: batchQuery(v, "state", "after", "limit")}, nil
		},
	})
}

// batchIDArg is the job id every command on one job takes.
var batchIDArg = Arg{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the job id, as bobr batch create answers it"}

// batchJobPath is the path of the job v names, plus "/" and sub when sub is not "".
func batchJobPath(v Values, sub string) string {
	p := "/v1/batch/jobs/" + url.PathEscape(v.String("id"))
	if sub != "" {
		p += "/" + sub
	}
	return p
}

// batchQuery is a query of the arguments named that v holds, each under its own name; nil when there are none.
func batchQuery(v Values, names ...string) url.Values {
	var q url.Values
	for _, name := range names {
		if !v.Has(name) {
			continue
		}
		if q == nil {
			q = url.Values{}
		}
		if name == "limit" {
			q.Set(name, strconv.Itoa(v.Int(name)))
		} else {
			q.Set(name, v.String(name))
		}
	}
	return q
}

// buildBatchCreate is batch create's request: the spec keys given, the rows of --rows when given, and the
// idempotency key as its header.
func buildBatchCreate(v Values) (Request, error) {
	if v.Has("within") && v.Has("deadline") {
		return Request{}, errors.New("set --within or --deadline, not both")
	}
	spec := map[string]any{"operation": v.String("op")}
	for _, s := range []struct{ arg, key string }{{"within", "within"}, {"escalate", "escalate"}} {
		if v.Has(s.arg) {
			spec[s.key] = v.String(s.arg)
		}
	}
	if v.Has("deadline") {
		d := v.String("deadline")
		if _, err := time.Parse(time.RFC3339, d); err != nil {
			return Request{}, fmt.Errorf("--deadline %q is not an RFC 3339 time, like 2026-12-01T09:00:00Z", d)
		}
		spec["deadline"] = d
	}
	if v.Has("lanes") {
		var lanes []string
		for _, lane := range strings.Split(v.String("lanes"), ",") {
			if lane = strings.TrimSpace(lane); lane == "" {
				return Request{}, fmt.Errorf("--lanes %q holds an empty lane; give lanes like batch,flex,sync", v.String("lanes"))
			}
			lanes = append(lanes, lane)
		}
		spec["lanes"] = lanes
	}
	for _, f := range []struct{ arg, key string }{{"max-cost", "max_cost_usd"}, {"confidence", "confidence"}} {
		if v.Has(f.arg) {
			spec[f.key] = v.Float(f.arg)
		}
	}
	for _, n := range []struct{ arg, key string }{{"min-chunk-rows", "min_chunk_rows"}, {"max-concurrency", "max_concurrency"}} {
		if v.Has(n.arg) {
			spec[n.key] = v.Int(n.arg)
		}
	}
	if v.Has("open") {
		spec["open"] = v.Bool("open")
	}
	if v.Has("max-wait") {
		w := v.String("max-wait")
		d, err := time.ParseDuration(w)
		if err != nil || d < 0 || d%time.Second != 0 {
			return Request{}, fmt.Errorf("--max-wait %q is not a whole number of seconds as a duration, like 300s", w)
		}
		spec["max_wait_s"] = int(d / time.Second)
	}
	body := map[string]any{"spec": spec}
	if v.Has("rows") {
		rows, err := batchRows(v, core.BatchMaxCreateRows)
		if err != nil {
			return Request{}, err
		}
		body["rows"] = rows
	}
	req := Request{Method: "POST", Path: "/v1/batch/jobs", Body: body}
	if v.Has("idempotency-key") {
		req.Header = map[string]string{core.HeaderIdempotencyKey: v.String("idempotency-key")}
	}
	return req, nil
}

// batchRows reads the rows argument with parseRows: at most max rows, and at least one.
func batchRows(v Values, max int) ([]json.RawMessage, error) {
	rows, err := parseRows(v.String("rows"), max)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("rows: the file holds no rows")
	}
	return rows, nil
}

// parseRows reads JSONL content: one JSON object per non-empty line, in order. A line that is not one
// answers an error "rows line <n>: <why>". max is the most rows it takes (0 for no cap): one more
// answers "rows: at most <max> rows per request".
func parseRows(content string, max int) ([]json.RawMessage, error) {
	rows := []json.RawMessage{}
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw json.RawMessage
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			return nil, fmt.Errorf("rows line %d: not JSON: %v", i+1, err)
		}
		if raw[0] != '{' {
			return nil, fmt.Errorf("rows line %d: not a JSON object", i+1)
		}
		if max > 0 && len(rows) == max {
			return nil, fmt.Errorf("rows: at most %d rows per request", max)
		}
		rows = append(rows, raw)
	}
	return rows, nil
}

// printBatchJobs prints one line per job under ID OPERATION STATE ROWS SUCCEEDED FAILED COST CREATED, then the next
// page's cursor when there is one. No jobs prints "no batch jobs".
func printBatchJobs(w io.Writer, body []byte) error {
	var page core.BatchJobPage
	if err := json.Unmarshal(body, &page); err != nil {
		return err
	}
	if len(page.Jobs) == 0 {
		_, err := fmt.Fprintln(w, "no batch jobs")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tOPERATION\tSTATE\tROWS\tSUCCEEDED\tFAILED\tCOST\tCREATED")
	for _, j := range page.Jobs {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\n", j.ID, j.Operation, j.State, j.Counts.Total, j.Counts.Succeeded,
			j.Counts.Failed, strconv.FormatFloat(j.CostUSD, 'f', -1, 64), j.CreatedAt.UTC().Format(time.RFC3339))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if page.NextCursor != "" {
		_, err := fmt.Fprintf(w, "next cursor: %s\n", page.NextCursor)
		return err
	}
	return nil
}
