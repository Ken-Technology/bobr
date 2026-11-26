// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"batch", "targets"},
		Summary: "List every batch target (a vendor's route entry in one lane) with its measured turnaround, failure rate and latency, or its priors",
		Args: []Arg{
			{Name: "model", Kind: ArgString, Help: "only the targets of this model"},
			{Name: "vendor", Kind: ArgString, Help: "only the targets of this vendor"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/batch/targets", Query: batchQuery(v, "model", "vendor")}, nil
		},
		Print: printBatchTargets,
	})
}

// printBatchTargets prints a BatchTargetList as a text/tabwriter table, one line per target: TARGET (vendor@lane),
// MODEL, VENDOR_MODEL, TIER, SOURCE, SAMPLES, TURN_P50, TURN_P95, CANCEL, FAIL_RATE, LAT_P50, LAT_P95, BUSY and
// IN_FLIGHT (in flight / max active). A column that does not apply to the target's lane shows "-": the
// turnaround, cancel, failure rate and in-flight columns are the batch lane's, latency is sync and flex, and the
// busy rate is flex. No target prints "no targets".
func printBatchTargets(w io.Writer, body []byte) error {
	var ans struct {
		Targets []core.TargetView `json:"targets"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Targets) == 0 {
		_, err := fmt.Fprintln(w, "no targets")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TARGET\tMODEL\tVENDOR_MODEL\tTIER\tSOURCE\tSAMPLES\tTURN_P50\tTURN_P95\tCANCEL\tFAIL_RATE\tLAT_P50\tLAT_P95\tBUSY\tIN_FLIGHT")
	for _, v := range ans.Targets {
		s := v.Stats
		cols := []string{v.Target.String(), v.Model, v.Target.VendorModel, strconv.Itoa(v.Tier), s.Source, strconv.Itoa(s.Samples)}
		batch, flex := v.Target.Lane == core.LaneBatch, v.Target.Lane == core.LaneFlex
		cols = append(cols,
			targetCol(batch, targetDuration(s.TurnaroundP50S*float64(time.Second))),
			targetCol(batch, targetDuration(s.TurnaroundP95S*float64(time.Second))),
			targetCol(batch, targetDuration(s.CancelS*float64(time.Second))),
			targetCol(batch, budgetPct(s.RowFailRate)),
			targetCol(!batch, targetDuration(s.LatencyP50MS*float64(time.Millisecond))),
			targetCol(!batch, targetDuration(s.LatencyP95MS*float64(time.Millisecond))),
			targetCol(flex, budgetPct(s.FlexBusyRate)),
			targetCol(batch, fmt.Sprintf("%d/%d", v.InFlight, v.MaxActive)))
		fmt.Fprintln(tw, strings.Join(cols, "\t"))
	}
	return tw.Flush()
}

// targetCol is s, or "-" when ok is false.
func targetCol(ok bool, s string) string {
	if !ok {
		return "-"
	}
	return s
}

// targetDuration is a duration in nanoseconds, short: 24h, 1m30s, 850ms.
func targetDuration(ns float64) string {
	d := time.Duration(ns)
	if d >= time.Second {
		d = d.Round(time.Second)
	} else {
		d = d.Round(time.Millisecond)
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
