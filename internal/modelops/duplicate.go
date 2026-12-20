// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package modelops holds the model edits that touch more than one field: duplicating a model, and replacing one
// model with another everywhere it is used.
package modelops

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// DuplicateOptions says how a copy of a model differs from its source.
type DuplicateOptions struct {
	From         string            // the source model's name
	Name         string            // the new model's name
	Catalog      string            // the new model's catalog identity; "" keeps the source's
	VendorModels map[string]string // vendor -> the new model's id at that vendor
}

// Duplicate is src copied as a new model: the same route, limits, prices, capabilities, types, family and reserve.
// Its aliases are dropped, since an alias names one model only. Each route entry's vendor model comes from
// VendorModels; one that was the source's own name, as bobr model add writes it, becomes the new name, with one
// warning that names those vendors; any other is kept, with a warning. src is never changed.
func Duplicate(src core.ModelSpec, opt DuplicateOptions) (core.ModelSpec, []string) {
	var out core.ModelSpec
	raw, err := json.Marshal(src)
	if err == nil {
		err = json.Unmarshal(raw, &out) // a deep copy: slices, maps and pointers are the copy's own
	}
	if err != nil {
		panic(fmt.Sprintf("modelops: a model spec does not survive JSON: %v", err))
	}
	out.Aliases = nil
	var warnings []string
	if opt.Catalog != "" && opt.Catalog != src.Catalog {
		out.Catalog = opt.Catalog
		warnings = append(warnings, fmt.Sprintf("the prices and capabilities are %s's: check them for %s", opt.From, opt.Catalog))
	}
	warned := map[string]bool{}
	var renamed []string // the vendors asked for the new name, in route order
	for i := range out.Route {
		for j := range out.Route[i].Vendors {
			rv := &out.Route[i].Vendors[j]
			id, given := opt.VendorModels[rv.Vendor]
			key := rv.Vendor + "\x00" + rv.VendorModel
			switch {
			case given:
				rv.VendorModel = id
			case rv.VendorModel == opt.From:
				rv.VendorModel = opt.Name
				if !slices.Contains(renamed, rv.Vendor) {
					renamed = append(renamed, rv.Vendor)
				}
			case !warned[key]:
				warned[key] = true
				warnings = append(warnings, fmt.Sprintf("%s keeps vendor model %s from %s: give its id for %s as the vendor model",
					rv.Vendor, rv.VendorModel, opt.From, opt.Name))
			}
		}
	}
	if len(renamed) > 0 {
		verb, ids, calls := "is", "its id", renamed[0]+" calls"
		if len(renamed) > 1 {
			verb, ids, calls = "are", "their ids", "they call"
		}
		warnings = append(warnings, fmt.Sprintf("%s %s asked for %s, the new name, in place of %s: give %s for %s as the vendor model if %s it something else",
			andList(renamed), verb, opt.Name, opt.From, ids, opt.Name, calls))
	}
	return out, warnings
}

// andList is names joined in words: "fake-a", "fake-a and fake-b", "fake-a, fake-b and fake-c".
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
