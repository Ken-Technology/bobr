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

	"github.com/Ken-Technology/bobr/internal/core"
)

// The inbox commands: bobr inbox list, dismiss, apply, follow-price, add-model, apply-limits, release and undo. Each is
// an MCP tool too: inbox_list, inbox_dismiss, inbox_apply, inbox_follow_price, inbox_add_model, inbox_apply_limits,
// inbox_release and inbox_undo.
func init() {
	register(Command{
		Path:    []string{"inbox", "list"},
		Summary: "List the inbox: what needs a decision, and what bobr applied on its own",
		Args: []Arg{
			{Name: "state", Kind: ArgString, Default: "open", Help: "open, auto_applied, applied, dismissed or undone"},
			{Name: "kind", Kind: ArgList, Help: "only items of this kind, like price_change or alert; repeat for more"},
			{Name: "limit", Kind: ArgInt, Help: "items per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page: the cursor the previous page printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			q.Set("state", v.String("state"))
			for _, k := range v.List("kind") {
				q.Add("kind", k)
			}
			if n := v.Int("limit"); n != 0 {
				q.Set("limit", strconv.Itoa(n))
			}
			if c := v.String("cursor"); c != "" {
				q.Set("cursor", c)
			}
			return Request{Method: "GET", Path: "/admin/v1/inbox", Query: q}, nil
		},
		Print: printInboxList,
	})
	register(Command{
		Path:    []string{"inbox", "dismiss"},
		Summary: "Dismiss inbox items, all or none; with undo, restore dismissed ones",
		Args: []Arg{
			{Name: "id", Kind: ArgList, Required: true, Help: "an item's id, from bobr inbox list; repeat for more, at most 200"},
			{Name: "undo", Kind: ArgBool, Help: "restore dismissed items instead of dismissing"},
		},
		Mutates: true, // it stores a dismissal; it changes no config, so it is not an audited write
		Build: func(v Values) (Request, error) {
			ids := v.List("id")
			if ids == nil {
				ids = []string{} // the server answers that ids must list 1 to 200 item ids
			}
			return Request{Method: "POST", Path: "/admin/v1/inbox/dismiss", Body: map[string]any{"ids": ids, "undo": v.Bool("undo")}}, nil
		},
		Print: printInboxDismiss,
	})
	for _, a := range []struct{ word, action, summary string }{
		{"apply", core.InboxActApplyPrice, "Apply an inbox item's new price to its model, keeping who set the price"},
		{"follow-price", core.InboxActFollowPrice, "Apply an inbox item's new price and let the catalog keep it current"},
		{"add-model", core.InboxActAddModel, "Add the model an inbox item names, as the vendor lists it"},
		{"apply-limits", core.InboxActApplyLimits, "Apply an inbox item's new limits to its model"},
		{"release", core.InboxActReleaseSource, "Release a held catalog source: run it once without its guards and accept its guard items"},
		{"undo", core.InboxActUndo, "Undo what an applied inbox item changed"},
	} {
		register(Command{
			Path:    []string{"inbox", a.word},
			Summary: a.summary,
			Args:    []Arg{{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the item's id, from bobr inbox list"}},
			Write:   true,
			Build: func(v Values) (Request, error) {
				return Request{Method: "POST", Path: "/admin/v1/inbox/act", Body: map[string]string{"id": v.String("id"), "action": a.action}}, nil
			},
			PrintArgs: printInboxAct,
		})
	}
}

// inboxPage is the part of GET /admin/v1/inbox's answer the CLI prints.
type inboxPage struct {
	Items  []core.InboxItem `json:"items"`
	Counts struct {
		Open        int `json:"open"`
		AutoApplied int `json:"auto_applied"`
	} `json:"counts"`
	NextCursor     string   `json:"next_cursor"`
	Unavailable    []string `json:"unavailable"`
	Truncated      bool     `json:"truncated"`
	ReviewUnrouted int      `json:"review_unrouted"`
	// ReviewUnroutedPrices is how many held prices at offers no model uses wait in the review queue.
	ReviewUnroutedPrices int `json:"review_unrouted_prices"`
}

// printInboxList prints the counts, then one line per item: kind, title (and its lines), actions and id (last, as it
// is long), then how many unmatched ids and held prices wait in the review queue, the kinds that could not be read, a
// cut line when the stored read reached its cap, and the next page's cursor.
func printInboxList(w io.Writer, body []byte) error {
	var ans inboxPage
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	need := "need"
	if ans.Counts.Open == 1 {
		need = "needs"
	}
	if _, err := fmt.Fprintf(w, "%d %s you, %d applied automatically this week\n", ans.Counts.Open, need, ans.Counts.AutoApplied); err != nil {
		return err
	}
	if len(ans.Items) == 0 {
		if _, err := fmt.Fprintln(w, "no inbox items"); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "KIND\tTITLE\tACTIONS\tID")
		for _, it := range ans.Items {
			title := strings.Join(append([]string{it.Title}, it.Lines...), " ") // a held source's item says more after its title
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", it.Kind, title, dash(strings.Join(it.Actions, ", ")), it.ID)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if ids, prices := ans.ReviewUnrouted, ans.ReviewUnroutedPrices; ids > 0 || prices > 0 {
		var parts []string
		switch {
		case ids == 1:
			parts = append(parts, "1 unmatched id that nothing routes to")
		case ids > 1:
			parts = append(parts, fmt.Sprintf("%d unmatched ids that nothing routes to", ids))
		}
		switch {
		case prices == 1:
			parts = append(parts, "1 held price at an offer no model uses")
		case prices > 1:
			parts = append(parts, fmt.Sprintf("%d held prices at offers no model uses", prices))
		}
		if _, err := fmt.Fprintf(w, "review queue: %s (bobr catalog review list)\n", strings.Join(parts, ", ")); err != nil {
			return err
		}
	}
	if len(ans.Unavailable) > 0 {
		if _, err := fmt.Fprintf(w, "could not read: %s\n", strings.Join(ans.Unavailable, ", ")); err != nil {
			return err
		}
	}
	if ans.Truncated {
		if _, err := fmt.Fprintln(w, "cut: only the newest 1000 stored items were read; --kind lists more of one kind"); err != nil {
			return err
		}
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintf(w, "more: --cursor %s\n", ans.NextCursor)
		return err
	}
	return nil
}

// printInboxDismiss prints one line per item: "dismissed <id>", or "restored <id>" for one the undo opened again.
func printInboxDismiss(w io.Writer, body []byte) error {
	var ans struct {
		Items []core.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	for _, it := range ans.Items {
		verb := "dismissed"
		if it.State == core.InboxOpen {
			verb = "restored"
		}
		if _, err := fmt.Fprintf(w, "%s %s\n", verb, it.ID); err != nil {
			return err
		}
	}
	return nil
}

// printInboxAct prints the item's new state, each change, the model an add-model added, and every failed check. A
// dry run says what would be written and that nothing was.
func printInboxAct(w io.Writer, v Values, body []byte) error {
	var ans struct {
		Item     core.InboxItem     `json:"item"`
		Changes  []core.Change      `json:"changes"`
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	dry := v.Bool("dry-run")
	if dry {
		fmt.Fprintf(w, "dry run: inbox item %s would be %s; nothing was written\n", ans.Item.ID, ans.Item.State)
	} else {
		fmt.Fprintf(w, "inbox item %s is %s\n", ans.Item.ID, ans.Item.State)
	}
	for _, c := range ans.Changes {
		if dry {
			fmt.Fprintf(w, "would write %s %s\n", c.Kind, c.Name)
		} else {
			fmt.Fprintf(w, "change %d: %s %s\n", c.ID, c.Kind, c.Name)
		}
	}
	if !dry && ans.Item.State == core.InboxApplied && ans.Item.NewModel != "" {
		line := "added model " + ans.Item.NewModel
		if ans.Item.PriceConfirmed != nil && !*ans.Item.PriceConfirmed {
			line += "; its price was copied and no catalog lists it yet"
		}
		fmt.Fprintln(w, line)
	}
	if !dry && ans.Item.State == core.InboxApplied && ans.Item.Kind == core.InboxCatalogReview && ans.Item.Subject.Kind == "source" {
		fmt.Fprintf(w, "released catalog source %s; its open guard items are accepted, and any held price that could not be written is closed\n",
			ans.Item.Subject.Name)
	}
	for _, c := range ans.Warnings {
		if !c.OK {
			fmt.Fprintf(w, "warning: %s: %s\n", c.Name, c.Message)
		}
	}
	return nil
}
