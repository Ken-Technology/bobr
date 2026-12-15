// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"calls", "verdicts"},
		Summary: "Show the verdict rows of an evaluation call: one per item and question",
		Args: []Arg{{Name: "id", Kind: ArgString, Positional: true, Required: true,
			Help: "the call id (the X-Bobr-Call-Id header of the call)"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/calls/" + url.PathEscape(v.String("id")) + "/verdicts"}, nil
		},
		Print: printCallVerdicts,
	})
}

// printCallVerdicts prints the verdict rows as a text/tabwriter table: ITEM, QUESTION, KIND, VALUE, PROBABILITY,
// CONFIDENCE, ABSTAINED and SOURCE, one line per row. VALUE is value_text, else value_num, else empty; an empty
// probability or confidence prints "-". No rows prints "no verdicts".
func printCallVerdicts(w io.Writer, body []byte) error {
	var ans struct {
		Verdicts []core.VerdictRow `json:"verdicts"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Verdicts) == 0 {
		_, err := fmt.Fprintln(w, "no verdicts")
		return err
	}
	num := func(f *float64) string {
		if f == nil {
			return "-"
		}
		return strconv.FormatFloat(*f, 'g', -1, 64)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ITEM\tQUESTION\tKIND\tVALUE\tPROBABILITY\tCONFIDENCE\tABSTAINED\tSOURCE")
	for _, v := range ans.Verdicts {
		value := v.ValueText
		if value == "" && v.ValueNum != nil {
			value = num(v.ValueNum)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%t\t%s\n", verdictCell(v.ItemID), verdictCell(v.QuestionID), verdictCell(v.Kind), verdictCell(value),
			num(v.Probability), num(v.Confidence), v.Abstained, verdictCell(v.Source))
	}
	return tw.Flush()
}

// verdictCell is s with each control character (a tab, a line break, an escape) shown as U+FFFD: item and question ids,
// choices and levels are the caller's strings, and must neither break the table nor reach the terminal as codes.
func verdictCell(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}
