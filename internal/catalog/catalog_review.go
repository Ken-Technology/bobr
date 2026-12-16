// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "review", "list"},
		Summary: "List the catalog review items: what bobr would not decide alone, such as ids no rule matched",
		Args: []Arg{
			{Name: "status", Kind: ArgString, Default: "open", Help: "open, accepted, rejected, closed or all"},
			{Name: "kind", Kind: ArgString, Help: "only items of this kind: unmatched, conflict, tie, hold, probe or guard"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			q.Set("status", v.String("status"))
			if k := v.String("kind"); k != "" {
				q.Set("kind", k)
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/review", Query: q}, nil
		},
		Print: printReviewList,
	})
	register(Command{
		Path:    []string{"catalog", "review", "accept"},
		Summary: "Accept a catalog review item: map an unmatched id to an identity, write a held price, or run a guarded source again",
		Args: []Arg{
			{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the item's id, from bobr catalog review list"},
			{Name: "identity", Kind: ArgString, Help: "for an unmatched id: the identity it is, <lab>/<model>"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			req := Request{Method: "POST", Path: reviewPath(v, "accept")}
			if i := v.String("identity"); i != "" {
				req.Body = map[string]string{"identity": i}
			}
			return req, nil
		},
		PrintArgs: printReviewAccept,
	})
	register(Command{
		Path:    []string{"catalog", "review", "reject"},
		Summary: "Reject a catalog review item, or reopen a rejected unmatched id with --undo",
		Args: []Arg{
			{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the item's id, from bobr catalog review list"},
			{Name: "undo", Kind: ArgBool, Help: "reopen a rejected unmatched item instead of rejecting"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			req := Request{Method: "POST", Path: reviewPath(v, "reject")}
			if v.Bool("undo") {
				req.Query = url.Values{"undo": {"true"}}
			}
			return req, nil
		},
		PrintArgs: printReviewReject,
	})
}

// reviewPath is an item's accept or reject route. The server checks the id.
func reviewPath(v Values, action string) string {
	return "/admin/v1/catalog/review/" + url.PathEscape(v.String("id")) + "/" + action
}

// reviewDetails are the fields of an item's details the CLI prints.
type reviewDetails struct {
	Reason      string   `json:"reason"`
	Text        string   `json:"text"`
	Suggestions []string `json:"suggestions"`
}

// printReviewList prints one line per item: id, kind, subject, status, then its suggestions or its reason.
func printReviewList(w io.Writer, body []byte) error {
	var ans struct {
		Items []core.ReviewItem `json:"items"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Items) == 0 {
		_, err := fmt.Fprintln(w, "no review items")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tKIND\tSUBJECT\tSTATUS\tNOTE")
	for _, it := range ans.Items {
		var d reviewDetails
		_ = json.Unmarshal(it.Details, &d)
		note := d.Reason
		switch {
		case len(d.Suggestions) > 0:
			note = "suggest: " + strings.Join(d.Suggestions, ", ")
		case note == "":
			note = d.Text
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", it.ID, it.Kind, it.Subject, it.Status, dash(note))
	}
	return tw.Flush()
}

// reviewResult is the answer of an accept or a reject.
type reviewResult struct {
	Item   core.ReviewItem  `json:"item"`
	Change *core.Change     `json:"change"`
	Run    *core.CatalogRun `json:"run"`
}

// printReviewAccept prints "accepted review item <id>", then the map entry the change wrote, the run it made, or the
// held price it wrote. A dry run says what would be done and that nothing was written.
func printReviewAccept(w io.Writer, v Values, body []byte) error {
	var ans reviewResult
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	dry := v.Bool("dry-run")
	head, mapped, ran := "accepted review item %d\n", "vendor %s now maps %s to %s\n", "ran %s again: run %d %s\n"
	if dry {
		head, mapped, ran = "dry run: review item %d would be accepted; nothing was written\n", "vendor %s would map %s to %s\n",
			"ran %s again as a dry run: run %d %s\n"
	}
	if _, err := fmt.Fprintf(w, head, ans.Item.ID); err != nil {
		return err
	}
	switch {
	case ans.Change != nil:
		before, after := catalogMap(ans.Change.Before), catalogMap(ans.Change.After)
		for _, id := range slices.Sorted(maps.Keys(after)) {
			if after[id] != before[id] {
				_, err := fmt.Fprintf(w, mapped, ans.Change.Name, id, after[id])
				return err
			}
		}
	case ans.Run != nil:
		_, err := fmt.Fprintf(w, ran, ans.Run.Source, ans.Run.ID, ans.Run.Status)
		return err
	case ans.Item.Kind == "guard":
		var d struct {
			Scope string `json:"scope"`
			Offer string `json:"offer"`
		}
		if json.Unmarshal(ans.Item.Details, &d) == nil && d.Scope == "price" && d.Offer != "" {
			line := "wrote the held price of offer %s\n"
			if dry {
				line = "would write the held price of offer %s\n"
			}
			_, err := fmt.Fprintf(w, line, d.Offer)
			return err
		}
	}
	return nil
}

// catalogMap is a vendor spec's catalog.map; nil when it has none.
func catalogMap(spec json.RawMessage) map[string]string {
	var v core.VendorSpec
	if json.Unmarshal(spec, &v) != nil || v.Catalog == nil {
		return nil
	}
	return v.Catalog.Map
}

// printReviewReject prints "rejected review item <id>", or "reopened review item <id>" for an undo. A dry run says
// what would be done and that nothing was written.
func printReviewReject(w io.Writer, v Values, body []byte) error {
	var ans reviewResult
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	verb := "rejected"
	if ans.Item.Status == "open" {
		verb = "reopened"
	}
	if v.Bool("dry-run") {
		_, err := fmt.Fprintf(w, "dry run: review item %d would be %s; nothing was written\n", ans.Item.ID, verb)
		return err
	}
	_, err := fmt.Fprintf(w, "%s review item %d\n", verb, ans.Item.ID)
	return err
}
