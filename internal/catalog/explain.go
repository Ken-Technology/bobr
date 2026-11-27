// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr explain cost|cache|errors: each one analytics query that compares a window with the window before and
// ranks the keys by what changed most. Each sends POST /admin/v1/query and changes nothing.

// explainQuery is the query of one explain command.
type explainQuery struct {
	what     string
	summary  string
	grain    string
	measures []string
	order    string
}

var explainQueries = []explainQuery{
	{"cost", "Explain a cost change: what cost most more than in the window before",
		core.GrainAttempts, []string{"cost_usd"}, "delta:cost_usd"},
	{"cache", "Explain a cache change: what lost the most cache hits against the window before. " +
		"For one call's cache outcome, see bobr cache explain",
		core.GrainAttempts, []string{"cache_share", "cache_read_tokens"}, "-delta:cache_share"},
	{"errors", "Explain errors: what failed most more than in the window before",
		core.GrainCalls, []string{"failed_calls", "error_rate"}, "delta:failed_calls"},
}

func init() {
	for _, e := range explainQueries {
		register(Command{
			Path:    []string{"explain", e.what},
			Summary: e.summary,
			Args: []Arg{
				{Name: "since", Kind: ArgString, Default: "1d", Help: "the start of the window: an RFC 3339 time or a duration back from now like 1h or 7d; it is compared with the window of the same length before it"},
				{Name: "by", Kind: ArgString, Default: "operation", Help: "the one dimension to rank, like operation, model or vendor"},
				{Name: "limit", Kind: ArgInt, Default: "10", Help: "the top keys kept, 1 to 50; the rest is one _other row"},
			},
			Build: func(v Values) (Request, error) { return e.build(v, time.Now()) },
			Print: printExplain,
		})
	}
}

// build is the query of e over the window from --since to now.
func (e explainQuery) build(v Values, now time.Time) (Request, error) {
	since, err := queryTime("since", v.String("since"), now)
	if err != nil {
		return Request{}, err
	}
	q := core.QuerySpec{Grain: e.grain, Measures: e.measures, By: []string{v.String("by")}, Compare: "previous", Order: e.order,
		Limit: v.Int("limit")}
	if q.Since, err = time.Parse(time.RFC3339, since); err != nil {
		return Request{}, err
	}
	return Request{Method: "POST", Path: "/admin/v1/query", Body: q}, nil
}

// printExplain prints the answer of an explain query as a table: the key, then the first measure's value, its
// value in the window before and the change, one line per row in the order the server answered. No rows prints
// "no calls in this window or the one before".
func printExplain(w io.Writer, body []byte) error {
	var res core.QueryResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	if len(res.Rows) == 0 {
		_, err := fmt.Fprintln(w, "no calls in this window or the one before")
		return err
	}
	key, measure := "KEY", core.Column{}
	for _, c := range res.Columns {
		switch {
		case c.Kind == "measure" && measure.Name == "":
			measure = c
		case c.Kind == "key" && key == "KEY":
			key = strings.ToUpper(c.Name)
		}
	}
	at := func(vs []*float64) *float64 {
		if len(vs) == 0 {
			return nil
		}
		return vs[0]
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join([]string{key, strings.ToUpper(measure.Name), "PREVIOUS", "CHANGE"}, "\t"))
	for _, r := range res.Rows {
		change := queryValue(at(r.Delta), measure.Unit)
		if d := at(r.Delta); d != nil && *d > 0 {
			change = "+" + change
		}
		fmt.Fprintln(tw, strings.Join([]string{strings.Join(r.Keys, " "), queryValue(at(r.Values), measure.Unit),
			queryValue(at(r.Previous), measure.Unit), change}, "\t"))
	}
	return tw.Flush()
}
