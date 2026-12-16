// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"model", "replace"},
		Summary: "Replace models with another everywhere they are named, in one change set: operations, defaults, overrides, " +
			"budgets, rate limits, pick lists, families and judges",
		Write: true,
		Args: []Arg{
			{Name: "from", Kind: ArgString, Positional: true, Required: true, Help: "the models to replace, comma-separated, like small-1,small-2"},
			{Name: "with", Kind: ArgString, Required: true, Help: "the model that takes their place; a missing one is added as a copy of the first"},
			{Name: "only", Kind: ArgList, Help: "a place id from the dry run, like operation/support.reply#/settings/model; " +
				"repeat for each. Left out: every place but the operations that follow a default"},
			{Name: "thinking", Kind: ArgList, Help: "<place id>=<level>: the thinking level to write there instead of the proposed one"},
			{Name: "catalog", Kind: ArgString, Help: "when --with is added: its catalog identity, like acme/large-1"},
			{Name: "vendor-model", Kind: ArgList, Help: "when --with is added: vendor=id, its id at that vendor; repeat for each vendor"},
		},
		Build: buildReplace,
		Print: printReplace,
	})
}

func buildReplace(v Values) (Request, error) {
	var from []string
	for _, f := range strings.Split(v.String("from"), ",") {
		if f = strings.TrimSpace(f); f != "" {
			from = append(from, f)
		}
	}
	if len(from) == 0 {
		return Request{}, fmt.Errorf("<from> names no model")
	}
	body := map[string]any{"from": from, "to": v.String("with")}
	if only := v.List("only"); len(only) > 0 {
		body["refs"] = only
	}
	pairs := func(flag, want string) (map[string]string, error) {
		out := map[string]string{}
		for _, pair := range v.List(flag) {
			key, val, ok := strings.Cut(pair, "=")
			if key, val = strings.TrimSpace(key), strings.TrimSpace(val); !ok || key == "" || val == "" {
				return nil, fmt.Errorf("--%s %q: want %s", flag, pair, want)
			}
			out[key] = val
		}
		return out, nil
	}
	thinking, err := pairs("thinking", "<place id>=<level>")
	if err != nil {
		return Request{}, err
	}
	if len(thinking) > 0 {
		body["thinking"] = thinking
	}
	ids, err := pairs("vendor-model", "vendor=id")
	if err != nil {
		return Request{}, err
	}
	create := map[string]any{}
	if c := v.String("catalog"); c != "" {
		create["catalog"] = c
	}
	if len(ids) > 0 {
		create["vendor_models"] = ids
	}
	if len(create) > 0 {
		body["create"] = create
	}
	return Request{Method: "POST", Path: "/admin/v1/models/replace", Body: body}, nil
}

// replaceFacts are one model's facts in a replace answer.
type replaceFacts struct {
	Name           string       `json:"name"`
	Exists         bool         `json:"exists"`
	PriceInput     float64      `json:"price_input"`
	PriceOutput    float64      `json:"price_output"`
	Prices         []core.Price `json:"prices"`
	ContextWindow  int          `json:"context_window"`
	ThinkingLevels []string     `json:"thinking_levels"`
	Vendors        []string     `json:"vendors"`
	Tiers          [][]string   `json:"tiers"`
}

