// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"model", "add"},
		Summary: "Add a model: one model identity, routed to vendors tier by tier",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "model name, like small-1"},
			{Name: "tier", Kind: ArgList, Required: true, Help: "one route tier, vendor[=vendor-model][,vendor[=vendor-model]]...; the vendor model defaults to the model's name; repeat for the next tier, in route order"},
			{Name: "type", Kind: ArgList, Default: "chat", Help: "an operation type the model serves; repeat for more"},
			{Name: "price-input", Kind: ArgFloat, Help: "USD per million input tokens"},
			{Name: "price-output", Kind: ArgFloat, Help: "USD per million output tokens"},
			{Name: "price-cache-read", Kind: ArgFloat, Help: "USD per million tokens read from the prompt cache"},
			{Name: "price-cache-write", Kind: ArgFloat, Help: "USD per million tokens written to the prompt cache"},
			{Name: "thinking-levels", Kind: ArgString, Help: "the thinking levels the model accepts, comma-separated, like low,medium,high; leave it out and no thinking level is sent"},
			{Name: "family", Kind: ArgString, Help: "the model family"},
			{Name: "catalog", Kind: ArgString, Help: "the catalog identity this model is, <lab>/<model>, such as acme/swift-3"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			name := v.String("name")
			spec := core.ModelSpec{
				Family:  v.String("family"),
				Catalog: v.String("catalog"),
				Price: core.Price{Input: v.Float("price-input"), Output: v.Float("price-output"),
					CacheRead: v.Float("price-cache-read"), CacheWrite: v.Float("price-cache-write")},
			}
			for _, t := range v.List("type") {
				spec.Types = append(spec.Types, core.OperationType(strings.TrimSpace(t)))
			}
			for _, l := range strings.Split(v.String("thinking-levels"), ",") {
				if l = strings.TrimSpace(l); l != "" {
					spec.Capabilities.ThinkingLevels = append(spec.Capabilities.ThinkingLevels, core.ThinkingLevel(l))
				}
			}
			for _, t := range v.List("tier") {
				var tier core.Tier
				for _, item := range strings.Split(t, ",") {
					vendor, vendorModel, _ := strings.Cut(strings.TrimSpace(item), "=")
					if vendor == "" {
						return Request{}, fmt.Errorf("--tier %q: want vendor[=vendor-model][,vendor[=vendor-model]]...", t)
					}
					if vendorModel == "" {
						vendorModel = name
					}
					tier.Vendors = append(tier.Vendors, core.RouteVendor{Vendor: vendor, VendorModel: vendorModel})
				}
				spec.Route = append(spec.Route, tier)
			}
			return putObject(core.KindModel, name, spec, true), nil
		},
		Print: printWrite,
	})
}
