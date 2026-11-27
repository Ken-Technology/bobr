// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// tracesExport is `bobr traces export`: it pages through GET /admin/v1/traces and writes each trace as one line
// of NDJSON, the trace's OTLP JSON ExportTraceServiceRequest from GET /admin/v1/traces/<id>/otlp. Any OTLP
// receiver takes a line as it is. It is a local command, never an MCP tool.
var tracesExport localCommand

func init() {
	tracesExport = localCommand{path: []string{"traces", "export"},
		usage:   "traces export [--since T] [--until T] [--where Q] [--content none|ref|full]",
		summary: "Write traces as NDJSON, one OTLP JSON export request a line; with no --since, the last 24 hours",
		run:     runTracesExport}
	registerLocal(tracesExport)
}

// exportPageTraces is the traces asked per page: the most GET /admin/v1/traces answers.
const exportPageTraces = 200

func runTracesExport(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr traces export", flag.ContinueOnError)
	since := fs.String("since", "24h", "only traces started at or after this time: an RFC 3339 time or a duration back from now like 1h or 7d")
	until := fs.String("until", "", "only traces started before this time, in the same forms")
	where := fs.String("where", "", "only the traces this trace filter selects (the grammar of bobr traces list --where)")
	content := fs.String("content", "ref", "the text on the spans: none, ref (a link to it) or full")
	pos, code, ok := localParse(env, tracesExport, fs, args)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return localUsageError(env, tracesExport, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	}
	q := url.Values{"limit": {fmt.Sprint(exportPageTraces)}}
	now := time.Now()
	for _, f := range []struct{ name, value string }{{"since", *since}, {"until", *until}} {
		if f.value == "" {
			continue
		}
		t, err := exportTime(f.name, f.value, now)
		if err != nil {
			return localUsageError(env, tracesExport, fs, err.Error())
		}
		q.Set(f.name, t)
	}
	if *where != "" {
		q.Set("q", *where)
	}
	switch *content {
	case "none", "ref", "full":
	default:
		return localUsageError(env, tracesExport, fs, "--content takes none, ref or full")
	}
	one := url.Values{"content": {*content}}

	// Standard output holds only the traces. Traces written before an error stay written.
	out := bufio.NewWriter(env.Stdout)
	var n int
	// get answers a 200's body, or false and the exit code of the error it printed.
	get := func(path string, q url.Values) ([]byte, int, bool) {
		status, body, err := localSend(ctx, env, localRequest{Method: http.MethodGet, Path: path, Query: q})
		if err != nil {
			_ = out.Flush()
			return nil, localUnreachable(env, fmt.Errorf("%w (after %d traces)", err, n)), false
		}
		if status != http.StatusOK {
			_ = out.Flush()
			return nil, localFail(env, false, status, body), false
		}
		return body, ExitOK, true
	}
	local := func(msg string) int {
		if err := out.Flush(); err != nil {
			msg = fmt.Sprintf("write standard output: %v", err)
		}
		return fail(env, false, ExitError, CodeLocal, fmt.Sprintf("%s (after %d traces)", msg, n), "")
	}
	for {
		body, code, ok := get("/admin/v1/traces", q)
		if !ok {
			return code
		}
		var page struct {
			Traces []struct {
				TraceID string `json:"trace_id"`
			} `json:"traces"`
			NextCursor string `json:"next_cursor"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return local(fmt.Sprintf("cannot read the answer from bobr: %v", err))
		}
		for _, tr := range page.Traces {
			body, code, ok := get("/admin/v1/traces/"+url.PathEscape(tr.TraceID)+"/otlp", one)
			if !ok {
				return code
			}
			var line bytes.Buffer
			if err := json.Compact(&line, body); err != nil {
				return local(fmt.Sprintf("trace %s: %v", tr.TraceID, err))
			}
			line.WriteByte('\n')
			if _, err := out.Write(line.Bytes()); err != nil {
				return local(fmt.Sprintf("write standard output: %v", err))
			}
			n++
		}
		if page.NextCursor == "" {
			break
		}
		q.Set("cursor", page.NextCursor)
	}
	if err := out.Flush(); err != nil {
		return local(fmt.Sprintf("write standard output: %v", err))
	}
	fmt.Fprintf(env.Stderr, "exported %d traces\n", n)
	return ExitOK
}
