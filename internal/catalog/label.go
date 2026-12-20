// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The label commands: fill a rubric's label queue, and count each queue. People label in the app;
// no command takes, submits or skips an item, since labels come only from signed-in people.

func init() {
	register(Command{
		Path:    []string{"label", "enqueue"},
		Summary: "Queue outputs for people to label on a rubric: a run's stored outputs, a sample of an operation's production calls, or traces",
		Args: []Arg{
			{Name: "rubric", Kind: ArgString, Required: true, Help: "the rubric people label on, from bobr list rubric"},
			{Name: "from-run", Kind: ArgString, Help: "a run id, from bobr eval list: queue its stored outputs"},
			{Name: "from-calls", Kind: ArgBool, Help: "queue a sample of production calls; needs --op and --since"},
			{Name: "op", Kind: ArgString, Help: "with --from-calls: the operation whose calls are sampled"},
			{Name: "from-traces", Kind: ArgBool, Help: "queue traces, or the sessions of traces on a session rubric"},
			{Name: "trace", Kind: ArgList, Help: "a trace id; repeat it"},
			{Name: "case", Kind: ArgList, Help: "with --from-run: only this case's answers; repeat it"},
			{Name: "where", Kind: ArgString, Help: "the trace filter that picks the traces, with --since"},
			{Name: "since", Kind: ArgString, Help: "with --from-calls or --where: calls or traces since then: 7d, a duration back from now (24h) or an RFC 3339 time"},
			{Name: "until", Kind: ArgString, Help: "with --from-calls or --where: calls or traces until then, written as --since (default now)"},
			{Name: "n", Kind: ArgInt, Help: "with --from-calls or --from-traces: how many calls or traces to queue, 1 to 1000 (default 50, or every --trace given)"},
		},
		Mutates: true,
		Build:   func(v Values) (Request, error) { return labelEnqueueRequest(v, time.Now()) },
		Print: func(w io.Writer, body []byte) error {
			var res struct {
				Added      int `json:"added"`
				Duplicates int `json:"duplicates"`
				Skipped    int `json:"skipped"`
			}
			if err := json.Unmarshal(body, &res); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "added %d, duplicates %d, skipped %d\nnext: bobr label queues\n", res.Added, res.Duplicates, res.Skipped)
			return err
		},
	})
	register(Command{
		Path:    []string{"label", "queues"},
		Summary: "Count each rubric's label queue: pending, done, skipped and locked items",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/eval/labels"}, nil
		},
		Print: printLabelQueues,
	})
}

// labelEnqueueRequest builds bobr label enqueue's request: exactly one of --from-run, --from-calls and
// --from-traces, --op and --since with --from-calls, --trace or --where (with --since) with --from-traces, and
// --case only with --from-run.
func labelEnqueueRequest(v Values, now time.Time) (Request, error) {
	body := map[string]any{"rubric": v.String("rubric")}
	fromCalls, fromTraces := v.Bool("from-calls"), v.Bool("from-traces")
	sources := 0
	for _, set := range []bool{v.Has("from-run"), fromCalls, fromTraces} {
		if set {
			sources++
		}
	}
	switch {
	case sources != 1:
		return Request{}, fmt.Errorf("name one source: --from-run, --from-calls or --from-traces")
	case v.Has("n") && (v.Int("n") < 1 || v.Int("n") > 1000):
		// The server reads n 0 as its default of 50, so --n 0 would queue 50.
		return Request{}, fmt.Errorf("--n must be 1 to 1000")
	case !fromTraces && (v.Has("trace") || v.Has("where")):
		return Request{}, fmt.Errorf("--trace and --where go with --from-traces")
	case !fromCalls && v.Has("op"):
		return Request{}, fmt.Errorf("--op goes with --from-calls")
	case !v.Has("from-run") && v.Has("case"):
		return Request{}, fmt.Errorf("--case goes with --from-run")
	case fromTraces:
		return labelTracesRequest(v, body, now)
	case v.Has("from-run"):
		body["run"] = v.String("from-run")
		if v.Has("case") {
			body["cases"] = v.List("case")
		}
	default:
		if !v.Has("op") || !v.Has("since") {
			return Request{}, fmt.Errorf("--from-calls needs --op and --since")
		}
		calls := map[string]any{"operation": v.String("op")}
		since, err := labelTime("since", v.String("since"), now)
		if err != nil {
			return Request{}, err
		}
		calls["since"] = since
		if v.Has("until") {
			if calls["until"], err = labelTime("until", v.String("until"), now); err != nil {
				return Request{}, err
			}
		}
		if v.Has("n") {
			calls["n"] = v.Int("n")
		}
		body["calls"] = calls
	}
	return Request{Method: "POST", Path: "/admin/v1/eval/labels/enqueue", Body: body}, nil
}

