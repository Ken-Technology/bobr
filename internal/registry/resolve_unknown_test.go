// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// weakSnap is a project whose defaults and unsorted group both set small-1, with the unsorted group's
// vendor order written for small-1.
func weakSnap() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	route := func(vendor string) []core.Tier {
		return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: vendor}}}}
	}
	return &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{Defaults: core.Settings{Model: "small-1"}},
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://127.0.0.1:9902"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: route("fake-a")},
			"small-2": {Types: chat, Route: route("fake-b")},
			"small-3": {Types: chat, Route: route("fake-a")},
			"embed-1": {Types: []core.OperationType{core.TypeEmbedding}, Route: route("fake-a")},
		},
		Groups: map[string]core.GroupSpec{
			core.UnsortedGroup: {Settings: core.Settings{Model: "small-1", Vendors: []string{"fake-a"}}},
			"support":          {Settings: core.Settings{Model: "small-1"}},
		},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support"},
			"sorted.none":   {Group: core.UnsortedGroup},
			"sorted.own":    {Group: core.UnsortedGroup, Settings: core.Settings{Model: "small-3"}},
		},
		Overrides: []core.OverrideSpec{
			{Tenant: "t9", Group: core.UnsortedGroup, Settings: core.Settings{Model: "small-3"}},
		},
	}
}

// A new operation, or one still in group unsorted, runs the model the caller asked for, over the project
// defaults and the unsorted group; a model set on the operation, an override or the call's own override
// still wins, and a sorted operation keeps the registry's model.
func TestResolveWeakOperationUsesCallerModel(t *testing.T) {
	small3 := core.Settings{Model: "small-3"}
	for _, c := range []struct {
		name      string
		op, model string
		typ       core.OperationType
		tenant    string
		override  *core.Settings
		wantModel string
		wantRoute string // the one vendor of the effective route
	}{
		{name: "new operation, caller's model", op: "brand.two", model: "small-2", wantModel: "small-2", wantRoute: "fake-b"},
		{name: "new operation, no model", op: "brand.two", wantModel: "small-1", wantRoute: "fake-a"},
		{name: "no operation, caller's model", op: "", model: "small-2", wantModel: "small-2", wantRoute: "fake-b"},
		{name: "new embedding operation", op: "embed.new", model: "embed-1", typ: core.TypeEmbedding, wantModel: "embed-1", wantRoute: "fake-a"},
		{name: "unsorted, no settings", op: "sorted.none", model: "small-2", wantModel: "small-2", wantRoute: "fake-b"},
		{name: "unsorted, own model", op: "sorted.own", model: "small-2", wantModel: "small-3", wantRoute: "fake-a"},
		{name: "an override beats the caller", op: "brand.two", model: "small-2", tenant: "t9", wantModel: "small-3", wantRoute: "fake-a"},
		{name: "sorted operation, the registry wins", op: "support.reply", model: "small-2", wantModel: "small-1", wantRoute: "fake-a"},
		{name: "the call's override beats the caller", op: "brand.two", model: "small-2", override: &small3, wantModel: "small-3", wantRoute: "fake-a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			typ := c.typ
			if typ == "" {
				typ = core.TypeChat
			}
			res, err := registry.ResolveFrom(weakSnap(), core.ResolveInput{Project: "demo", Operation: c.op, RequestedModel: c.model,
				Type: typ, Tenant: c.tenant, Override: c.override})
			if err != nil {
				t.Fatalf("%s with model %q: %v", c.op, c.model, err)
			}
			if res.ModelName != c.wantModel || res.Settings.Model != c.wantModel || res.Type != typ {
				t.Fatalf("%s with model %q: model %s (settings %s), type %s; want %s, %s",
					c.op, c.model, res.ModelName, res.Settings.Model, res.Type, c.wantModel, typ)
			}
			// The unsorted group's vendor order [fake-a] belongs to small-1: a level that changes the model drops it,
			// so small-2 runs on its own route, fake-b.
			if r := res.Model.Route; len(r) != 1 || len(r[0].Vendors) != 1 || r[0].Vendors[0].Vendor != c.wantRoute {
				t.Fatalf("%s with model %q: route %+v, want %s", c.op, c.model, r, c.wantRoute)
			}
		})
	}
}

// A vendor order the project defaults set with no model stays for a call that names a model, whatever the
// operation: new, unsorted, sorted or none. The defaults set no model for the caller's to replace.
func TestResolveModellessVendorOrderStays(t *testing.T) {
	snap := &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{Defaults: core.Settings{Vendors: []string{"fake-a"}}},
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1"},
			"fake-b": {Adapter: "openai", BaseURL: "http://127.0.0.1:9902/v1"},
		},
		Models: map[string]core.ModelSpec{"small-2": {Types: []core.OperationType{core.TypeChat},
			Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b"}}}, {Vendors: []core.RouteVendor{{Vendor: "fake-a"}}}}}},
		Groups: map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support"},
			"sorted.none":   {Group: core.UnsortedGroup},
		},
	}
	for _, op := range []string{"brand.new", "sorted.none", "support.reply", ""} {
		res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: op, RequestedModel: "small-2", Type: core.TypeChat})
		if err != nil {
			t.Fatalf("operation %q: %v", op, err)
		}
		if r := res.Model.Route; res.ModelName != "small-2" || len(r) != 1 || len(r[0].Vendors) != 1 || r[0].Vendors[0].Vendor != "fake-a" {
			t.Fatalf("operation %q: model %s, route %+v; want small-2 on fake-a alone", op, res.ModelName, r)
		}
	}
}
