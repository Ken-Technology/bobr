// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "estimate"},
		Summary: "Estimate the monthly cost change of moving calls from one model to another, from the last 30 days of the ledger",
		Args: []Arg{
			{Name: "from", Kind: ArgString, Required: true, Help: "the model the calls run on now"},
			{Name: "to", Kind: ArgString, Required: true, Help: "the model to price them at"},
			{Name: "family", Kind: ArgString, Help: "only calls of this family"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"from", "to", "family"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/estimate", Query: q}, nil
		},
		Print: printEstimate,
	})
}

// printEstimate prints the change, the old and new monthly cost, the basis and each note; or why it is unknown.
func printEstimate(w io.Writer, body []byte) error {
	var e core.Estimate
	if err := json.Unmarshal(body, &e); err != nil {
		return err
	}
	if e.Unknown != "" || e.DeltaMonthlyUSD == nil {
		why := e.Unknown
		if why == "" {
			why = "monthly change unknown"
		}
		_, err := fmt.Fprintf(w, "%s -> %s: %s\n", e.From, e.To, why)
		return err
	}
	line := fmt.Sprintf("%s -> %s: %s a month", e.From, e.To, estimateDelta(*e.DeltaMonthlyUSD))
	if e.DeltaPercent != nil {
		line += " (" + estimatePercent(*e.DeltaPercent) + ")"
	}
	fmt.Fprintln(w, line)
	fmt.Fprintf(w, "old %s a month, new %s a month\n", estimateUSD(e.OldMonthlyUSD), estimateUSD(e.NewMonthlyUSD))
	fmt.Fprintf(w, "basis: %s\n", e.Basis)
	for _, n := range e.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	return nil
}

// estimateUSD is an amount in dollars, four decimals under $1 and two from $1: "$0.0192", "$12.50", "-$3.10".
// The notice texts use the same rule.
func estimateUSD(x float64) string {
	a := math.Abs(x)
	s := strconv.FormatFloat(a, 'f', 4, 64)
	if math.Round(a*1e4)/1e4 >= 1 {
		s = strconv.FormatFloat(a, 'f', 2, 64)
	}
	if x < 0 && s != "0.0000" {
		return "-$" + s
	}
	return "$" + s
}

// estimateDelta is a change in dollars with its sign: "+$0.0192", "-$0.0192"; 0 is "+$0.0000".
func estimateDelta(x float64) string {
	s := estimateUSD(x)
	if s[0] == '-' {
		return s
	}
	return "+" + s
}

// estimatePercent is a change in percent with its sign, at most one decimal: "+50%", "-2.5%".
func estimatePercent(p float64) string {
	r := math.Round(p*10) / 10
	if r == 0 {
		return "+0%"
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if r > 0 {
		s = "+" + s
	}
	return s + "%"
}
