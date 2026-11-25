// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"query"},
		Summary: "Query the ledger: measures like cost_usd or calls, broken down by up to two dimensions, over a time window",
		Args: []Arg{
			{Name: "measure", Kind: ArgString, Help: "the measures to compute, separated by commas, like calls,errors,cost_usd"},
			{Name: "by", Kind: ArgString, Help: "up to two dimensions to break the measures down by, separated by commas, like vendor or operation,model"},
			{Name: "where", Kind: ArgString, Help: "only the calls this filter keeps, like 'operation:support.* -status:ok'"},
			{Name: "since", Kind: ArgString, Help: "the start of the window: an RFC 3339 time or a duration back from now like 1h or 7d (default: 24 hours before --until)"},
			{Name: "until", Kind: ArgString, Help: "the end of the window: an RFC 3339 time or a duration back from now like 1h or 7d (default: now)"},
			{Name: "interval", Kind: ArgString, Help: "also split the window into UTC buckets: hour, day or week"},
			{Name: "compare", Kind: ArgString, Help: "also answer an earlier window and the change: previous or week"},
			{Name: "order", Kind: ArgString, Help: "what ranks the keys: a measure for lowest first, -measure for highest first, delta:measure for most grown (default: -the first measure)"},
			{Name: "limit", Kind: ArgInt, Help: "the top keys kept, 1 to 50 (default 10); the rest is one _other row"},
			{Name: "view", Kind: ArgString, Help: "run this saved view; the other flags given override the view's"},
			{Name: "calls", Kind: ArgBool, Help: "count one row per call (its last attempt) instead of one row per attempt"},
			{Name: "raw", Kind: ArgBool, Help: "read the ledger rows, never the hourly rollups"},
		},
		Build: func(v Values) (Request, error) {
			if v.String("measure") == "" && v.String("view") == "" {
				return Request{}, errors.New("give --measure, or --view to run a saved view")
			}
			q := core.QuerySpec{
				Measures: commaList(v.String("measure")),
				By:       commaList(v.String("by")),
				Where:    v.String("where"),
				Interval: v.String("interval"),
				Compare:  v.String("compare"),
				Order:    v.String("order"),
				Raw:      v.Bool("raw"),
				Saved:    v.String("view"),
			}
			if v.Bool("calls") {
				q.Grain = core.GrainCalls
			}
			if v.Has("limit") {
				q.Limit = v.Int("limit")
			}
			now := time.Now()
			for _, f := range []struct {
				flag string
				dst  *time.Time
			}{{"since", &q.Since}, {"until", &q.Until}} {
				if !v.Has(f.flag) {
					continue
				}
				t, err := queryTime(f.flag, v.String(f.flag), now)
				if err != nil {
					return Request{}, err
				}
				if *f.dst, err = time.Parse(time.RFC3339, t); err != nil {
					return Request{}, err
				}
			}
			return Request{Method: "POST", Path: "/admin/v1/query", Body: q}, nil
		},
		Print: printQuery,
	})
}

// commaList splits s on commas, with spaces trimmed and blanks dropped; nil when nothing is left.
func commaList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// queryTime turns a --since or --until value into RFC 3339: an RFC 3339 time is kept as given; a whole
// number followed by m, h or d (a day is 24 hours) is now minus that, in UTC. Anything else is the error
// "--<flag> takes an RFC 3339 time or a duration like 1h or 7d". Other commands use it for the same flags.
func queryTime(flag, value string, now time.Time) (string, error) {
	if _, err := time.Parse(time.RFC3339, value); err == nil {
		return value, nil
	}
	bad := fmt.Errorf("--%s takes an RFC 3339 time or a duration like 1h or 7d", flag)
	if len(value) < 2 {
		return "", bad
	}
	var unit time.Duration
	switch value[len(value)-1] {
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	default:
		return "", bad
	}
	digits := value[:len(value)-1]
	if strings.Trim(digits, "0123456789") != "" {
		return "", bad // a sign, a fraction or a space is not a whole number
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n > math.MaxInt64/int64(unit) {
		return "", bad
	}
	return now.Add(-time.Duration(n) * unit).UTC().Format(time.RFC3339), nil
}

// printQuery prints a QueryResult as a text/tabwriter table: one column per entry of columns, in order, named in
// upper case; one line per row, its keys then its values; then a TOTAL line from totals, with the keys blank.
// A null value prints -, a usd value with nine decimals and the trailing zeros trimmed, a count as a whole
// number. With no key or time column, a leading column holds only the word TOTAL. No rows prints
// "no calls in this window".
func printQuery(w io.Writer, body []byte) error {
	var res core.QueryResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	if len(res.Rows) == 0 {
		_, err := fmt.Fprintln(w, "no calls in this window")
		return err
	}
	var keys int
	var units []string
	for _, c := range res.Columns {
		if c.Kind == "measure" {
			units = append(units, c.Unit)
		} else {
			keys++
		}
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var cells []string
	if keys == 0 {
		cells = append(cells, "")
	}
	for _, c := range res.Columns {
		cells = append(cells, strings.ToUpper(c.Name))
	}
	fmt.Fprintln(tw, strings.Join(cells, "\t"))
	line := func(label string, r core.QueryRow) {
		cells := make([]string, 0, keys+len(r.Values)+1)
		switch {
		case keys == 0:
			cells = append(cells, label)
		case label != "":
			cells = append(cells, label)
			for range keys - 1 {
				cells = append(cells, "")
			}
		default:
			cells = append(cells, r.Keys...)
		}
		for i, v := range r.Values {
			unit := ""
			if i < len(units) {
				unit = units[i]
			}
			cells = append(cells, queryValue(v, unit))
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	for _, r := range res.Rows {
		line("", r)
	}
	line("TOTAL", res.Totals)
	return tw.Flush()
}

// queryValue prints one value of a result: - for null, a usd value with nine decimals and the trailing zeros
// trimmed, a count as a whole number, anything else as it is.
func queryValue(v *float64, unit string) string {
	switch {
	case v == nil:
		return "-"
	case unit == core.UnitUSD:
		s := strings.TrimRight(strconv.FormatFloat(*v, 'f', 9, 64), "0")
		return strings.TrimSuffix(s, ".")
	case unit == core.UnitCount:
		return strconv.FormatFloat(*v, 'f', 0, 64)
	default:
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
}
