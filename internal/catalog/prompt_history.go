// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"prompt", "history"},
		Summary: "List a prompt's versions, newest first, with who wrote each, why, and the labels on it now",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "limit", Kind: ArgInt, Help: "how many versions, 1 to 500 (default 50); with --archived 1 to 100"},
			{Name: "before", Kind: ArgInt, Help: "only versions below this one: the next page"},
			{Name: "archived", Kind: ArgBool, Help: "list the prompt's archived versions instead, oldest first"},
			{Name: "tenant", Kind: ArgString, Help: "with --archived: whose archived prompt (default: the one with no tenant)"},
			{Name: "after", Kind: ArgInt, Help: "with --archived: only versions above this one: the next page"},
		},
		Build: func(v Values) (Request, error) {
			if v.Bool("archived") || v.Has("tenant") || v.Has("after") {
				return promptArchiveHistoryRequest(v)
			}
			q := url.Values{}
			for _, k := range []string{"limit", "before"} {
				if v.Has(k) {
					q.Set(k, strconv.Itoa(v.Int(k)))
				}
			}
			return Request{Method: "GET", Path: promptPath(v.String("name")) + "/versions", Query: q}, nil
		},
		PrintArgs: printPromptHistoryArgs,
	})
	register(Command{
		Path:    []string{"prompt", "diff"},
		Summary: "Show a unified diff of two versions of a prompt and the variables added and removed",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "from", Kind: ArgInt, Required: true, Help: "the older version"},
			{Name: "to", Kind: ArgInt, Required: true, Help: "the newer version"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"from": {strconv.Itoa(v.Int("from"))}, "to": {strconv.Itoa(v.Int("to"))}}
			return Request{Method: "GET", Path: promptPath(v.String("name")) + "/diff", Query: q}, nil
		},
		Print: printPromptDiff,
	})
	register(Command{
		Path:    []string{"prompt", "stats"},
		Summary: "Show what each version of a prompt did: calls, refused, errors, cost, p50 and p95 latency, mean tokens",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "since", Kind: ArgString, Default: "7d", Help: "only calls started since: days back (7d), a duration back (24h, 90m), a date (2026-10-01, midnight UTC) or an RFC 3339 time"},
		},
		Build: func(v Values) (Request, error) {
			since, err := promptSince(v.String("since"), time.Now())
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "GET", Path: promptPath(v.String("name")) + "/stats", Query: url.Values{"since": {since}}}, nil
		},
		Print: printPromptStats,
	})
}

// maxSinceDays is the most days a --since of <n>d goes back, as on the stats route: more would give a time
// outside RFC 3339, which the server refuses.
const maxSinceDays = 100000

// promptSince turns a --since value into RFC 3339: a whole number of days (7d, at most maxSinceDays) or a Go
// duration (24h, 90m) back from now, a date (midnight UTC) or an RFC 3339 time, as spendTime reads the last two.
func promptSince(value string, now time.Time) (string, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok && days != "" && strings.Trim(days, "0123456789") == "" {
		if n, err := strconv.Atoi(days); err == nil && n <= maxSinceDays {
			return now.AddDate(0, 0, -n).UTC().Format(time.RFC3339), nil
		}
	}
	if d, err := time.ParseDuration(value); err == nil && d >= 0 {
		return now.Add(-d).UTC().Format(time.RFC3339), nil
	}
	if t, err := spendTime("since", value); err == nil {
		return t, nil
	}
	return "", fmt.Errorf("--since must be like 7d, 24h, 2026-10-01 or 2026-10-01T15:04:05Z, not %q", value)
}

// printPromptHistory prints PromptVersionList as a text/tabwriter table VERSION, WHEN (UTC, to the minute), BY,
// LABELS (joined by "," or "-"), REASON, a delete's reason followed by "(deleted)"; then "more: --before <v>" when
// the last version listed, v, is above 1. No versions prints "no versions".
func printPromptHistory(w io.Writer, body []byte) error {
	var ans struct {
		Versions []struct {
			Version   int64      `json:"version"`
			CreatedAt time.Time  `json:"created_at"`
			Actor     string     `json:"actor"`
			Reason    string     `json:"reason"`
			Deleted   bool       `json:"deleted"`
			Labels    []string   `json:"labels"`
			OriginAt  *time.Time `json:"origin_at"`
			OriginBy  string     `json:"origin_by"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Versions) == 0 {
		_, err := fmt.Fprintln(w, "no versions")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VERSION\tWHEN\tBY\tLABELS\tREASON")
	for _, v := range ans.Versions {
		labels := strings.Join(v.Labels, ",")
		if labels == "" {
			labels = "-"
		}
		reason := v.Reason
		if v.Deleted {
			reason = strings.TrimSpace(reason + " (deleted)")
		}
		// A version first made elsewhere shows when and by whom it was made there, not the write that brought it in.
		when, by := v.CreatedAt, v.Actor
		if v.OriginAt != nil {
			when, by = *v.OriginAt, cmp.Or(v.OriginBy, v.Actor)
		}
		fmt.Fprintf(tw, "v%d\t%s\t%s\t%s\t%s\n", v.Version, when.UTC().Format("2006-01-02 15:04"), by, labels, reason)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if last := ans.Versions[len(ans.Versions)-1].Version; last > 1 {
		_, err := fmt.Fprintf(w, "more: --before %d\n", last)
		return err
	}
	return nil
}

// printPromptDiff prints PromptDiff: the unified diff as it is, then "variables added: a, b" and "variables
// removed: c" when not empty. No difference in the template and the variables prints "no difference".
func printPromptDiff(w io.Writer, body []byte) error {
	var ans struct {
		Diff             string   `json:"diff"`
		VariablesAdded   []string `json:"variables_added"`
		VariablesRemoved []string `json:"variables_removed"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if ans.Diff == "" && len(ans.VariablesAdded) == 0 && len(ans.VariablesRemoved) == 0 {
		_, err := fmt.Fprintln(w, "no difference")
		return err
	}
	var b strings.Builder
	b.WriteString(ans.Diff)
	if ans.Diff != "" && !strings.HasSuffix(ans.Diff, "\n") {
		b.WriteString("\n")
	}
	if len(ans.VariablesAdded) > 0 {
		fmt.Fprintf(&b, "variables added: %s\n", strings.Join(ans.VariablesAdded, ", "))
	}
	if len(ans.VariablesRemoved) > 0 {
		fmt.Fprintf(&b, "variables removed: %s\n", strings.Join(ans.VariablesRemoved, ", "))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// printPromptStats prints PromptStatsReport as a text/tabwriter table VERSION, CALLS, REFUSED, ERRORS, COST_USD
// (%.6f), P50_MS, P95_MS, IN and OUT (the mean tokens, %.1f). No rows prints "no calls since <since>".
func printPromptStats(w io.Writer, body []byte) error {
	var ans struct {
		Since    string                    `json:"since"`
		Versions []core.PromptVersionStats `json:"versions"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Versions) == 0 {
		msg := "no calls"
		if ans.Since != "" {
			msg += " since " + ans.Since
		}
		_, err := fmt.Fprintln(w, msg)
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VERSION\tCALLS\tREFUSED\tERRORS\tCOST_USD\tP50_MS\tP95_MS\tIN\tOUT")
	for _, v := range ans.Versions {
		fmt.Fprintf(tw, "v%d\t%d\t%d\t%d\t%.6f\t%d\t%d\t%.1f\t%.1f\n", v.Version, v.Calls, v.Refused, v.Errors, v.CostUSD,
			v.P50MS, v.P95MS, v.MeanInputTokens, v.MeanOutputTokens)
	}
	return tw.Flush()
}
