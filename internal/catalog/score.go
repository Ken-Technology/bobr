// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// scoreInput is one score of POST /v1/scores, with only the fields given.
type scoreInput struct {
	CallID     string   `json:"call_id,omitempty"`
	TraceID    string   `json:"trace_id,omitempty"`
	SpanID     string   `json:"span_id,omitempty"`
	SessionID  string   `json:"session_id,omitempty"`
	Name       string   `json:"name"`
	Value      *float64 `json:"value,omitempty"`
	Choice     string   `json:"choice,omitempty"`
	Comment    string   `json:"comment,omitempty"`
	ExternalID string   `json:"external_id,omitempty"`
}

func init() {
	// A score is data, not a registry change: no command is a Write. score add Mutates, and score delete is
	// Destructive.
	register(Command{
		Path:    []string{"score", "add"},
		Summary: "Score one call, trace, span or session by hand, such as a thumbs up (stored with source feedback)",
		Mutates: true,
		OneOf:   scoreTargets,
		Args: append(scoreTargetArgs("to score"),
			Arg{Name: "name", Kind: ArgString, Required: true, Help: "the score's name, such as user_rating"},
			Arg{Name: "value", Kind: ArgFloat, Help: "a number; set --value or --choice"},
			Arg{Name: "choice", Kind: ArgString, Help: "a choice, such as good; set --value or --choice"},
			Arg{Name: "comment", Kind: ArgString, Help: "a note, sealed at rest and dropped when the target may be sensitive"},
			Arg{Name: "external-id", Kind: ArgString, Help: "an id that makes a repeat replace the score, so a retry is safe"},
		),
		Build: func(v Values) (Request, error) {
			if err := checkScoreTarget(v); err != nil {
				return Request{}, err
			}
			s := scoreInput{CallID: v.String("call"), TraceID: v.String("trace"), SpanID: v.String("span"),
				SessionID: v.String("session"), Name: v.String("name"), Choice: v.String("choice"),
				Comment: v.String("comment"), ExternalID: v.String("external-id")}
			if v.Has("value") {
				x := v.Float("value")
				s.Value = &x
			}
			return Request{Method: "POST", Path: "/v1/scores", Body: map[string][]scoreInput{"scores": {s}}}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Scores []core.Score `json:"scores"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			if len(ans.Scores) == 0 {
				return fmt.Errorf("the answer holds no score")
			}
			s := ans.Scores[0]
			on, next := "call "+s.CallID, "--call "+s.CallID
			switch {
			case s.SessionID != "":
				on, next = "session "+s.SessionID, "--session "+s.SessionID
			case s.SpanID != "":
				on, next = "trace "+s.TraceID+" span "+s.SpanID, "--trace "+s.TraceID
			case s.TraceID != "":
				on, next = "trace "+s.TraceID, "--trace "+s.TraceID
			}
			_, err := fmt.Fprintf(w, "score %s on %s: %s\nnext: bobr score list %s\n", s.Name, on, callScoreText(s), next)
			return err
		},
	})

	register(Command{
		Path: []string{"score", "list"},
		Summary: "List every score on one call, trace (its spans' and calls' too), span or session, oldest first, whatever its source; " +
			"a trace's or a session's 1,000 a page",
		Args: append(scoreTargetArgs("whose scores to list"),
			Arg{Name: "after", Kind: ArgString, Help: "with --trace or --session: the next page, the next_cursor the page before printed"}),
		OneOf: scoreTargets,
		Build: func(v Values) (Request, error) {
			if err := checkScoreTarget(v); err != nil {
				return Request{}, err
			}
			var req Request
			switch {
			case v.Has("trace"):
				req = Request{Method: "GET", Path: "/admin/v1/traces/" + url.PathEscape(v.String("trace")) + "/scores"}
				if v.Has("span") {
					req.Query = url.Values{"span": {v.String("span")}}
				}
			case v.Has("session"):
				req = Request{Method: "GET", Path: "/admin/v1/sessions/" + url.PathEscape(v.String("session")) + "/scores"}
			case v.Has("after"):
				return Request{}, errors.New("--after pages a trace's or a session's scores: a call's come in one page")
			default:
				return Request{Method: "GET", Path: "/admin/v1/calls/" + url.PathEscape(v.String("call")) + "/scores"}, nil
			}
			if v.Has("after") {
				if req.Query == nil {
					req.Query = url.Values{}
				}
				req.Query.Set("after", v.String("after"))
			}
			return req, nil
		},
		Print: printScores,
	})

	register(Command{
		Path:        []string{"score", "delete"},
		Summary:     "Withdraw a score an app posted (source feedback), by its id or its external id, such as a cleared rating",
		Destructive: true,
		// No OneOf: id is positional, so Build checks it, as traces delete checks its trace-id against --where.
		Args: []Arg{
			{Name: "id", Kind: ArgString, Positional: true, Help: "the score's id, from bobr score list --json"},
			{Name: "external-id", Kind: ArgString, Help: "the external id the score was posted with, instead of its id"},
		},
		Build: func(v Values) (Request, error) {
			switch {
			case v.Has("id") == v.Has("external-id"):
				return Request{}, errors.New("name the score by its id or by --external-id")
			case v.Has("id"):
				return Request{Method: "DELETE", Path: "/v1/scores/" + url.PathEscape(v.String("id"))}, nil
			}
			return Request{Method: "DELETE", Path: "/v1/scores", Query: url.Values{"external_id": {v.String("external-id")}}}, nil
		},
		PrintArgs: func(w io.Writer, v Values, _ []byte) error {
			what := v.String("id")
			if what == "" {
				what = "with external id " + v.String("external-id")
			}
			_, err := fmt.Fprintf(w, "score %s deleted\n", what)
			return err
		},
	})
}

// scoreTargets are the arguments of which score add and score list take exactly one.
var scoreTargets = []string{"call", "trace", "session"}

// scoreTargetArgs are the targets of score add and score list: one of --call, --trace and --session,
// and --span only with --trace. what ends each help.
func scoreTargetArgs(what string) []Arg {
	return []Arg{
		{Name: "call", Kind: ArgString, Help: "the call " + what + " (X-Bobr-Call-Id)"},
		{Name: "trace", Kind: ArgString, Help: "the trace " + what + ", 32 lowercase hex"},
		{Name: "span", Kind: ArgString, Help: "with --trace: the span of it " + what + ", 16 lowercase hex"},
		{Name: "session", Kind: ArgString, Help: "the session " + what},
	}
}

// checkScoreTarget answers a usage error unless v names exactly one of call, trace and session, and span
// only with trace.
func checkScoreTarget(v Values) error {
	n := 0
	for _, name := range []string{"call", "trace", "session"} {
		if v.Has(name) {
			n++
		}
	}
	switch {
	case n != 1:
		return errors.New("name one target: --call, --trace or --session")
	case v.Has("span") && !v.Has("trace"):
		return errors.New("--span needs --trace")
	}
	return nil
}

// callScoreText is a score's value, else its choice, else its state.
func callScoreText(s core.Score) string {
	switch {
	case s.Value != nil:
		return strconv.FormatFloat(*s.Value, 'g', -1, 64)
	case s.Choice != "":
		return s.Choice
	}
	return s.State
}

// printScores prints one line per score: its name, criterion, source, value or choice, judge and version
// ("-" for none of each), and created time, then "more: --after <cursor>" when another page follows. No
// scores prints "no scores".
func printScores(w io.Writer, body []byte) error {
	var ans struct {
		Scores     []core.Score `json:"scores"`
		NextCursor string       `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Scores) == 0 {
		// Print sees only the answer, which names no call, trace or session when it is empty.
		_, err := fmt.Fprintln(w, "no scores")
		return err
	}
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, s := range ans.Scores {
		judge := s.Judge
		if judge != "" && s.JudgeVersion > 0 {
			judge += " v" + strconv.FormatInt(s.JudgeVersion, 10)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, dash(s.Criterion), s.Source, callScoreText(s), dash(judge),
			s.CreatedAt.UTC().Format(time.RFC3339))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintf(w, "more: --after %s\n", ans.NextCursor)
		return err
	}
	return nil
}
