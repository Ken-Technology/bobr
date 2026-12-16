// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"capacity", "list"},
		Summary: "List the pools' members with their learned limits, the last hour's 429s and share, and the billing holds",
		Args: []Arg{
			{Name: "model", Kind: ArgString, Help: "only the members of this model's pools"},
			{Name: "vendor", Kind: ArgString, Help: "only this vendor's members and holds"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"model", "vendor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/capacity", Query: q}, nil
		},
		Print: printCapacity,
	})
	register(Command{
		Path:    []string{"capacity", "reset"},
		Summary: "Forget the limits learned for a vendor, or one vendor model of it, in every process",
		Args: []Arg{
			{Name: "vendor", Kind: ArgString, Required: true, Help: "the vendor whose learned limits are forgotten"},
			{Name: "vendor-model", Kind: ArgString, Help: "only this vendor model (default: every one of the vendor)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/capacity/reset",
				Body: core.CapacityReset{Vendor: v.String("vendor"), VendorModel: v.String("vendor-model")}}, nil
		},
	})
}

// printCapacity prints a CapacityList as a text/tabwriter table: MODEL, VENDOR, VENDOR_MODEL, LIMIT (the
// learned concurrency), CEILING, IN_FLIGHT, RPM, TPM, SOURCE, 429S_1H, SHARE (of the tier's tries in the
// last hour, two decimals) and SAVED (the UTC time of the newest save, - when nothing is saved), one line
// per member, or "no pool members". Then one line per hold: "vendor <v> held until <time>: <reason>",
// with "key <id>" after the vendor when the hold has one. Then one line per open circuit: "vendor <v> stopped
// for model <m> until <time>", "for every model" when it stops all of the vendor's, or ", the next call tries it
// again" in place of the time once its wait is over.
func printCapacity(w io.Writer, body []byte) error {
	var ans core.CapacityList
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Members) == 0 {
		if _, err := fmt.Fprintln(w, "no pool members"); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "MODEL\tVENDOR\tVENDOR_MODEL\tLIMIT\tCEILING\tIN_FLIGHT\tRPM\tTPM\tSOURCE\t429S_1H\tSHARE\tSAVED")
		for _, m := range ans.Members {
			saved := "-"
			if m.SavedAt != nil {
				saved = m.SavedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\t%d\t%.2f\t%s\n", m.Model, m.Vendor, m.VendorModel,
				strconv.FormatFloat(m.Concurrency, 'f', -1, 64), strconv.FormatFloat(m.Ceiling, 'f', -1, 64), m.InFlight,
				m.RPM, m.TPM, m.LimitsSource, m.RateLimitsLastHour, m.ShareLastHour, saved)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	for _, h := range ans.Holds {
		key := ""
		if h.KeyID != "" {
			key = " key " + h.KeyID
		}
		if _, err := fmt.Fprintf(w, "vendor %s%s held until %s: %s\n", h.Vendor, key, h.HeldUntil.UTC().Format(time.RFC3339), h.Reason); err != nil {
			return err
		}
	}
	for _, c := range ans.Circuits {
		what := "for every model"
		if c.Model != "" {
			what = "for model " + c.Model
		}
		line := fmt.Sprintf("vendor %s stopped %s until %s", c.Vendor, what, c.Until.UTC().Format(time.RFC3339))
		if c.Trial {
			line = fmt.Sprintf("vendor %s stopped %s, the next call tries it again", c.Vendor, what)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}
