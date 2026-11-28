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
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budget explain, preview and recount: a budget anyone can audit against the ledger, and try before it is saved.

func init() {
	nameArg := Arg{Name: "name", Kind: ArgString, Required: true, Positional: true, Help: "the budget"}
	register(Command{
		Path:    []string{"budget", "explain"},
		Summary: "Show which ledger rows a budget counts, in a sentence and in SQL anyone can run, and its counter against the ledger",
		Args:    []Arg{nameArg},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/budgets/" + url.PathEscape(v.String("name")) + "/explain"}, nil
		},
		Print: printBudgetExplain,
	})
	register(Command{
		Path: []string{"budget", "preview"},
		Summary: "Replay a budget spec that is not saved over the ledger's current and previous windows: spend, burn, when it would " +
			"have crossed each alert and its limit, and the calls after the limit, which a hard budget would have blocked and a soft one " +
			"rerouted or marked over",
		Args: []Arg{
			{Name: "spec", Kind: ArgString, Required: true, Help: `the budget spec, as a JSON object: {"match":{"operation":["support.reply"]},"limit":50}`},
		},
		Build: func(v Values) (Request, error) {
			spec, err := jsonObject(v.String("spec"))
			if err != nil {
				return Request{}, fmt.Errorf("--spec must be a JSON object: %v", err)
			}
			return Request{Method: "POST", Path: "/admin/v1/budget-preview", Body: spec}, nil
		},
		Print: printBudgetPreview,
	})
	register(Command{
		Path:    []string{"budget", "recount"},
		Summary: "Count a budget's current window again from the ledger; it changes no config, so it writes no change row and has no dry run",
		// It stores the new count, so its MCP tool is not read-only.
		Mutates: true,
		Args: []Arg{nameArg,
			// Not Required: an MCP tool requires reason only when it is a Write; Build refuses a missing one.
			{Name: "reason", Kind: ArgString, Help: "why you recount, required; the server logs it"},
			{Name: "on-behalf-of", Kind: ArgString, Help: "the issue or person this recount is for"},
		},
		Build: func(v Values) (Request, error) {
			reason := strings.TrimSpace(v.String("reason"))
			if reason == "" {
				return Request{}, errors.New("--reason is required")
			}
			header := map[string]string{core.HeaderReason: reason}
			if o := strings.TrimSpace(v.String("on-behalf-of")); o != "" {
				header[core.HeaderOnBehalf] = o
			}
			return Request{Method: "POST", Path: "/admin/v1/budgets/" + url.PathEscape(v.String("name")) + "/recount", Header: header}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var r struct {
				Name    string `json:"name"`
				DefHash string `json:"def_hash"`
			}
			if err := json.Unmarshal(body, &r); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "recounted budget %s, definition %s\n", r.Name, r.DefHash)
			return err
		},
	})
}

// budgetNumber writes a counter or spend in plain decimals, to the 9 decimals the counter keeps, without
// trailing zeros: 0.000132, not 0.00013199999999999998.
func budgetNumber(f float64) string {
	s := strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(f, 'f', 9, 64), "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

func printBudgetExplain(w io.Writer, body []byte) error {
	var e core.BudgetExplain
	if err := json.Unmarshal(body, &e); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s\ncounter %s  ledger %s  drift %s\n\n%s\n",
		e.Sentence, budgetNumber(e.Counter), budgetNumber(e.Ledger), budgetNumber(e.Drift), e.SQL)
	return err
}

func printBudgetPreview(w io.Writer, body []byte) error {
	var p core.BudgetPreview
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	var b strings.Builder
	for i, win := range p.Windows {
		label := "current window"
		if i > 0 {
			label = "previous window"
		}
		b.WriteString(label + " from " + at(win.Start))
		if win.End != nil {
			b.WriteString(" to " + at(*win.End))
		}
		b.WriteString("\n")
		if len(win.Buckets) == 0 {
			b.WriteString("  no spend\n")
		}
		for _, k := range win.Buckets {
			name := k.Bucket
			if name == "" {
				name = "(all)"
			}
			fmt.Fprintf(&b, "  %s  spent %s of %s", name, budgetNumber(k.Spent), budgetNumber(k.Limit))
			for _, c := range k.Crossed {
				fmt.Fprintf(&b, "  %s at %s", budgetNumber(c.Fraction), at(c.At))
			}
			if k.ExhaustedAt != nil {
				fmt.Fprintf(&b, "  exhausted at %s", at(*k.ExhaustedAt))
			}
			fmt.Fprintf(&b, "  calls after the limit %d\n", k.CallsAfterLimit)
		}
	}
	b.WriteString("A hard budget would have blocked the calls after the limit; a soft one rerouted them or marked them over.\n")
	_, err := io.WriteString(w, b.String())
	return err
}
