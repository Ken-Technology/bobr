// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr traces send and bobr traces delete (observability task 52). traces send changes no config, so it is not
// a Write command, and its dry-run is its own, as otel replay's is; it sends stored traces to an outside endpoint,
// so it Mutates, as otel replay does. traces delete is an audited write.

func init() {
	register(Command{
		Path:    []string{"traces", "send"},
		Summary: "Send stored traces again to one exporter, at most 100 a second: after a trace backend was down, or to fill a new one",
		Args: []Arg{
			{Name: "exporter", Kind: ArgString, Required: true, Positional: true, Help: "the exporter"},
			{Name: "since", Kind: ArgString, Required: true, Help: "traces started at or after this: an RFC 3339 time, or a duration back from now (5m, 1h, 7d)"},
			{Name: "until", Kind: ArgString, Help: "traces started before this, in the same forms (default now); at most 31 days after --since"},
			{Name: "where", Kind: ArgString, Help: "only the traces this trace filter selects (the grammar of bobr traces list --where)"},
			{Name: "dry-run", Kind: ArgBool, Help: "count the traces and spans, send nothing"},
		},
		Mutates: true,
		Build:   buildTracesSend,
		Print:   printTracesSend,
	})
	register(Command{
		Path:        []string{"traces", "delete"},
		Summary:     "Delete one trace, or the traces a filter selects, with their spans, comments, scores and text; their calls stay",
		Write:       true,
		NeedsReason: true,
		Args: []Arg{
			{Name: "trace-id", Kind: ArgString, Positional: true, Help: "the trace to delete; leave it out to delete by --where and --since"},
			{Name: "where", Kind: ArgString, Help: "delete the traces this trace filter selects, at most 100,000"},
			{Name: "since", Kind: ArgString, Help: "with --where: traces started at or after this, an RFC 3339 time or a duration back from now"},
			{Name: "until", Kind: ArgString, Help: "with --where: traces started before this, in the same forms"},
		},
		Build:     buildTracesDelete,
		PrintArgs: printTracesDelete,
	})
}

// buildTracesSend is POST /admin/v1/traces/send with the window in RFC 3339.
func buildTracesSend(v Values) (Request, error) {
	now := time.Now()
	since, err := queryTime("since", v.String("since"), now)
	if err != nil {
		return Request{}, err
	}
	body := map[string]any{"exporter": v.String("exporter"), "since": since}
	if v.Has("until") {
		if body["until"], err = queryTime("until", v.String("until"), now); err != nil {
			return Request{}, err
		}
	}
	if v.Has("where") {
		body["where"] = v.String("where")
	}
	if v.Bool("dry-run") {
		body["dry_run"] = true
	}
	return Request{Method: "POST", Path: "/admin/v1/traces/send", Body: body}, nil
}

// printTracesSend prints what a dry run would send, or that a send started.
func printTracesSend(w io.Writer, body []byte) error {
	var res struct {
		Exporter string    `json:"exporter"`
		Since    time.Time `json:"since"`
		Until    time.Time `json:"until"`
		DryRun   bool      `json:"dry_run"`
		Traces   int       `json:"traces"`
		Spans    int       `json:"spans"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	since, until := res.Since.Format(time.RFC3339), res.Until.Format(time.RFC3339)
	if res.DryRun {
		_, err := fmt.Fprintf(w, "%d traces (%d spans) from %s to %s would go to %s\n", res.Traces, res.Spans, since, until, res.Exporter)
		return err
	}
	_, err := fmt.Fprintf(w, "send started: traces from %s to %s go to %s, at most 100 a second\n", since, until, res.Exporter)
	return err
}

// buildTracesDelete is DELETE /admin/v1/traces/<id> for one trace, or POST /admin/v1/traces/delete for a filter.
func buildTracesDelete(v Values) (Request, error) {
	filter := v.Has("where") || v.Has("since") || v.Has("until")
	switch {
	case v.Has("trace-id") && filter:
		return Request{}, errors.New("name a trace id or a filter, not both")
	case v.Has("trace-id"):
		return Request{Method: "DELETE", Path: "/admin/v1/traces/" + url.PathEscape(v.String("trace-id"))}, nil
	case !v.Has("where") || !v.Has("since"):
		return Request{}, errors.New("name a trace id, or --where and --since")
	}
	now := time.Now()
	since, err := queryTime("since", v.String("since"), now)
	if err != nil {
		return Request{}, err
	}
	body := map[string]any{"where": v.String("where"), "since": since}
	if v.Has("until") {
		if body["until"], err = queryTime("until", v.String("until"), now); err != nil {
			return Request{}, err
		}
	}
	return Request{Method: "POST", Path: "/admin/v1/traces/delete", Body: body}, nil
}

// printTracesDelete prints what a delete removed, or how many traces a dry run would delete.
func printTracesDelete(w io.Writer, v Values, body []byte) error {
	var d core.TraceDeletion
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	counts := fmt.Sprintf("%d spans, %d comments, %d scores, %d captures", d.Spans, d.Comments, d.Scores, d.Captures)
	var err error
	switch {
	case v.Bool("dry-run"):
		_, err = fmt.Fprintf(w, "%d traces would be deleted\n", d.Traces)
	case v.Has("trace-id"):
		_, err = fmt.Fprintf(w, "deleted trace %s: %s\n", v.String("trace-id"), counts)
	default:
		_, err = fmt.Fprintf(w, "deleted %d traces: %s\n", d.Traces, counts)
	}
	return err
}
