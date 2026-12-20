// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

// The upstream commands show what bobr found upstream (each model's state, the last 30 days, what a vendor lists),
// add models from a vendor's list, and read and set the rules that say what bobr does with each kind of change it
// finds: ask, auto or ignore, for the project and per vendor.

// upstreamKinds are the kinds a rule governs, in the order the commands print them.
var upstreamKinds = []string{"price_change", "new_version", "new_model", "limits_change"}

func init() {
	register(Command{
		Path:    []string{"upstream", "models"},
		Summary: "Show each model's upstream state (up to date, newer version, price changed or retiring) and how its price is kept",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/upstream/models"}, nil
		},
		Print: printUpstreamModels,
	})
	register(Command{
		Path:    []string{"upstream", "stats"},
		Summary: "Count the last 30 days of upstream changes per kind: seen, waiting, applied, applied automatically, dismissed, closed by bobr and undone",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/upstream/stats"}, nil
		},
		Print: printUpstreamStats,
	})
	register(Command{
		Path:    []string{"upstream", "rules"},
		Summary: "Show what bobr does with each kind of upstream change: the project's rules and each vendor's overrides",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/export", Header: map[string]string{"Accept": "application/json"}}, nil
		},
		Print: printUpstreamRules,
		ToolAnswer: func(body []byte) ([]byte, error) {
			ans, err := upstreamRules(body)
			if err != nil {
				return nil, err
			}
			return json.Marshal(ans)
		},
	})
	register(Command{
		Path:    []string{"upstream", "set"},
		Summary: "Set what bobr does with one kind of upstream change, for the project or one vendor: ask, auto or ignore",
		Args: []Arg{
			{Name: "kind", Kind: ArgString, Positional: true, Required: true,
				Help: "price_change, new_version, new_model or limits_change"},
			{Name: "rule", Kind: ArgString, Positional: true, Required: true,
				Help: "ask (wait in the inbox), auto (apply it), ignore (do nothing), or default (remove the setting: a vendor then takes the project's rule, and the project asks)"},
			{Name: "vendor", Kind: ArgString, Help: "set the rule for changes at this vendor only, like fake-a"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			kind, rule := v.String("kind"), v.String("rule")
			if !slices.Contains(upstreamKinds, kind) {
				return Request{}, fmt.Errorf("kind must be price_change, new_version, new_model or limits_change, got %q", kind)
			}
			var value any = rule
			switch rule {
			case core.UpstreamAsk, core.UpstreamAuto, core.UpstreamIgnore:
			case "default":
				value = nil // a merge patch's null removes the setting
			default:
				return Request{}, fmt.Errorf("rule must be ask, auto, ignore or default, got %q", rule)
			}
			rules := map[string]any{kind: value}
			if vendor := v.String("vendor"); vendor != "" {
				return Request{Method: "PATCH", Path: objectPath(core.KindVendor, vendor),
					Body: map[string]any{"patch": map[string]any{"upstream": rules}}}, nil
			}
			return Request{Method: "PATCH", Path: objectPath(core.KindSettings, settingsName),
				Body: map[string]any{"patch": map[string]any{"catalog": map[string]any{"upstream": rules}}}}, nil
		},
		Print: printWrite,
	})
	register(Command{
		Path:    []string{"vendor", "models"},
		Summary: "List the ids a vendor lists: the model that sends each there, its status, price and context window",
		Args:    []Arg{{Name: "vendor", Kind: ArgString, Positional: true, Required: true, Help: "the vendor, like fake-a"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: vendorModelsPath(v.String("vendor"))}, nil
		},
		Print: printVendorModels,
	})
	register(Command{
		Path:    []string{"vendor", "add-models"},
		Summary: "Add models to the project from ids a vendor lists, all or none",
		Args: []Arg{
			{Name: "vendor", Kind: ArgString, Positional: true, Required: true, Help: "the vendor that lists the ids, like fake-a"},
			{Name: "id", Kind: ArgList, Required: true, Help: "an id the vendor lists now, like small-1-1214; repeat for several, at most 50"},
			{Name: "from", Kind: ArgString, Help: "a model of the project to copy: its types, capabilities and route, sending the id at this vendor"},
			{Name: "name", Kind: ArgString, Help: "the new model's name, with one --id; by default it is made from the id"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			ids := v.List("id")
			if len(ids) == 0 {
				return Request{}, errors.New("--id is required")
			}
			name, from := v.String("name"), v.String("from")
			if name != "" && len(ids) > 1 {
				return Request{}, errors.New("--name names one model: give one --id with it")
			}
			models := make([]map[string]string, 0, len(ids))
			for _, id := range ids {
				m := map[string]string{"id": id}
				if name != "" {
					m["name"] = name
				}
				if from != "" {
					m["from"] = from
				}
				models = append(models, m)
			}
			return Request{Method: "POST", Path: vendorModelsPath(v.String("vendor")), Body: map[string]any{"models": models}}, nil
		},
		Print: printAddedModels,
	})
}

// vendorModelsPath is the route of the ids vendor lists, which vendor models reads and vendor add-models posts to.
func vendorModelsPath(vendor string) string {
	return "/admin/v1/upstream/vendors/" + url.PathEscape(vendor) + "/models"
}

// printUpstreamModels prints one line per model: its state, how its price is kept, and the newer id or the retire
// date.
func printUpstreamModels(w io.Writer, body []byte) error {
	var ans struct {
		Models []struct {
			Model       string `json:"model"`
			State       string `json:"state"`
			RetiresAt   string `json:"retires_at"`
			Newer       string `json:"newer"`
			Price       string `json:"price"`
			PriceVendor string `json:"price_vendor"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tSTATE\tPRICE\tNEWER/RETIRES")
	for _, m := range ans.Models {
		price := map[string]string{"follows": "follows " + m.PriceVendor, "not_confirmed": "not confirmed at " + m.PriceVendor,
			"set_by_hand": "set by hand"}[m.Price]
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", m.Model, m.State, dash(price), dash(cmp.Or(m.Newer, m.RetiresAt)))
	}
	return tw.Flush()
}

// printUpstreamStats prints the window, then one line per kind, each item counted once (BY_BOBR: closed by bobr itself).
func printUpstreamStats(w io.Writer, body []byte) error {
	var ans struct {
		Days  int `json:"days"`
		Kinds []struct {
			Kind         string `json:"kind"`
			Seen         int    `json:"seen"`
			Waiting      int    `json:"waiting"`
			Applied      int    `json:"applied"`
			AutoApplied  int    `json:"auto_applied"`
			Dismissed    int    `json:"dismissed"`
			ClosedByBobr int    `json:"closed_by_bobr"`
			Undone       int    `json:"undone"`
		} `json:"kinds"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	fmt.Fprintf(w, "Last %d days:\n", ans.Days)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "KIND\tSEEN\tWAITING\tAPPLIED\tAUTO\tDISMISSED\tBY_BOBR\tUNDONE")
	for _, k := range ans.Kinds {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", k.Kind, k.Seen, k.Waiting, k.Applied, k.AutoApplied, k.Dismissed, k.ClosedByBobr, k.Undone)
	}
	return tw.Flush()
}

// upstreamRulesAnswer is what bobr upstream rules prints and the upstream_rules tool answers: the project's rule
// for each kind (ask where none is set), and each vendor that overrides a kind, by name, with only its overrides.
type upstreamRulesAnswer struct {
	Project core.UpstreamRules    `json:"project"`
	Vendors []upstreamVendorRules `json:"vendors"`
}

// upstreamVendorRules is one vendor's overrides; a kind it leaves out takes the project's rule.
type upstreamVendorRules struct {
	Vendor string `json:"vendor"`
	core.UpstreamRules
}

// upstreamRules reads the rules out of a registry export: the settings object's catalog.upstream and each vendor's
// upstream.
func upstreamRules(body []byte) (upstreamRulesAnswer, error) {
	var docs []registryfile.Document
	if err := json.Unmarshal(body, &docs); err != nil {
		return upstreamRulesAnswer{}, err
	}
	ans := upstreamRulesAnswer{Vendors: []upstreamVendorRules{}}
	for _, d := range docs {
		switch d.Kind {
		case core.KindSettings:
			var spec struct {
				Catalog struct {
					Upstream core.UpstreamRules `json:"upstream"`
				} `json:"catalog"`
			}
			if err := json.Unmarshal(d.Spec, &spec); err != nil {
				return upstreamRulesAnswer{}, err
			}
			ans.Project = spec.Catalog.Upstream
		case core.KindVendor:
			var spec struct {
				Upstream *core.UpstreamRules `json:"upstream"`
			}
			if err := json.Unmarshal(d.Spec, &spec); err != nil {
				return upstreamRulesAnswer{}, err
			}
			if spec.Upstream != nil && *spec.Upstream != (core.UpstreamRules{}) {
				ans.Vendors = append(ans.Vendors, upstreamVendorRules{Vendor: d.Name, UpstreamRules: *spec.Upstream})
			}
		}
	}
	p := &ans.Project
	p.PriceChange, p.NewVersion = cmp.Or(p.PriceChange, core.UpstreamAsk), cmp.Or(p.NewVersion, core.UpstreamAsk)
	p.NewModel, p.LimitsChange = cmp.Or(p.NewModel, core.UpstreamAsk), cmp.Or(p.LimitsChange, core.UpstreamAsk)
	slices.SortFunc(ans.Vendors, func(a, b upstreamVendorRules) int { return strings.Compare(a.Vendor, b.Vendor) })
	return ans, nil
}

// printUpstreamRules prints the project's rules, then one line per vendor that overrides one: "-" takes the
// project's rule.
func printUpstreamRules(w io.Writer, body []byte) error {
	ans, err := upstreamRules(body)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SCOPE\tPRICE_CHANGE\tNEW_VERSION\tNEW_MODEL\tLIMITS_CHANGE")
	row := func(scope string, r core.UpstreamRules) {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", scope, dash(r.PriceChange), dash(r.NewVersion), dash(r.NewModel), dash(r.LimitsChange))
	}
	row("project", ans.Project)
	for _, v := range ans.Vendors {
		row("vendor "+v.Vendor, v.UpstreamRules)
	}
	return tw.Flush()
}

// printVendorModels prints one line per id the vendor lists or listed, or that it was never listed, or why bobr
// does not list it: that line comes first, and the ids it listed before follow it.
func printVendorModels(w io.Writer, body []byte) error {
	var ans struct {
		Vendor    string     `json:"vendor"`
		ListedAt  *time.Time `json:"listed_at"`
		NotListed string     `json:"not_listed"`
		Models    []struct {
			ID            string      `json:"id"`
			Model         string      `json:"model"`
			Status        string      `json:"status"`
			Price         *core.Price `json:"price"`
			ContextWindow int         `json:"context_window"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if ans.NotListed != "" {
		if _, err := fmt.Fprintf(w, "bobr does not list %s: %s.\n", ans.Vendor, ans.NotListed); err != nil {
			return err
		}
		if ans.ListedAt == nil {
			return nil
		}
	}
	if ans.ListedAt == nil {
		_, err := fmt.Fprintf(w, "%s has not been listed yet.\n", ans.Vendor)
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tMODEL\tSTATUS\tPRICE\tCONTEXT")
	for _, m := range ans.Models {
		price, context := "-", "-"
		if m.Price != nil {
			p := *m.Price
			p.SourceURL, p.AsOf = "", "" // a table cell: the rates only
			price = formatPrice(p)
		}
		if m.ContextWindow > 0 {
			context = strconv.Itoa(m.ContextWindow)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", m.ID, dash(m.Model), m.Status, price, context)
	}
	return tw.Flush()
}

// printAddedModels prints one line per model added, whether its price is confirmed, a dry run's note, and the
// answer's warnings.
func printAddedModels(w io.Writer, body []byte) error {
	var ans struct {
		Created []struct {
			Name           string `json:"name"`
			VendorModel    string `json:"vendor_model"`
			PriceConfirmed bool   `json:"price_confirmed"`
		} `json:"created"`
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tID\tPRICE")
	for _, m := range ans.Created {
		price := "not confirmed"
		if m.PriceConfirmed {
			price = "confirmed"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", m.Name, m.VendorModel, price)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(ans.Changes) > 0 && ans.Changes[0].ID == 0 {
		_, err := fmt.Fprintln(w, "dry run: nothing was written")
		return err
	}
	return printWarnings(w, body)
}
