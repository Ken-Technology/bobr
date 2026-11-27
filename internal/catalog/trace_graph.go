// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr traces graph: GET /admin/v1/traces/{trace_id}/graph. Observability task 71.

func init() {
	register(Command{
		Path:    []string{"traces", "graph"},
		Summary: "Show one trace as a graph: its steps with runs, errors, time and cost, loops, and who called whom",
		Args: []Arg{
			{Name: "trace-id", Kind: ArgString, Positional: true, Required: true, Help: "the trace id, 32 lowercase hex characters"},
			{Name: "mode", Kind: ArgString, Default: "aggregated", Help: "aggregated (one node per step) or expanded (one node per run)"},
		},
		Build: func(v Values) (Request, error) {
			mode := v.String("mode")
			if !slices.Contains(core.GraphModes, mode) {
				return Request{}, errors.New("--mode takes aggregated or expanded")
			}
			return Request{Method: "GET", Path: "/admin/v1/traces/" + url.PathEscape(v.String("trace-id")) + "/graph",
				Query: url.Values{"mode": {mode}}}, nil
		},
		Print: printTraceGraph,
	})
}

// printTraceGraph prints a graph's header, its nodes as a table, one line per edge, then the command that shows the
// trace's text. A node is named by its name, and in expanded mode by its name and id.
func printTraceGraph(w io.Writer, body []byte) error {
	var g core.TraceGraph
	if err := json.Unmarshal(body, &g); err != nil {
		return err
	}
	head := fmt.Sprintf("GRAPH %s  %s  nodes %d  edges %d", g.TraceID, g.Mode, len(g.Nodes), len(g.Edges))
	if g.Folded > 0 {
		head += fmt.Sprintf("  folded %d", g.Folded)
	}
	if g.Truncated {
		head += "  (truncated)"
	}
	if g.Stale {
		head += "  (summary not built yet)"
	}
	fmt.Fprintln(w, head)
	label := map[string]string{}
	var table bytes.Buffer
	tw := tabwriter.NewWriter(&table, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TYPE\tNAME\tRUNS\tERRORS\tTOTAL\tP95\tCOST\tLOOP")
	for _, n := range g.Nodes {
		name := n.Name
		if g.Mode == core.GraphModeExpanded {
			name += " [" + n.ID + "]"
		}
		label[n.ID] = printable(strings.ReplaceAll(name, "\n", " "))
		loop := ""
		if n.Loop {
			loop = "loop"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%dms\t%dms\t$%.6f\t%s\n", printable(n.Type), label[n.ID], n.Count, n.Errors, n.TotalMS, n.P95MS, n.CostUSD, loop)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for row := range strings.Lines(table.String()) { // a row with no loop mark ends in the padding of its cost
		fmt.Fprintln(w, strings.TrimRight(row, " \n"))
	}
	fmt.Fprintln(w, "EDGES")
	for _, e := range g.Edges {
		line := fmt.Sprintf("  %s -> %s  %s  %d", cmp.Or(label[e.From], printable(e.From)), cmp.Or(label[e.To], printable(e.To)), e.Kind, e.Count)
		if e.Back {
			line += "  back"
		}
		if e.Failing {
			line += "  failing"
		}
		fmt.Fprintln(w, line)
	}
	_, err := fmt.Fprintf(w, "\nnext: bobr traces show %s --text\n", g.TraceID)
	return err
}
