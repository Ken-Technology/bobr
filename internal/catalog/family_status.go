// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"family", "status"},
		Summary: "Show where a family stands: its current model, the newer release it waits on and why, and the releases it skips",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the family, such as swift"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/families/" + url.PathEscape(v.String("name")) + "/status"}, nil
		},
		Print: printFamilyStatus,
	})
	register(Command{
		Path:    []string{"family", "moves"},
		Summary: "List a family's moves, newest first, with the predicted monthly change of each",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the family, such as swift"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/families/" + url.PathEscape(v.String("name")) + "/moves"}, nil
		},
		Print: printFamilyMoves,
	})
}

// printFamilyStatus prints the family's line, then what it serves, waits on and skips.
func printFamilyStatus(w io.Writer, body []byte) error {
	var st core.FamilyStatus
	if err := json.Unmarshal(body, &st); err != nil {
		return err
	}
	fmt.Fprintf(w, "family %s: current %s, follow %s, catalog family %s\n", st.Name, st.Current, st.Follow, st.CatalogFamily)
	newest := st.NewestServed
	if newest == "" {
		newest = "none"
	}
	fmt.Fprintf(w, "newest served: %s\n", newest)
	if st.Waiting != nil {
		fmt.Fprintf(w, "waiting: %s: %s\n", st.Waiting.Model, st.Waiting.Reason)
	} else {
		fmt.Fprintln(w, "waiting: nothing")
	}
	skipped := "none"
	if len(st.Skipped) > 0 {
		skipped = strings.Join(st.Skipped, ", ")
	}
	_, err := fmt.Fprintf(w, "skipped: %s\n", skipped)
	return err
}

// printFamilyMoves prints one line per move, newest first.
func printFamilyMoves(w io.Writer, body []byte) error {
	var ans struct {
		Moves []core.Move `json:"moves"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tWHEN\tFROM\tTO\tTRIGGER\tSTATUS\tMONTHLY CHANGE")
	for _, m := range ans.Moves {
		change := "unknown"
		if d := m.Predicted.DeltaMonthlyUSD; d != nil {
			change = estimateDelta(*d)
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", m.ID, m.CreatedAt.UTC().Format(time.RFC3339), m.FromModel, m.ToModel,
			m.Trigger, m.Status, change)
	}
	return tw.Flush()
}
