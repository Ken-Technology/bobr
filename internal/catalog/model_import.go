// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"fmt"
	"net/url"
	"strings"
)

func init() {
	register(Command{
		Path: []string{"model", "import"},
		Summary: "Add a model from a catalog identity: each vendor's id, the prices and the capabilities come from the catalog " +
			"and the vendors' listings",
		Write:       true,
		NeedsReason: true,
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the new model's name, like swift-1"},
			{Name: "identity", Kind: ArgString, Positional: true, Required: true, Help: "the catalog identity, <lab>/<model>, like acme/swift-1"},
			{Name: "tier", Kind: ArgList, Required: true, Help: "one route tier, vendor[,vendor]...; repeat for the next tier, in route order. " +
				"Each vendor must list the identity"},
		},
		Build: func(v Values) (Request, error) {
			lab, model, ok := strings.Cut(v.String("identity"), "/")
			if !ok || lab == "" || model == "" {
				return Request{}, fmt.Errorf("the identity must be <lab>/<model>, like acme/swift-1")
			}
			tiers := [][]string{}
			for _, t := range v.List("tier") {
				tier := []string{}
				for _, vendor := range strings.Split(t, ",") {
					if vendor = strings.TrimSpace(vendor); vendor == "" {
						return Request{}, fmt.Errorf("--tier %q: a vendor name is empty", t)
					}
					tier = append(tier, vendor)
				}
				tiers = append(tiers, tier)
			}
			return Request{Method: "POST", Path: "/admin/v1/catalog/models/" + url.PathEscape(lab) + "/" + url.PathEscape(model) + "/import",
				Body: map[string]any{"name": v.String("name"), "tiers": tiers}}, nil
		},
		Print: printWrite,
	})
}
