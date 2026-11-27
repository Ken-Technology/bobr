// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"cache", "stats"},
		Summary: "Show the response cache per operation: calls by cache status, hit rate, bypass reasons, saved USD and time, entries and bytes",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only this operation"},
			{Name: "since", Kind: ArgString, Help: "only calls started at or after this: a duration back from now (10m, 7d), a date (2026-10-01, midnight UTC) or an RFC 3339 time (default 7d, or 7 days before --until)"},
			{Name: "until", Kind: ArgString, Help: "only calls started before this: a duration back from now, a date or an RFC 3339 time (default now)"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if s := v.String("op"); s != "" {
				q.Set("operation", s)
			}
			now := time.Now()
			for _, k := range []string{"since", "until"} {
				if s := v.String(k); s != "" {
					t, err := cacheTime(k, s, now)
					if err != nil {
						return Request{}, err
					}
					q.Set(k, t)
				}
			}
			// With --until alone the server takes the 7 days before it; a since of 7 days before now would end
			// the window before it starts for any --until older than that.
			if !q.Has("since") && !q.Has("until") {
				q.Set("since", now.Add(-7*24*time.Hour).UTC().Format(time.RFC3339))
			}
			return Request{Method: "GET", Path: "/admin/v1/cache/stats", Query: q}, nil
		},
		Print: printCacheStats,
	})
	register(Command{
		Path:    []string{"cache", "purge"},
		Summary: "Delete the stored answers of one operation, one tenant, or the whole project",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "delete this operation's stored answers"},
			{Name: "tenant", Kind: ArgString, Help: "delete this tenant's stored answers, and the shared ones its calls wrote"},
			{Name: "all", Kind: ArgBool, Help: "delete every stored answer of the project"},
		},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			body := map[string]any{}
			if s := v.String("op"); s != "" {
				body["operation"] = s
			}
			if s := v.String("tenant"); s != "" {
				body["tenant"] = s
			}
			if v.Bool("all") {
				body["all"] = true
			}
			if len(body) != 1 {
				return Request{}, errors.New("give exactly one of --op, --tenant or --all")
			}
			return Request{Method: "POST", Path: "/admin/v1/cache/purge", Body: body}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans core.CachePurgeResult
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			var err error
			if ans.ChangeID == 0 {
				_, err = fmt.Fprintf(w, "would delete %d stored answers (dry run: nothing was deleted)\n", ans.Deleted)
			} else {
				_, err = fmt.Fprintf(w, "deleted %d stored answers (change %d)\n", ans.Deleted, ans.ChangeID)
			}
			return err
		},
	})
}

// printCacheStats prints core.CacheStats as a text/tabwriter table, one row per operation in the answer's
// order: calls, the counts of hit, miss, refresh, bypass and off, the hit rate as a percentage, saved USD as
// %.6f, saved seconds, entries, bytes, and the bypass reason with the most calls (the first by name on a tie)
// with its count, or "-". No rows prints "no calls or entries in this period".
func printCacheStats(w io.Writer, body []byte) error {
	var ans core.CacheStats
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Operations) == 0 {
		_, err := fmt.Fprintln(w, "no calls or entries in this period")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "OPERATION\tCALLS\tHIT\tMISS\tREFRESH\tBYPASS\tOFF\tHIT_RATE\tSAVED_USD\tSAVED_S\tENTRIES\tBYTES\tTOP_BYPASS")
	for _, r := range ans.Operations {
		top, most := "-", int64(0)
		for reason, n := range r.BypassReasons {
			if n > most || n == most && n > 0 && reason < top {
				top, most = reason, n
			}
		}
		if most > 0 {
			top = fmt.Sprintf("%s (%d)", top, most)
		}
		s := r.Statuses
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%.1f%%\t%.6f\t%.1f\t%d\t%d\t%s\n", r.Operation, r.Calls,
			s[string(core.CacheHit)], s[string(core.CacheMiss)], s[string(core.CacheRefresh)], s[string(core.CacheBypass)],
			s[string(core.CacheOff)], r.HitRate*100, r.SavedUSD, float64(r.SavedMS)/1000, r.Entries, r.Bytes, top)
	}
	return tw.Flush()
}
