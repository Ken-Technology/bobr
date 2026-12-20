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

// rich is a model that sets every field a route entry, a tier and a model carry, so a copy that drops one shows.
const rich = `{"family":"acme/small","catalog":"acme/small-1","aliases":["Small-1-0101","small-latest"],"types":["chat","evaluation"],
	"capabilities":{"thinking_levels":["low","high"],"tools":true,"json_schema":true,"streaming":true,"prompt_cache":true,
		"max_output_tokens":8000,"context_window":128000,"no_temperature":true,"thinking_budgets":{"low":1024,"high":8192}},
	"price":{"input":1,"cache_read":0.1,"cache_write":1.25,"reasoning":3,"output":2,"source":"listing"},
	"reserve_ms":2000,
	"route":[
		{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","weight":3,"limits":{"concurrency":4,"rpm":60,"tpm":90000},
			"on":{"timeout":"next_vendor","rate_limited":"retry"},"service_tier":"priority","price":{"input":0.9,"output":1.8},
			"capabilities":{"thinking_levels":["low"],"context_window":64000},"no_temperature":false,"max_tokens":4096,
			"reasoning":"low","max_input_tokens":60000,"rate_limit":"per-tenant","timeout_ms":30000,"first_token_ms":5000,
			"idle_ms":2000,"retry_ms":20000},
		 {"vendor":"fake-c","vendor_model":"c-small-1","weight":1}]},
		{"pool":{"initial":4,"min":1,"queue_ms":1000},"vendors":[
			{"vendor":"fake-b","vendor_model":"b-small-1"},
			{"vendor":"fake-b","vendor_model":"b-small-1","lane":"batch","price":{"input":0.5,"output":1}}]}]}`

func richSource(t *testing.T) core.ModelSpec {
	t.Helper()
	var m core.ModelSpec
	if err := json.Unmarshal([]byte(rich), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestDuplicateKeepsEveryField: with every vendor model given as the source's own id and no catalog, the copy is
// the source with no aliases, field for field, and nothing is warned.
func TestDuplicateKeepsEveryField(t *testing.T) {
	src := richSource(t)
	got, warnings := modelops.Duplicate(src, modelops.DuplicateOptions{From: "small-1", Name: "large-1",
		VendorModels: map[string]string{"fake-a": "small-1", "fake-b": "b-small-1", "fake-c": "c-small-1"}})
	if len(warnings) != 0 {
		t.Fatalf("warnings %q", warnings)
	}
	want := src
	want.Aliases = nil
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(got)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("the copy differs from its source:\n got %s\nwant %s", gotJSON, wantJSON)
	}
	if got.Catalog != "acme/small-1" || got.Family != "acme/small" || got.Route[1].Pool == nil || got.Route[1].Pool.QueueMS != 1000 {
		t.Fatalf("copy %+v", got)
	}

	// The pointers and maps of the copy are its own.
	got.Route[1].Pool.QueueMS = 1
	got.Route[0].Vendors[0].On[core.ErrorKind("timeout")] = "stop"
	got.Route[0].Vendors[0].Price.Input = 9
	*got.Route[0].Vendors[0].MaxInputTokens = 1
	got.Capabilities.ThinkingBudgets["low"] = 1
	if after, _ := json.Marshal(src); string(after) != string(mustJSON(t, richSource(t))) {
		t.Fatalf("the source changed: %s", after)
	}
}

// TestDuplicateWarnsOncePerVendorAndID: an id kept at two entries of one vendor (its sync and batch lanes) is one
// warning; ids kept at two vendors are two, in route order. No catalog keeps the source's, with no warning.
func TestDuplicateWarnsOncePerVendorAndID(t *testing.T) {
	got, warnings := modelops.Duplicate(richSource(t), modelops.DuplicateOptions{From: "small-1", Name: "large-1"})
	want := []string{
		"fake-c keeps vendor model c-small-1 from small-1: give its id for large-1 as the vendor model",
		"fake-b keeps vendor model b-small-1 from small-1: give its id for large-1 as the vendor model",
		"fake-a is asked for large-1, the new name, in place of small-1: give its id for large-1 as the vendor model if fake-a calls it something else",
	}
	if !slices.Equal(warnings, want) {
		t.Fatalf("warnings %q, want %q", warnings, want)
	}
	var ids []string
	for _, tier := range got.Route {
		for _, rv := range tier.Vendors {
			ids = append(ids, rv.Vendor+"="+rv.VendorModel)
		}
	}
	if !slices.Equal(ids, []string{"fake-a=large-1", "fake-c=c-small-1", "fake-b=b-small-1", "fake-b=b-small-1"}) ||
		got.Catalog != "acme/small-1" || got.Aliases != nil {
		t.Fatalf("ids %q, catalog %q, aliases %q", ids, got.Catalog, got.Aliases)
	}

	// A given id applies to every entry of its vendor, batch lane included.
	got, warnings = modelops.Duplicate(richSource(t), modelops.DuplicateOptions{From: "small-1", Name: "large-1",
		VendorModels: map[string]string{"fake-b": "b-large-1"}})
	if !slices.Equal(warnings, []string{want[0], want[2]}) || got.Route[1].Vendors[0].VendorModel != "b-large-1" ||
		got.Route[1].Vendors[1].VendorModel != "b-large-1" {
		t.Fatalf("warnings %q, route %+v", warnings, got.Route[1].Vendors)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
