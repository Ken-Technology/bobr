// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// bobr traces show: GET /admin/v1/traces/{trace_id}, or one span through GET /admin/v1/traces/{trace_id}/spans/{span_id}.
// Observability task 47.

func init() {
	register(Command{
		Path:    []string{"traces", "show"},
		Summary: "Show one trace: its failing steps first, then the tree of spans and gateway calls",
		Args: []Arg{
			{Name: "trace-id", Kind: ArgString, Positional: true, Required: true, Help: "the trace id, 32 lowercase hex characters"},
			{Name: "text", Kind: ArgBool, Help: "add each step's input and output, cut to 2,000 characters a side"},
			{Name: "span", Kind: ArgString, Help: "print one span in full, with its text and media ids"},
		},
		Build: func(v Values) (Request, error) {
			path := "/admin/v1/traces/" + url.PathEscape(v.String("trace-id"))
			if span := v.String("span"); span != "" {
				return Request{Method: "GET", Path: path + "/spans/" + url.PathEscape(span)}, nil
			}
			req := Request{Method: "GET", Path: path}
			if v.Bool("text") {
				req.Query = url.Values{"text": {"true"}}
			}
			return req, nil
		},
		Print: printTrace,
	})
}

// printTrace prints a trace's header, its failing steps, then its tree: each span indented by its level with its call
// nodes and their attempts right under it. A --span answer (no trace) prints as indented JSON.
func printTrace(w io.Writer, body []byte) error {
	var ans struct {
		Trace *core.TraceSummary `json:"trace"`
		Spans []struct {
			core.SpanRecord
			CostUSD      float64 `json:"cost_usd"`
			InputTokens  int64   `json:"input_tokens"`
			OutputTokens int64   `json:"output_tokens"`
			Input        *string `json:"input"`
			Output       *string `json:"output"`
		} `json:"spans"`
		Calls   []traces.CallNode    `json:"calls"`
		Failing []traces.FailingStep `json:"failing"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if ans.Trace == nil {
		var out bytes.Buffer
		if err := json.Indent(&out, body, "", "  "); err != nil {
			return err
		}
		out.WriteByte('\n')
		_, err := w.Write(out.Bytes())
		return err
	}
	t := ans.Trace
	head := fmt.Sprintf("TRACE %s  %s  %s  %s  cost %s  spans %d  calls %d", t.TraceID, printable(t.Name), t.Status,
		time.Duration(t.DurationMS)*time.Millisecond, costText(t.CostUSD), t.Spans, t.Calls)
	if t.Stale {
		head += "  (summary not built yet)"
	}
	fmt.Fprintln(w, head)
	if len(ans.Failing) > 0 {
		fmt.Fprintln(w, "FAILING")
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, f := range ans.Failing {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", printable(f.Name), printable(f.Type), printable(f.ErrorType),
				printable(strings.Join(strings.Fields(f.ErrorText), " ")))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	fmt.Fprintln(w, "TREE")
	under := map[string][]traces.CallNode{}
	for _, n := range ans.Calls {
		under[n.ParentSpanID] = append(under[n.ParentSpanID], n)
	}
	for _, n := range under[""] {
		printNode(w, n, 0)
	}
	level := map[string]int{}
	for i, s := range ans.Spans {
		l, ok := level[s.ParentSpanID]
		switch {
		case i == 0:
			l = 0
		case ok:
			l++
		default:
			l = 1 // a span whose parent is not printed hangs under the root
		}
		level[s.SpanID] = l
		printLine(w, l, s.Type+" "+s.Name, s.Status, strconv.FormatInt(s.LatencyMS, 10)+"ms", "$"+costText(s.CostUSD),
			fmt.Sprintf("%d/%d tokens", s.InputTokens, s.OutputTokens), s.Model)
		printText(w, l+1, s.Input, s.Output)
		for _, n := range under[s.SpanID] {
			printNode(w, n, l+1)
		}
	}
	return nil
}

// printNode prints a call node at level l, then its attempts and its text one level deeper.
func printNode(w io.Writer, n traces.CallNode, l int) {
	fell := ""
	if n.FellBack {
		fell = "fell back"
	}
	printLine(w, l, "call "+n.Operation, n.Status, strconv.FormatInt(n.LatencyMS, 10)+"ms", "$"+costText(n.CostUSD), n.Model, fell)
	for _, a := range n.Attempts {
		printLine(w, l+1, "tier "+strconv.Itoa(a.Tier), a.Vendor, a.VendorModel, a.Status, a.ErrorKind, strconv.FormatInt(a.LatencyMS, 10)+"ms")
	}
	printText(w, l+1, n.Input, n.Output)
}

// printLine prints the non-empty fields, two spaces apart, indented two spaces per level under the TREE header. Each
// field goes through printable: names, statuses and models come from what apps send.
func printLine(w io.Writer, level int, fields ...string) {
	var keep []string
	for _, f := range fields {
		if f != "" {
			keep = append(keep, printable(f))
		}
	}
	fmt.Fprintln(w, strings.Repeat("  ", level+1)+strings.Join(keep, "  "))
}

// printText prints a step's input and output when the answer holds them, through printable, each line after the first
// indented to match.
func printText(w io.Writer, level int, input, output *string) {
	for _, side := range []struct {
		label string
		text  *string
	}{{"in:  ", input}, {"out: ", output}} {
		if side.text != nil {
			pad := strings.Repeat("  ", level+1)
			fmt.Fprintln(w, pad+side.label+strings.ReplaceAll(printable(*side.text), "\n", "\n"+pad+"     "))
		}
	}
}
