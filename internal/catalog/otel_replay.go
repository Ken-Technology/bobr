// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr otel replay exports stored calls again to one exporter. It changes no config, so it is not a Write
// command, and its dry-run is its own: it counts what the run would send. It sends stored calls, maybe with their
// text, to an outside endpoint, so it Mutates: its MCP tool is not read-only.

func init() {
	register(Command{
		Path:    []string{"otel", "replay"},
		Summary: "Export stored calls again to one exporter: after a trace backend was down, or to fill a new one",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Required: true, Positional: true, Help: "the exporter"},
			{Name: "since", Kind: ArgString, Required: true, Help: "calls started at or after this: an RFC 3339 time, or a duration back from now (5m, 1h, 7d)"},
			{Name: "until", Kind: ArgString, Help: "calls started before this, in the same forms (default now); at most 31 days after --since"},
			{Name: "where", Kind: ArgString, Help: "only calls with a row that matches this filter (the grammar of bobr query --where)"},
			{Name: "dry-run", Kind: ArgBool, Help: "count the calls and spans, send nothing"},
		},
		Mutates: true,
		Build:   buildReplay,
		Print:   printReplay,
	})
}

// buildReplay is POST /admin/v1/otel/replay with the window in RFC 3339.
func buildReplay(v Values) (Request, error) {
	now := time.Now()
	since, err := queryTime("since", v.String("since"), now)
	if err != nil {
		return Request{}, err
	}
	body := map[string]any{"exporter": v.String("name"), "since": since}
	if v.Has("until") {
		until, err := queryTime("until", v.String("until"), now)
		if err != nil {
			return Request{}, err
		}
		body["until"] = until
	}
	if v.Has("where") {
		body["where"] = v.String("where")
	}
	if v.Bool("dry-run") {
		body["dry_run"] = true
	}
	return Request{Method: "POST", Path: "/admin/v1/otel/replay", Body: body}, nil
}

// printReplay prints what a dry run would send, or that a run started.
func printReplay(w io.Writer, body []byte) error {
	var res core.ReplayResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	since, until := res.Since.Format(time.RFC3339), res.Until.Format(time.RFC3339)
	if res.DryRun {
		_, err := fmt.Fprintf(w, "%d calls (%d spans) from %s to %s would go to %s\n", res.Calls, res.Spans, since, until, res.Exporter)
		return err
	}
	_, err := fmt.Fprintf(w, "replay started: calls from %s to %s go to %s, at most 1,000 a second; bobr otel status shows what it sent\n",
		since, until, res.Exporter)
	return err
}
