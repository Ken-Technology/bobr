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
		Path:    []string{"cache", "simulate"},
		Summary: "Replay an operation's recorded calls with a prompt cache plan: read and write shares, input cost a day and added wait, against the calls as recorded",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "variant", Kind: ArgString, Help: "the variant (default: the one with the most calls in the window)"},
			{Name: "since", Kind: ArgString, Help: "a duration back from now (10m, 24h, 7d), a date (2026-11-01, midnight UTC) or an RFC 3339 time (default 7d)"},
			{Name: "lever", Kind: ArgList, Required: true, Help: "K=V, one per lever of the plan: ttl=short|long, breakpoints=system,message:-1|none, " +
				"affinity=none|signature|tenant|entity|session, affinity_split=N, warm_first=on|off"},
		},
		Build: func(v Values) (Request, error) {
			plan, err := cacheSimulateLevers(v.List("lever"))
			if err != nil {
				return Request{}, err
			}
			body := map[string]any{"operation": v.String("op"), "plans": []core.CachePlan{plan}}
			if s := v.String("variant"); s != "" {
				body["variant"] = s
			}
			if s := v.String("since"); s != "" {
				t, err := cacheTime("since", s, time.Now().UTC())
				if err != nil {
					return Request{}, err
				}
				body["since"] = t
			}
			return Request{Method: "POST", Path: "/admin/v1/cache/simulate", Body: body}, nil
		},
		Print: cacheSimulatePrint,
	})
}

// cacheSimulateLevers reads --lever K=V values into one plan. Each lever may be given once.
func cacheSimulateLevers(levers []string) (core.CachePlan, error) {
	var plan core.CachePlan
	seen := map[string]bool{}
	for _, lever := range levers {
		k, val, ok := strings.Cut(lever, "=")
		if !ok {
			return plan, fmt.Errorf("lever must be K=V, got %q", lever)
		}
		switch k {
		case "ttl", "breakpoints", "affinity", "affinity_split", "warm_first":
		default:
			return plan, fmt.Errorf("lever must be ttl, breakpoints, affinity, affinity_split or warm_first, got %q", k)
		}
		if seen[k] {
			return plan, fmt.Errorf("lever %s is given twice", k)
		}
		seen[k] = true
		switch k {
		case "ttl":
			plan.TTL = val
		case "breakpoints":
			if val != "none" {
				plan.Breakpoints = strings.Split(val, ",")
			}
		case "affinity":
			plan.Affinity = val
		case "affinity_split":
			n, err := strconv.Atoi(val)
			if err != nil {
				return plan, fmt.Errorf("lever affinity_split must be a whole number, got %q", val)
			}
			plan.AffinitySplit = n
		case "warm_first":
			if val != "on" && val != "off" {
				return plan, fmt.Errorf("lever warm_first must be on or off, got %q", val)
			}
			plan.WarmFirst = val == "on"
		}
	}
	return plan, plan.Validate()
}

// cacheSimulatePrint writes "N calls", then a table of the runs: the calls as recorded, then each plan by its levers.
func cacheSimulatePrint(w io.Writer, body []byte) error {
	var res core.CacheSimulateResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "%d calls\n", res.Calls); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "RUN\tREAD\tWRITE\tUSD/DAY\tADDED WAIT")
	line := func(name string, r core.CacheSimulatedRun) {
		fmt.Fprintf(tw, "%s\t%.1f%%\t%.1f%%\t%.6f\t%d ms\n", name, 100*r.ReadShare, 100*r.WriteShare, r.InputCostUSDDay, r.AddedWaitMS)
	}
	line("as recorded", res.Baseline)
	for _, r := range res.Plans {
		line(cacheSimulateLabel(r.Plan), r)
	}
	return tw.Flush()
}

// cacheSimulateLabel is a plan as its levers: "ttl=long breakpoints=system".
func cacheSimulateLabel(p *core.CachePlan) string {
	if p == nil {
		return "no levers"
	}
	var parts []string
	if p.TTL != "" {
		parts = append(parts, "ttl="+p.TTL)
	}
	if len(p.Breakpoints) > 0 {
		parts = append(parts, "breakpoints="+strings.Join(p.Breakpoints, ","))
	}
	if p.Affinity != "" {
		parts = append(parts, "affinity="+p.Affinity)
	}
	if p.AffinitySplit > 1 {
		parts = append(parts, "affinity_split="+strconv.Itoa(p.AffinitySplit))
	}
	if p.WarmFirst {
		parts = append(parts, "warm_first=on")
	}
	if len(parts) == 0 {
		return "no levers"
	}
	return strings.Join(parts, " ")
}
