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

// bobr sessions list|show and bobr users list|show: GET /admin/v1/sessions and /admin/v1/users. Observability
// task 48.

func init() {
	// page is the arguments of a list: the window, the page size and the cursor.
	page := func(what string) []Arg {
		return []Arg{
			{Name: "since", Kind: ArgString, Help: "only what started at or after this time: RFC 3339, or a duration back from now like 1h or 7d"},
			{Name: "until", Kind: ArgString, Help: "only what started before this time: RFC 3339, or a duration back from now"},
			{Name: "limit", Kind: ArgInt, Help: what + " per page, 1 to 200 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next_cursor of the page before"},
		}
	}
	register(Command{
		Path:    []string{"sessions", "list"},
		Summary: "List sessions: the traces that share a session id, and its calls outside traces",
		Args: append([]Arg{{Name: "where", Kind: ArgString,
			Help: "the session filter: user, env, tag and cost, like 'user:user-7 cost:>0.5'"}}, page("sessions")...),
		Build: func(v Values) (Request, error) { return listRequest(v, "/admin/v1/sessions") },
		Print: printSessions,
	})
	register(Command{
		Path:    []string{"sessions", "show"},
		Summary: "Show one session: its traces in start order with their input and output, and its calls outside traces",
		Args:    []Arg{{Name: "session-id", Kind: ArgString, Positional: true, Required: true, Help: "the session id"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/sessions/" + url.PathEscape(v.String("session-id"))}, nil
		},
		Print: printSession,
	})
	register(Command{
		Path:    []string{"users", "list"},
		Summary: "List the user ids traces carry, with their traces, sessions, cost and errors",
		Args:    page("users"),
		Build:   func(v Values) (Request, error) { return listRequest(v, "/admin/v1/users") },
		Print:   printUsers,
	})
	register(Command{
		Path:    []string{"users", "show"},
		Summary: "Show one user: their traces, sessions, cost and errors, and their sessions",
		Args:    []Arg{{Name: "user-id", Kind: ArgString, Positional: true, Required: true, Help: "the user id"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/users/" + url.PathEscape(v.String("user-id"))}, nil
		},
		Print: printUser,
	})
}

// listRequest is a GET of a session or user list: --where as q, --since and --until as RFC 3339, the rest as given.
func listRequest(v Values, path string) (Request, error) {
	q := url.Values{}
	if s := v.String("where"); s != "" {
		q.Set("q", s)
	}
	now := time.Now()
	for _, k := range []string{"since", "until"} {
		if s := v.String(k); s != "" {
			t, err := queryTime(k, s, now)
			if err != nil {
				return Request{}, err
			}
			q.Set(k, t)
		}
	}
	if s := v.String("cursor"); s != "" {
		q.Set("cursor", s)
	}
	if v.Has("limit") {
		q.Set("limit", strconv.Itoa(v.Int("limit")))
	}
	return Request{Method: "GET", Path: path, Query: q}, nil
}

// costText is a cost as the trace list prints it.
func costText(c float64) string { return strconv.FormatFloat(c, 'f', -1, 64) }

// timeText is a time as the trace list prints it.
func timeText(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// printSessions prints one line per session, then the next cursor when there is one.
func printSessions(w io.Writer, body []byte) error {
	var ans struct {
		Sessions   []core.SessionSummary `json:"sessions"`
		NextCursor string                `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if err := sessionRows(w, ans.Sessions); err != nil {
		return err
	}
	return cursorLine(w, ans.NextCursor)
}

// sessionRows prints the session table.
func sessionRows(w io.Writer, sessions []core.SessionSummary) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tFIRST\tLAST\tTRACES\tCALLS\tCOST\tERRORS\tUSER")
	for _, s := range sessions {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\t%d\t%s\n", s.SessionID, timeText(s.FirstAt), timeText(s.LastAt), s.Traces,
			s.Calls, costText(s.CostUSD), s.Errors, s.UserID)
	}
	return tw.Flush()
}

// cursorLine prints the next cursor when there is one.
func cursorLine(w io.Writer, next string) error {
	if next == "" {
		return nil
	}
	_, err := fmt.Fprintf(w, "next cursor: %s\n", next)
	return err
}

// printSession prints a session's line, its traces and its calls outside traces. The text is only in --json.
func printSession(w io.Writer, body []byte) error {
	var ans struct {
		Session core.SessionSummary `json:"session"`
		Traces  []core.TraceSummary `json:"traces"`
		Calls   []core.CallRow      `json:"calls"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	s := ans.Session
	fmt.Fprintf(w, "SESSION %s  traces %d  calls %d  cost %s  errors %d  user %s\n\nTRACES\n", s.SessionID, s.Traces,
		s.Calls, costText(s.CostUSD), s.Errors, s.UserID)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "START\tTRACE\tNAME\tSTATUS\tDURATION\tCOST")
	for _, t := range ans.Traces {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", timeText(t.StartedAt), t.TraceID, t.Name, t.Status,
			time.Duration(t.DurationMS)*time.Millisecond, costText(t.CostUSD))
	}
	if err := tw.Flush(); err != nil || len(ans.Calls) == 0 {
		return err
	}
	fmt.Fprint(w, "\nCALLS\n")
	fmt.Fprintln(tw, "START\tCALL\tOPERATION\tSTATUS\tCOST")
	for _, c := range ans.Calls {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", timeText(c.StartedAt), c.CallID, c.Operation, c.Status, costText(c.CostUSD))
	}
	return tw.Flush()
}

// printUsers prints one line per user, then the next cursor when there is one.
func printUsers(w io.Writer, body []byte) error {
	var ans struct {
		Users      []core.UserSummary `json:"users"`
		NextCursor string             `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "USER\tTRACES\tSESSIONS\tCOST\tERRORS\tFIRST\tLAST")
	for _, u := range ans.Users {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%d\t%s\t%s\n", u.UserID, u.Traces, u.Sessions, costText(u.CostUSD), u.Errors,
			timeText(u.FirstAt), timeText(u.LastAt))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	return cursorLine(w, ans.NextCursor)
}

// printUser prints a user's line, then its sessions.
func printUser(w io.Writer, body []byte) error {
	var ans struct {
		User     core.UserSummary      `json:"user"`
		Sessions []core.SessionSummary `json:"sessions"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	u := ans.User
	fmt.Fprintf(w, "USER %s  traces %d  sessions %d  cost %s  errors %d\n\nSESSIONS\n", u.UserID, u.Traces, u.Sessions,
		costText(u.CostUSD), u.Errors)
	return sessionRows(w, ans.Sessions)
}
