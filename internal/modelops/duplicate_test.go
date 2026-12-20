// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelops_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelops"
)

func source(t *testing.T) core.ModelSpec {
	t.Helper()
	var m core.ModelSpec
	if err := json.Unmarshal([]byte(`{"catalog":"acme/small-1","aliases":["Small-1-0101"],"types":["chat"],
		"capabilities":{"thinking_levels":["low","high"],"context_window":128000},"price":{"input":1,"output":2,"source":"catalog"},
		"reserve_ms":2000,"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","limits":{"rpm":60}}]},
		{"vendors":[{"vendor":"fake-b","vendor_model":"b-small-1","price":{"input":1.5,"output":3}}]}]}`), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDuplicate(t *testing.T) {
	src := source(t)
	before, _ := json.Marshal(src)

	got, warnings := modelops.Duplicate(src, modelops.DuplicateOptions{From: "small-1", Name: "large-1", Catalog: "acme/large-1"})
	if got.Aliases != nil || got.Catalog != "acme/large-1" || got.ReserveMS != 2000 || got.Price.Input != 1 || got.Price.Source != "catalog" ||
		!slices.Equal(got.Capabilities.ThinkingLevels, []core.ThinkingLevel{"low", "high"}) || len(got.Route) != 2 {
		t.Fatalf("copy %+v", got)
	}
	if v := got.Route[0].Vendors[0]; v.VendorModel != "large-1" || v.Limits.RPM != 60 {
		t.Fatalf("fake-a entry %+v: the source's own name becomes the new name, limits stay", v)
	}
	if v := got.Route[1].Vendors[0]; v.VendorModel != "b-small-1" || v.Price == nil || v.Price.Input != 1.5 {
		t.Fatalf("fake-b entry %+v: an id of its own is kept, with its price", v)
	}
	want := []string{
		"the prices and capabilities are small-1's: check them for acme/large-1",
		"fake-b keeps vendor model b-small-1 from small-1: give its id for large-1 as the vendor model",
		"fake-a is asked for large-1, the new name, in place of small-1: give its id for large-1 as the vendor model if fake-a calls it something else",
	}
	if !slices.Equal(warnings, want) {
		t.Fatalf("warnings %q, want %q", warnings, want)
	}

	// The copy is deep: changing it leaves the source as it was.
	got.Route[0].Vendors[0].Limits.RPM = 1
	got.Capabilities.ThinkingLevels[0] = "max"
	if after, _ := json.Marshal(src); string(after) != string(before) {
		t.Fatalf("the source changed:\n%s\n%s", before, after)
	}

	// vendor_models names every id: no warning; the same catalog: no warning.
	got, warnings = modelops.Duplicate(src, modelops.DuplicateOptions{From: "small-1", Name: "large-1", Catalog: "acme/small-1",
		VendorModels: map[string]string{"fake-a": "a-large-1", "fake-b": "b-large-1"}})
	if len(warnings) != 0 || got.Catalog != "acme/small-1" || got.Route[0].Vendors[0].VendorModel != "a-large-1" ||
		got.Route[1].Vendors[0].VendorModel != "b-large-1" {
		t.Fatalf("%+v %q", got.Route, warnings)
	}
}

// TestDuplicateNamesTheVendorsItRenames: every vendor asked for the new name is named, in route order, in one warning.
func TestDuplicateNamesTheVendorsItRenames(t *testing.T) {
	var src core.ModelSpec
	if err := json.Unmarshal([]byte(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"},{"vendor":"fake-c","vendor_model":"c-small-1"}]}]}`), &src); err != nil {
		t.Fatal(err)
	}
	_, warnings := modelops.Duplicate(src, modelops.DuplicateOptions{From: "small-1", Name: "large-2", VendorModels: map[string]string{"fake-c": "c-large-2"}})
	want := []string{"fake-a and fake-b are asked for large-2, the new name, in place of small-1: give their ids for large-2 as the vendor model if they call it something else"}
	if !slices.Equal(warnings, want) {
		t.Fatalf("warnings %q, want %q", warnings, want)
	}
}
