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
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "sync"},
		Summary: "Fetch catalog sources now and match the project's vendor lists",
		Args: []Arg{
			{Name: "source", Kind: ArgList, Help: "a source to run: a built-in source, a file source's name, or vendors for this project's vendor lists; repeat for several; none runs every enabled source"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, s := range v.List("source") {
				if s = strings.TrimSpace(s); s != "" {
					q.Add("source", s)
				}
			}
			return Request{Method: "POST", Path: "/admin/v1/catalog/sync", Query: q}, nil
		},
		Print: printCatalogSync,
	})
	register(Command{
		Path:    []string{"catalog", "search"},
		Summary: "Search the model catalog",
		Args: []Arg{
			{Name: "text", Kind: ArgString, Positional: true, Help: "text the identity or the model name holds, any case"},
			{Name: "lab", Kind: ArgString, Help: "only models of this lab"},
			{Name: "family", Kind: ArgString, Help: "only models of this catalog family, <lab>/<line>"},
			{Name: "provider", Kind: ArgString, Help: "only models with an offer of this catalog provider"},
			{Name: "status", Kind: ArgString, Help: "only models with this status: ga, preview, deprecated or retired"},
			{Name: "limit", Kind: ArgInt, Help: "models per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page, as the last page printed it"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if s := v.String("text"); s != "" {
				q.Set("q", s)
			}
			for _, k := range []string{"lab", "family", "provider", "status", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/models", Query: q}, nil
		},
		Print: printCatalogSearch,
	})
	register(Command{
		Path:    []string{"catalog", "show"},
		Summary: "Show one catalog model, its offers, its family and the project's models that are it",
		Args: []Arg{
			{Name: "identity", Kind: ArgString, Positional: true, Required: true, Help: "the identity, <lab>/<model>, such as acme/swift-3"},
		},
		Build: func(v Values) (Request, error) {
			lab, model, ok := strings.Cut(v.String("identity"), "/")
			if !ok || lab == "" || model == "" || strings.Contains(model, "/") {
				return Request{}, fmt.Errorf("an identity is <lab>/<model>, such as acme/swift-3")
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/models/" + url.PathEscape(lab) + "/" + url.PathEscape(model)}, nil
		},
		Print: printCatalogShow,
	})
	register(Command{
		Path:    []string{"catalog", "listings"},
		Summary: "Show the ids the project's vendors list and the catalog models they matched",
		Args: []Arg{
			{Name: "vendor", Kind: ArgString, Help: "only this vendor's ids"},
			{Name: "unmatched", Kind: ArgBool, Help: "only the ids no rule matched"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if s := v.String("vendor"); s != "" {
				q.Set("vendor", s)
			}
			if v.Bool("unmatched") {
				q.Set("matched", "false")
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/listings", Query: q}, nil
		},
		Print: printCatalogListings,
	})
}

// printCatalogSync prints one line per run, "run <id> <source>: <status>", its counts that are not 0 and its
// error, then the sources another process was running.
func printCatalogSync(w io.Writer, body []byte) error {
	var ans struct {
		Runs    []core.CatalogRun `json:"runs"`
		Running []string          `json:"running"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Runs) == 0 && len(ans.Running) == 0 {
		_, err := fmt.Fprintln(w, "no source ran")
		return err
	}
	for _, r := range ans.Runs {
		line := fmt.Sprintf("run %d %s: %s", r.ID, r.Source, r.Status)
		var counts []string
		for _, k := range slices.Sorted(maps.Keys(r.Counts)) {
			if n := r.Counts[k]; n != 0 {
				counts = append(counts, fmt.Sprintf("%s %d", k, n))
			}
		}
		if len(counts) > 0 {
			line += " " + strings.Join(counts, ", ")
		}
		if r.Error != "" {
			line += "; " + r.Error
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	if len(ans.Running) > 0 {
		_, err := fmt.Fprintln(w, "running elsewhere: "+strings.Join(ans.Running, ", "))
		return err
	}
	return nil
}

// dash is s, or "-" when it is empty.
func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// printCatalogSearch prints the models as a table, then the cursor of the next page when there is one.
func printCatalogSearch(w io.Writer, body []byte) error {
	var ans struct {
		Models     []core.CatalogModel `json:"models"`
		NextCursor string              `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Models) == 0 {
		_, err := fmt.Fprintln(w, "no catalog model matches")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFAMILY\tRELEASED\tSTATUS")
	for _, m := range ans.Models {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", m.ID, dash(m.Family), dash(m.ReleaseDate), m.Status)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintln(w, "next: --cursor "+ans.NextCursor)
		return err
	}
	return nil
}

// printCatalogShow prints one catalog model's fields, one per line, its offers as a table, then its family's
// members and the project's models that are it.
func printCatalogShow(w io.Writer, body []byte) error {
	var ans struct {
		Model          core.CatalogModel   `json:"model"`
		Offers         []core.Offer        `json:"offers"`
		Members        []core.CatalogModel `json:"members"`
		RegistryModels []string            `json:"registry_models"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	m := ans.Model
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, f := range [][2]string{
		{"identity", m.ID}, {"family", dash(m.Family)}, {"released", dash(m.ReleaseDate)}, {"status", m.Status},
		{"knowledge cutoff", dash(m.KnowledgeCutoff)}, {"open weights", strconv.FormatBool(m.OpenWeights)},
		{"input", dash(strings.Join(m.InputModalities, ", "))}, {"output", dash(strings.Join(m.OutputModalities, ", "))},
		{"context window", strconv.Itoa(m.ContextWindow)}, {"max output", strconv.Itoa(m.MaxOutput)}, {"source", m.Source},
	} {
		fmt.Fprintf(tw, "%s:\t%s\n", f[0], f[1])
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	if len(ans.Offers) == 0 {
		fmt.Fprintln(w, "no offers")
	} else {
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "PROVIDER\tID\tINPUT\tOUTPUT\tCONTEXT\tSTATUS\tRETIRES\tLINKED BY")
		for _, o := range ans.Offers {
			fmt.Fprintf(tw, "%s\t%s\t%g\t%g\t%d\t%s\t%s\t%s\n", o.Provider, o.ProviderModel, o.Price.Input, o.Price.Output,
				o.ContextWindow, dash(o.Status), dash(o.RetiresAt), dash(o.LinkedBy))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	var members []string
	for _, f := range ans.Members {
		members = append(members, f.ID)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "family members: "+dash(strings.Join(members, ", ")))
	_, err := fmt.Fprintln(w, "registry models: "+dash(strings.Join(ans.RegistryModels, ", ")))
	return err
}

// printCatalogListings prints the listings as a table.
func printCatalogListings(w io.Writer, body []byte) error {
	var ans struct {
		Listings []core.Listing `json:"listings"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Listings) == 0 {
		_, err := fmt.Fprintln(w, "no listings")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VENDOR\tID\tIDENTITY\tMATCHED BY\tGONE")
	for _, l := range ans.Listings {
		gone := "-"
		if !l.GoneSince.IsZero() {
			gone = l.GoneSince.Format("2006-01-02") + " (" + l.GoneReason + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", l.Vendor, l.VendorModel, dash(l.ModelID), dash(l.MatchedBy), gone)
	}
	return tw.Flush()
}
