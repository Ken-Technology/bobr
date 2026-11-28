// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"cache", "alerts"},
		Summary: "List the cache's alert events, newest first, with what each notification channel answered",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only events of this operation"},
			{Name: "since", Kind: ArgString, Help: "only events raised since then: a duration back from now (10m, 24h, 7d), " +
				"a date (2026-11-01, midnight UTC) or an RFC 3339 time"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if s := v.String("op"); s != "" {
				q.Set("operation", s)
			}
			if s := v.String("since"); s != "" {
				t, err := cacheTime("since", s, time.Now().UTC())
				if err != nil {
					return Request{}, err
				}
				// cacheTime passes an RFC 3339 value through as given: send it in UTC, keeping any fraction of a second.
				if parsed, err := time.Parse(time.RFC3339, t); err == nil {
					t = parsed.UTC().Format(time.RFC3339Nano)
				}
				q.Set("since", t)
			}
			return Request{Method: "GET", Path: "/admin/v1/cache/alerts", Query: q}, nil
		},
		Print: cacheAlertsPrint,
	})
}

// cacheAlertsPrint prints {"alerts": [...]} as a text/tabwriter table: CREATED (RFC 3339, UTC), TYPE, OPERATION,
// VARIANT and VENDOR ("-" when empty), DAY (YYYY-MM-DD) and DELIVERED, the channel=state pairs sorted by channel
// and joined with "," ("-" when none). No events prints "no cache alerts".
func cacheAlertsPrint(w io.Writer, body []byte) error {
	var ans struct {
		Alerts []core.CacheAlert `json:"alerts"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Alerts) == 0 {
		_, err := fmt.Fprintln(w, "no cache alerts")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CREATED\tTYPE\tOPERATION\tVARIANT\tVENDOR\tDAY\tDELIVERED")
	for _, a := range ans.Alerts {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.CreatedAt.UTC().Format(time.RFC3339), a.Type, a.Operation,
			cmp.Or(a.Variant, "-"), cmp.Or(a.Vendor, "-"), a.Day.UTC().Format(time.DateOnly), cacheAlertDelivered(a.Delivered))
	}
	return tw.Flush()
}

// cacheAlertDelivered is "channel=state" per channel, sorted by channel and joined with ",", or "-" when none.
func cacheAlertDelivered(d map[string]core.CacheAlertDelivery) string {
	if len(d) == 0 {
		return "-"
	}
	pairs := make([]string, 0, len(d))
	for _, ch := range slices.Sorted(maps.Keys(d)) {
		pairs = append(pairs, ch+"="+d[ch].State)
	}
	return strings.Join(pairs, ",")
}
