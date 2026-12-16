// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A price lives on the model object, so reading it is reading the model, and its history is
// the model's change history. Changing a price reads the model and writes it back, which is
// two requests: `bobr price set` and `bobr price import` are local commands of the CLI.
func init() {
	register(Command{
		Path:    []string{"price", "show"},
		Summary: "Show a model's price and every route vendor's price override",
		Args: []Arg{
			{Name: "model", Kind: ArgString, Positional: true, Required: true, Help: "model name, like small-1"},
		},
		Build: func(v Values) (Request, error) { return getObject(core.KindModel, v.String("model")), nil },
		Print: printPrice,
	})
	register(Command{
		Path:    []string{"price", "history"},
		Summary: "List the versions of a model whose prices changed, newest first",
		Args: []Arg{
			{Name: "model", Kind: ArgString, Positional: true, Required: true, Help: "model name, like small-1"},
			{Name: "limit", Kind: ArgInt, Default: "50", Help: "the most changes of the model to read for one page"},
			{Name: "cursor", Kind: ArgString, Help: "the page to read: the next_cursor of the page before"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"kind": {string(core.KindModel)}, "name": {v.String("model")}, "limit": {strconv.Itoa(v.Int("limit"))}}
			if c := v.String("cursor"); c != "" {
				q.Set("cursor", c)
			}
			return Request{Method: "GET", Path: "/admin/v1/changes", Query: q}, nil
		},
		Print: printPriceHistory,
	})
}

// formatPrice is the one-line form of a price: the rates that are not 0, in the order
// input, cache_read, cache_write, cache_write_long, reasoning, output, per_unit, each as
// "<name> <number>", joined by ", ", then " per <unit_kind>" when unit_kind is set; "included"
// for an included price, else "none", when every rate is 0. Then "; as of <as_of>" and "; source <source_url>" when set.
// Numbers print with strconv.FormatFloat(v, 'f', -1, 64): "input 1, cache_read 0.1, output 2".
func formatPrice(p core.Price) string {
	var rates []string
	for _, r := range []struct {
		name string
		v    float64
	}{
		{"input", p.Input}, {"cache_read", p.CacheRead}, {"cache_write", p.CacheWrite}, {"cache_write_long", p.CacheWriteLong},
		{"reasoning", p.Reasoning}, {"output", p.Output}, {"per_unit", p.PerUnit},
	} {
		if r.v != 0 {
			rates = append(rates, r.name+" "+strconv.FormatFloat(r.v, 'f', -1, 64))
		}
	}
	s := "none"
	if p.Included {
		s = "included" // an included price has no rates
	}
	if len(rates) > 0 {
		s = strings.Join(rates, ", ")
	}
	if p.UnitKind != "" {
		s += " per " + p.UnitKind
	}
	if p.AsOf != "" {
		s += "; as of " + p.AsOf
	}
	if p.SourceURL != "" {
		s += "; source " + p.SourceURL
	}
	return s
}

// priceLines are a model's prices as printPrice writes them: "price: <formatPrice>", then
// "<vendor>: <formatPrice>" for each route vendor with an override, in route order, each vendor once.
func priceLines(spec core.ModelSpec) []string {
	lines := []string{"price: " + formatPrice(spec.Price)}
	var seen []string
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if rv.Price == nil || slices.Contains(seen, rv.Vendor) {
				continue
			}
			seen = append(seen, rv.Vendor)
			lines = append(lines, rv.Vendor+": "+formatPrice(*rv.Price))
		}
	}
	return lines
}

// printPrice prints an object answer as "model <name>, version N", then "price: <formatPrice>",
// then "<vendor>: <formatPrice>" for each route vendor with an override, in route order,
// each vendor once.
func printPrice(w io.Writer, body []byte) error {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(o.Spec, &spec); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s, version %d\n", o.Kind, o.Name, o.Version)
	for _, l := range priceLines(spec) {
		b.WriteString(l + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// pricesOf is the part of a model spec that is its prices: the model's price and each route
// vendor's override, in route order. A null spec (before a create, after a delete) has none.
func pricesOf(spec json.RawMessage) (core.ModelSpec, []byte, error) {
	var m core.ModelSpec
	if len(bytes.TrimSpace(spec)) == 0 || string(bytes.TrimSpace(spec)) == "null" {
		return m, nil, nil
	}
	if err := json.Unmarshal(spec, &m); err != nil {
		return m, nil, err
	}
	type vendorPrice struct {
		Vendor string
		Price  core.Price
	}
	var overrides []vendorPrice
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			if rv.Price != nil {
				overrides = append(overrides, vendorPrice{rv.Vendor, *rv.Price})
			}
		}
	}
	if m.Price.IsZero() && len(overrides) == 0 {
		return m, nil, nil
	}
	key, err := json.Marshal(struct {
		Price     core.Price
		Overrides []vendorPrice
	}{m.Price, overrides})
	return m, key, err
}

// printPriceHistory prints a change list, newest first: for each change of kind model whose prices
// differ between before and after (a create counts when it sets a price), the line
// "version N  <created_at, RFC 3339>  <actor>  <reason>", then the prices after it, indented two
// spaces, as printPrice writes them ("  deleted" for a delete). Then "next page: --cursor <c>" when
// next_cursor is set, or "no price changes on this page" when it printed nothing.
func printPriceHistory(w io.Writer, body []byte) error {
	var page struct {
		Changes    []core.Change `json:"changes"`
		NextCursor string        `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return err
	}
	var b strings.Builder
	printed := 0
	for _, c := range page.Changes {
		if c.Kind != core.KindModel {
			continue
		}
		_, before, err := pricesOf(c.Before)
		if err != nil {
			return fmt.Errorf("change %d: %w", c.ID, err)
		}
		after, afterKey, err := pricesOf(c.After)
		if err != nil {
			return fmt.Errorf("change %d: %w", c.ID, err)
		}
		if bytes.Equal(before, afterKey) {
			continue
		}
		printed++
		line := fmt.Sprintf("version %d  %s  %s  %s", c.Version, c.CreatedAt.UTC().Format(time.RFC3339), c.Actor, c.Reason)
		b.WriteString(strings.TrimRight(line, " ") + "\n") // a change without a note ends at its actor
		if s := bytes.TrimSpace(c.After); len(s) == 0 || string(s) == "null" {
			b.WriteString("  deleted\n")
			continue
		}
		for _, l := range priceLines(after) {
			b.WriteString("  " + l + "\n")
		}
	}
	if printed == 0 {
		b.WriteString("no price changes on this page\n")
	}
	if page.NextCursor != "" {
		fmt.Fprintf(&b, "next page: --cursor %s\n", page.NextCursor)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
