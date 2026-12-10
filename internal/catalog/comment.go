// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The comment commands: a person's note on a trace, a span of it, or a session. A comment is data, not a
// registry change: none is a Write. add Mutates, and delete is Destructive.

// commentTargets are the arguments of which add and list take exactly one.
var commentTargets = []string{"trace", "session"}

// commentTargetArgs are the arguments that name a comment's target.
var commentTargetArgs = []Arg{
	{Name: "trace", Kind: ArgString, Help: "a trace id, 32 lowercase hex"},
	{Name: "span", Kind: ArgString, Help: "with --trace: a span id of that trace, 16 lowercase hex"},
	{Name: "session", Kind: ArgString, Help: "a session id; give --trace or --session"},
}

func init() {
	register(Command{
		Path:    []string{"comment", "add"},
		Summary: "Comment on a trace, a span of it, or a session; the text is sealed at rest, and refused on a sensitive trace or session",
		Mutates: true,
		OneOf:   commentTargets,
		Args: append(append([]Arg{}, commentTargetArgs...),
			Arg{Name: "text", Kind: ArgString, Required: true, Stdin: true, Help: "the comment, 1 to 4000 characters; - reads it from standard input"},
			Arg{Name: "at", Kind: ArgString, Help: "when the comment was first made, an RFC 3339 time, for history from another tool; needs an admin key"},
			Arg{Name: "author", Kind: ArgString, Help: "who made it, 1 to 128 characters (default: your key); needs an admin key"}),
		Build: func(v Values) (Request, error) {
			if err := commentTarget(v); err != nil {
				return Request{}, err
			}
			body := map[string]string{
				"trace_id": v.String("trace"), "span_id": v.String("span"), "session_id": v.String("session"), "text": v.String("text"),
			}
			if at := v.String("at"); at != "" {
				if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
					return Request{}, fmt.Errorf("--at must be an RFC 3339 time, like 2025-03-01T10:00:00Z")
				}
				body["at"] = at
			}
			if author := v.String("author"); author != "" {
				body["author"] = author
			}
			return Request{Method: "POST", Path: "/admin/v1/comments", Body: body}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var c core.TraceComment
			if err := json.Unmarshal(body, &c); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "comment %s on %s\nnext: bobr comment list %s\n", c.ID, commentOn(c.TraceID, c.SpanID, c.SessionID),
				commentFlags(c.TraceID, c.SessionID))
			return err
		},
	})
	register(Command{
		Path:    []string{"comment", "list"},
		Summary: "List the comments on a trace (and its spans), a span of it, or a session, oldest first, at most 500",
		Args:    commentTargetArgs,
		OneOf:   commentTargets,
		Build: func(v Values) (Request, error) {
			if err := commentTarget(v); err != nil {
				return Request{}, err
			}
			q := url.Values{}
			for _, name := range []string{"trace", "span", "session"} {
				if s := v.String(name); s != "" {
					q.Set(name, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/comments", Query: q}, nil
		},
		Print: printComments,
	})
	register(Command{
		Path:        []string{"comment", "delete"},
		Summary:     "Delete a comment: your own, or any with an admin key",
		Destructive: true,
		Args:        []Arg{{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the comment's id, from bobr comment list --json"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: "/admin/v1/comments/" + url.PathEscape(v.String("id"))}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "comment %s deleted\n", ans.ID)
			return err
		},
	})
}

// commentTarget checks that exactly one of --trace and --session is given, and --span only with --trace.
func commentTarget(v Values) error {
	trace, session := v.String("trace") != "", v.String("session") != ""
	switch {
	case trace == session:
		return fmt.Errorf("name one target: --trace or --session")
	case v.String("span") != "" && !trace:
		return fmt.Errorf("--span needs --trace")
	}
	return nil
}

// commentOn names a comment's target: "trace T", "trace T span S" or "session S".
func commentOn(traceID, spanID, sessionID string) string {
	switch {
	case traceID != "" && spanID != "":
		return "trace " + traceID + " span " + spanID
	case traceID != "":
		return "trace " + traceID
	}
	return "session " + sessionID
}

// commentFlags are the flags of bobr comment list for a target.
func commentFlags(traceID, sessionID string) string {
	if traceID != "" {
		return "--trace " + traceID
	}
	return "--session " + sessionID
}

// printComments prints one line per comment: its time, author and the first line of its text, cut to 200
// characters. Print sees only the answer, which names no target when it is empty, so none prints
// "no comments on this trace or session".
func printComments(w io.Writer, body []byte) error {
	var ans struct {
		Comments []core.TraceComment `json:"comments"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Comments) == 0 {
		_, err := fmt.Fprintln(w, "no comments on this trace or session")
		return err
	}
	for _, c := range ans.Comments {
		line, _, _ := strings.Cut(c.Text, "\n")
		if r := []rune(line); len(r) > 200 {
			line = string(r[:200])
		}
		if _, err := fmt.Fprintf(w, "%s %s: %s\n", c.CreatedAt.UTC().Format(time.RFC3339), c.Author, line); err != nil {
			return err
		}
	}
	return nil
}
