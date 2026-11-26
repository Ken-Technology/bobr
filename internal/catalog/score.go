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

// scoreInput is one score of POST /v1/scores, with only the fields given.
type scoreInput struct {
	CallID     string   `json:"call_id"`
	Name       string   `json:"name"`
	Value      *float64 `json:"value,omitempty"`
	Choice     string   `json:"choice,omitempty"`
	Comment    string   `json:"comment,omitempty"`
	ExternalID string   `json:"external_id,omitempty"`
}

func init() {
	// A score is data, not a registry change: neither command is a Write. score add Mutates.
	register(Command{
		Path:    []string{"score", "add"},
		Summary: "Score one call by hand, such as a thumbs up (stored with source feedback)",
		Mutates: true,
		Args: []Arg{
			{Name: "call", Kind: ArgString, Required: true, Help: "the call to score (X-Bobr-Call-Id)"},
			{Name: "name", Kind: ArgString, Required: true, Help: "the score's name, such as user_rating"},
			{Name: "value", Kind: ArgFloat, Help: "a number; set --value or --choice"},
			{Name: "choice", Kind: ArgString, Help: "a choice, such as good; set --value or --choice"},
			{Name: "comment", Kind: ArgString, Help: "a note, sealed at rest and dropped when the call may be sensitive"},
			{Name: "external-id", Kind: ArgString, Help: "an id that makes a repeat replace the score, so a retry is safe"},
		},
		Build: func(v Values) (Request, error) {
			s := scoreInput{CallID: v.String("call"), Name: v.String("name"), Choice: v.String("choice"),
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
			_, err := fmt.Fprintf(w, "score %s on call %s: %s\nnext: bobr score list --call %s\n", s.Name, s.CallID, callScoreText(s), s.CallID)
			return err
		},
	})

	register(Command{
		Path:    []string{"score", "list"},
		Summary: "List every score on one call, oldest first, whatever its source",
		Args: []Arg{
			{Name: "call", Kind: ArgString, Required: true, Help: "the call (X-Bobr-Call-Id)"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/calls/" + url.PathEscape(v.String("call")) + "/scores"}, nil
		},
		Print: printScores,
	})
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
// ("-" for none of each), and created time. No scores prints "no scores on this call".
func printScores(w io.Writer, body []byte) error {
	var ans struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Scores) == 0 {
		// Print sees only the answer, which names no call when it is empty.
		_, err := fmt.Fprintln(w, "no scores on this call")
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
	return tw.Flush()
}
