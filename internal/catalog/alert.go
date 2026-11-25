// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The alert commands read each alert's state and history, and mute one. An alert is written with the generic
// object commands (bobr set alert NAME --spec ...); unmuting, disabling and enabling are bobr set alert NAME --patch.

// Mute limits.
const (
	muteMin = time.Minute
	muteMax = 30 * 24 * time.Hour
)

func init() {
	register(Command{
		Path:    []string{"alert", "status"},
		Summary: "Show each alert's state per series: ok, pending or firing, with its value and calls",
		Args:    []Arg{{Name: "name", Kind: ArgString, Positional: true, Help: "only this alert"}},
		Build: func(v Values) (Request, error) {
			var q url.Values
			if name := v.String("name"); name != "" {
				q = url.Values{"name": {name}}
			}
			return Request{Method: "GET", Path: "/admin/v1/alerts", Query: q}, nil
		},
		Print: printAlertStatus,
	})
	register(Command{
		Path:    []string{"alert", "events"},
		Summary: "List an alert's state changes, newest first, with what each channel answered",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "alert name"},
			{Name: "limit", Kind: ArgInt, Help: "events per page, 1 to 500 (default 50)"},
			{Name: "before", Kind: ArgInt, Help: "only events with an id below this one, for the next page"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			if v.Has("before") {
				q.Set("before", strconv.Itoa(v.Int("before")))
			}
			return Request{Method: "GET", Path: "/admin/v1/alerts/" + url.PathEscape(v.String("name")) + "/events", Query: q}, nil
		},
		Print: printAlertEvents,
	})
	register(Command{
		Path:    []string{"alert", "mute"},
		Summary: "Mute an alert for a while: it keeps its states and events but sends no notification",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "alert name"},
			{Name: "for", Kind: ArgString, Required: true, Help: "how long, from 1m to 30d, like 90m, 1h or 7d"},
		},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			d, err := muteFor(v.String("for"))
			if err != nil {
				return Request{}, err
			}
			until := time.Now().UTC().Add(d).Format(time.RFC3339)
			return Request{Method: "PATCH", Path: objectPath(core.KindAlert, v.String("name")),
				Body: map[string]any{"patch": map[string]any{"muted_until": until, "mute_reason": strings.TrimSpace(v.String("reason"))}}}, nil
		},
		Print: printWrite,
	})
}

// muteFor parses --for: a Go duration (90m) or a whole number of days (7d), from 1 minute to 30 days.
func muteFor(s string) (time.Duration, error) {
	bad := errors.New("--for takes a duration from 1m to 30d, like 1h or 7d")
	var d time.Duration
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 || n > 30 {
			return 0, bad
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, bad
		}
	}
	if d < muteMin || d > muteMax {
		return 0, bad
	}
	return d, nil
}

// printAlertStatus prints one line per series of each alert. An alert with no states prints one line "no data"; one
// past the limit "not evaluated"; one whose where does not parse "bad filter: <message>"; a disabled one "off". A
// muted alert adds " (muted)" to its state.
func printAlertStatus(w io.Writer, body []byte) error {
	var ans struct {
		Alerts []struct {
			Name       string            `json:"name"`
			Spec       core.AlertSpec    `json:"spec"`
			States     []core.AlertState `json:"states"`
			OverLimit  bool              `json:"over_limit"`
			WhereError string            `json:"where_error"`
		} `json:"alerts"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	now := time.Now()
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ALERT\tSTATE\tSERIES\tVALUE\tCALLS\tSINCE")
	for _, a := range ans.Alerts {
		muted := ""
		if a.Spec.MutedUntil != nil && a.Spec.MutedUntil.After(now) {
			muted = " (muted)"
		}
		one := ""
		switch {
		case a.Spec.Disabled:
			one = "off"
		case a.OverLimit:
			one = "not evaluated"
		case a.WhereError != "":
			one = "bad filter: " + a.WhereError
		case len(a.States) == 0:
			one = "no data"
		}
		if one != "" {
			fmt.Fprintf(tw, "%s\t%s%s\t-\t-\t-\t-\n", a.Name, one, muted)
			continue
		}
		for _, s := range a.States {
			fmt.Fprintf(tw, "%s\t%s%s\t%s\t%s\t%d\t%s\n", a.Name, s.State, muted, dash(s.Series),
				alertNumber(s.Value), s.Calls, s.Since.UTC().Format(time.RFC3339))
		}
	}
	return tw.Flush()
}

// printAlertEvents prints one line per event, its channels as name=answer, comma-separated.
func printAlertEvents(w io.Writer, body []byte) error {
	var ans struct {
		Events []core.AlertEvent `json:"events"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "AT\tSERIES\tFROM\tTO\tVALUE\tTHRESHOLD\tCHANNELS")
	for _, e := range ans.Events {
		var channels []string
		for name, answer := range e.Channels {
			channels = append(channels, name+"="+answer)
		}
		slices.Sort(channels)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", e.At.UTC().Format(time.RFC3339), dash(e.Series), e.From, e.To,
			alertNumber(e.Value), alertNumber(e.Threshold), dash(strings.Join(channels, ",")))
	}
	return tw.Flush()
}

// alertNumber writes a value short and without an exponent: at most six significant digits, so 5200000, not 5.2e+06.
func alertNumber(v float64) string {
	short, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 6, 64), 64)
	return strconv.FormatFloat(short, 'f', -1, 64)
}
