// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"batch", "explain"},
		Summary: "Explain a batch job: its events, plans and escalations, and with --row one row's attempts",
		Args: []Arg{
			{Name: "id", Kind: ArgString, Help: "the job id", Required: true, Positional: true},
			{Name: "row", Kind: ArgString, Help: "a row's custom_id: also list its attempts from the ledger"},
		},
		Build: func(v Values) (Request, error) {
			var q url.Values // nil for none
			if v.Has("row") {
				q = url.Values{"custom_id": {v.String("row")}}
			}
			return Request{Method: http.MethodGet, Path: "/admin/v1/batch/jobs/" + url.PathEscape(v.String("id")) + "/explain", Query: q}, nil
		},
		Print: printBatchExplain,
	})
}

// printBatchExplain writes the job's events, oldest first, as a table, and when the body holds a row, a second
// table with one line per attempt.
func printBatchExplain(w io.Writer, body []byte) error {
	var ex core.BatchExplain
	if err := json.Unmarshal(body, &ex); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "AT\tKIND\tCHUNK\tROWS")
	for _, e := range ex.Events {
		chunk := e.ChunkID
		if chunk == "" {
			chunk = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n", e.At.UTC().Format(time.RFC3339), e.Kind, chunk, e.Rows)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ex.Row == nil {
		return nil
	}
	if _, err := fmt.Fprintf(w, "\nrow %s (call %s): %s\n", ex.Row.CustomID, ex.CallID, ex.Row.State); err != nil {
		return err
	}
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ATTEMPT\tLANE\tVENDOR\tSTATUS\tKIND\tCOST_USD")
	for _, a := range ex.Row.Attempts {
		kind := string(a.ErrorKind)
		if kind == "" {
			kind = "-"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", a.Attempt, a.Lane, a.Vendor, a.Status, kind, strconv.FormatFloat(a.CostUSD, 'f', -1, 64))
	}
	return tw.Flush()
}