// printReplace prints what a replace did or would do, each model's facts, a table of places, then each problem,
// thinking note and warning (a plan note as it is, a store warning after its check's name).
func printReplace(w io.Writer, body []byte) error {
	var ans struct {
		Compare struct {
			From []replaceFacts `json:"from"`
			To   replaceFacts   `json:"to"`
		} `json:"compare"`
		Refs []struct {
			ID           string `json:"id"`
			Field        string `json:"field"`
			Action       string `json:"action"`
			Ticked       bool   `json:"ticked"`
			Thinking     string `json:"thinking"`
			NewThinking  string `json:"new_thinking"`
			ThinkingNote string `json:"thinking_note"`
			Problem      string `json:"problem"`
		} `json:"refs"`
		ChangeSet *struct {
			ID int64 `json:"id"`
		} `json:"change_set"`
		Changes []struct {
			ID int64 `json:"id"`
		} `json:"changes"`
		Refusal  string `json:"refusal"`
		Warnings []struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	var from []string
	for _, f := range ans.Compare.From {
		from = append(from, f.Name)
	}
	to := ans.Compare.To.Name
	what := strings.Join(from, ", ") + " with " + to
	problems := 0
	for _, r := range ans.Refs {
		if r.Ticked && r.Problem != "" {
			problems++
		}
	}
	switch n := len(ans.Changes); {
	case problems == 1:
		fmt.Fprintf(w, "replacing %s is refused: 1 place cannot take %s; leave it out with --only\n", what, to)
	case problems > 1:
		fmt.Fprintf(w, "replacing %s is refused: %d places cannot take %s; leave them out with --only\n", what, problems, to)
	case ans.Refusal != "": // an operation left out that blocks it, or the store's own check
		fmt.Fprintf(w, "replacing %s is refused: %s\n", what, ans.Refusal)
	case n == 0:
		fmt.Fprintf(w, "replacing %s changes nothing\n", what)
	case ans.Changes[0].ID == 0:
		fmt.Fprintf(w, "dry run: replacing %s would change %s; nothing was written\n", what, countObjects(n))
	case ans.ChangeSet != nil:
		fmt.Fprintf(w, "replaced %s: %s changed in change set %d\n", what, countObjects(n), ans.ChangeSet.ID)
	default:
		fmt.Fprintf(w, "replaced %s: %s changed (change %d)\n", what, countObjects(n), ans.Changes[0].ID)
	}
	for _, f := range append(ans.Compare.From, ans.Compare.To) {
		window := "unknown"
		if f.ContextWindow > 0 {
			window = strconv.Itoa(f.ContextWindow)
		}
		price := fmt.Sprintf("%g/%g", f.PriceInput, f.PriceOutput)
		if len(f.Prices) > 1 {
			price = rateRange(f.Prices, func(p core.Price) float64 { return p.Input }) + "/" +
				rateRange(f.Prices, func(p core.Price) float64 { return p.Output })
		}
		vendors := listOr(f.Vendors, "none")
		if len(f.Tiers) > 0 {
			var ts []string
			for _, t := range f.Tiers {
				ts = append(ts, strings.Join(t, ", "))
			}
			vendors = strings.Join(ts, " -> ")
		}
		line := fmt.Sprintf("%s: %s USD per million tokens in/out; context %s; thinking %s; vendors %s",
			f.Name, price, window, listOr(f.ThinkingLevels, "none"), vendors)
		if !f.Exists && len(from) > 0 {
			line += "; added as a copy of " + from[0]
		}
		fmt.Fprintln(w, line)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PLACE\tFIELD\tCHANGE\tTHINKING")
	for _, r := range ans.Refs {
		change, thinking := r.Action, r.NewThinking
		if !r.Ticked {
			change = "skipped"
		}
		if r.Thinking != "" && r.Thinking != r.NewThinking {
			thinking = r.Thinking + " -> " + cmp.Or(r.NewThinking, "none")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, r.Field, change, thinking)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, r := range ans.Refs {
		if r.Problem != "" {
			fmt.Fprintf(w, "problem: %s: %s\n", r.ID, r.Problem)
		}
		if r.ThinkingNote != "" {
			fmt.Fprintf(w, "note: %s: %s\n", r.ID, r.ThinkingNote)
		}
	}
	for _, c := range ans.Warnings {
		if c.Name == "replace" { // the plan's own notes read on their own
			fmt.Fprintf(w, "warn: %s\n", c.Message)
		} else {
			fmt.Fprintf(w, "warn: %s: %s\n", c.Name, c.Message)
		}
	}
	return nil
}

// countObjects is n with the word object, singular or plural.
func countObjects(n int) string {
	if n == 1 {
		return "1 object"
	}
	return fmt.Sprintf("%d objects", n)
}

// listOr is list joined by ", ", or none when it is empty.
// rateRange is one rate across prices: "0.2", or "0.11-0.2" when they differ; rates of 0 are left out.
func rateRange(prices []core.Price, rate func(core.Price) float64) string {
	lo, hi := 0.0, 0.0
	for _, p := range prices {
		if v := rate(p); v > 0 {
			if lo == 0 || v < lo {
				lo = v
			}
			hi = max(hi, v)
		}
	}
	if lo == hi {
		return fmt.Sprintf("%g", lo)
	}
	return fmt.Sprintf("%g-%g", lo, hi)
}

func listOr(list []string, none string) string {
	if len(list) == 0 {
		return none
	}
	return strings.Join(list, ", ")
}