// labelTracesRequest adds bobr label enqueue --from-traces' source to body: the trace ids, or a where with
// --since, --until and --n.
func labelTracesRequest(v Values, body map[string]any, now time.Time) (Request, error) {
	switch {
	case !v.Has("trace") && !v.Has("where"):
		return Request{}, fmt.Errorf("--from-traces needs --trace or --where")
	case v.Has("where") && !v.Has("since"):
		return Request{}, fmt.Errorf("--since is required with --where")
	}
	src := map[string]any{}
	if v.Has("trace") {
		src["trace_ids"] = v.List("trace")
	}
	if v.Has("where") {
		src["where"] = v.String("where")
	}
	for _, flag := range []string{"since", "until"} {
		if v.Has(flag) {
			at, err := labelTime(flag, v.String(flag), now)
			if err != nil {
				return Request{}, err
			}
			src[flag] = at
		}
	}
	if v.Has("n") {
		src["n"] = v.Int("n")
	}
	body["traces"] = src
	return Request{Method: "POST", Path: "/admin/v1/eval/labels/enqueue", Body: body}, nil
}

// labelTime turns a --since or --until value into RFC 3339: a whole number of days (7d) or a Go
// duration (24h, 90m) back from now, or an RFC 3339 time.
func labelTime(flag, value string, now time.Time) (string, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok && days != "" && strings.Trim(days, "0123456789") == "" {
		if n, err := strconv.Atoi(days); err == nil {
			return now.AddDate(0, 0, -n).UTC().Format(time.RFC3339), nil
		}
	}
	if d, err := time.ParseDuration(value); err == nil && d >= 0 {
		return now.Add(-d).UTC().Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("--%s must be like 7d, 24h or 2026-10-01T15:04:05Z, not %q", flag, value)
}

// printLabelQueues prints one line per rubric, "helpful: 0 pending, 34 done", adding the skipped and
// locked counts when they are not 0, then what to do next. Under a queue, one line per judge of its rubric that
// still needs held-out labels. No queues prints "no label queues" and how to fill one.
func printLabelQueues(w io.Writer, body []byte) error {
	var ans struct {
		Queues []core.LabelQueue `json:"queues"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Queues) == 0 {
		_, err := fmt.Fprintln(w, "no label queues\nnext: bobr label enqueue --rubric <rubric> --from-run <run>")
		return err
	}
	pending := 0
	for _, q := range ans.Queues {
		line := fmt.Sprintf("%s: %d pending, %d done", q.Rubric, q.Pending, q.Done)
		if q.Skipped > 0 {
			line += fmt.Sprintf(", %d skipped", q.Skipped)
		}
		if q.Locked > 0 {
			line += fmt.Sprintf(", %d locked", q.Locked)
		}
		for _, j := range q.Judges {
			label := "labels"
			if j.ToGo == 1 {
				label = "label"
			}
			line += fmt.Sprintf("\n  judge %s needs %d more held-out %s", j.Judge, j.ToGo, label)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
		pending += q.Pending
	}
	if pending > 0 {
		_, err := fmt.Fprintf(w, "next: open Labels in the app to label %d pending items\n", pending)
		return err
	}
	_, err := fmt.Fprintln(w, "next: bobr judge calibrate <judge>")
	return err
}
