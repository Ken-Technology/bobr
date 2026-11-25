// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// demoGet runs bobr get <kind> <name> --json and decodes the object's spec into spec.
func demoGet(t *testing.T, srv *servertest.Server, spec any, kind string, name ...string) {
	t.Helper()
	var obj struct {
		Spec json.RawMessage `json:"spec"`
	}
	out := srv.MustCLI(t, append(append([]string{"get", kind}, name...), "--json")...)
	if err := json.Unmarshal([]byte(out), &obj); err != nil {
		t.Fatalf("get %s %v: %v\n%s", kind, name, err, out)
	}
	if err := json.Unmarshal(obj.Spec, spec); err != nil {
		t.Fatalf("get %s %v: the spec: %v\n%s", kind, name, err, obj.Spec)
	}
}

// demoEntries is a model's route, one line per entry: "tier <n> <vendor> <vendor model> <lane> tier=<service
// tier> price=<input>/<output>", the price "-" when the entry has none of its own.
func demoEntries(m core.ModelSpec) []string {
	var out []string
	for i, tier := range m.Route {
		for _, rv := range tier.Vendors {
			price := "-"
			if rv.Price != nil {
				price = fmt.Sprintf("%g/%g", rv.Price.Input, rv.Price.Output)
			}
			out = append(out, fmt.Sprintf("tier %d %s %s %s tier=%s price=%s", i, rv.Vendor, rv.VendorModel, rv.LaneOf(), rv.ServiceTier, price))
		}
	}
	return out
}

// TestBatchDemoApplies proves the demo registry applies as an admin does it, and holds the lanes, tiers,
// service tier, prices, operations and settings the demo and the acceptance steps rely on.
func TestBatchDemoApplies(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "apply", "../../examples/batch/demo.yaml", "--reason", "batch demo")

	var small core.ModelSpec
	demoGet(t, srv, &small, "model", "small-1")
	want := []string{
		"tier 0 fake-a s1 sync tier= price=-",
		"tier 0 fake-a s1 flex tier=flex price=0.5/2",
		"tier 0 fake-a s1 batch tier= price=0.5/2",
		"tier 1 fake-b small-one sync tier= price=-",
		"tier 1 fake-b small-one batch tier= price=0.5/2",
	}
	if got := demoEntries(small); !slices.Equal(got, want) || small.Price.Input != 1 || small.Price.Output != 4 ||
		!slices.Equal(small.Types, []core.OperationType{core.TypeChat}) {
		t.Errorf("small-1: types %v, price %g/%g, route\n%q\nwant chat, 1/4 and\n%q", small.Types, small.Price.Input, small.Price.Output, got, want)
	}

	var emb core.ModelSpec
	demoGet(t, srv, &emb, "model", "emb-1")
	want = []string{"tier 0 fake-a e1 sync tier= price=-", "tier 0 fake-a e1 batch tier= price=0.05/0"}
	if got := demoEntries(emb); !slices.Equal(got, want) || emb.Price.Input != 0.1 || !slices.Equal(emb.Types, []core.OperationType{core.TypeEmbedding}) {
		t.Errorf("emb-1: types %v, input %g, route %q; want embedding, 0.1 and %q", emb.Types, emb.Price.Input, got, want)
	}

	for _, v := range []struct {
		name, adapter, url, api string
	}{{"fake-a", "openai", "http://fake-a:9901/v1", ""}, {"fake-b", "anthropic", "http://fake-b:9902", "anthropic"}} {
		var vendor core.VendorSpec
		demoGet(t, srv, &vendor, "vendor", v.name)
		if vendor.Adapter != v.adapter || vendor.BaseURL != v.url || vendor.KeyRef != "" || vendor.Batch == nil ||
			vendor.Batch.API != v.api || vendor.Batch.ExpectedMinutes != 1 || vendor.Batch.CancelMinutes != 1 {
			t.Errorf("vendor %s: %+v batch %+v; want %s at %s, no key, batch api %q, 1 and 1 minutes", v.name, vendor, vendor.Batch, v.adapter, v.url, v.api)
		}
	}

	for _, o := range []struct {
		name, group, model string
		typ                core.OperationType
		maxTokens          int
		sensitive          bool
	}{
		{"support.summarize", "support", "small-1", core.TypeChat, 256, false},
		{"support.private", "support", "small-1", core.TypeChat, 0, true},
		{"docs.embed", "docs", "emb-1", core.TypeEmbedding, 0, false},
	} {
		var op core.OperationSpec
		demoGet(t, srv, &op, "operation", o.name)
		if op.Group != o.group || op.Type != o.typ || op.Settings.Model != o.model || op.Settings.MaxTokens != o.maxTokens ||
			op.Sensitive != o.sensitive || op.NoBatch {
			t.Errorf("operation %s: %+v; want %+v", o.name, op, o)
		}
	}

	var settings core.SettingsSpec
	demoGet(t, srv, &settings, "settings")
	if settings.Batch == nil || !slices.Equal(settings.Batch.Notify, []string{"ops"}) {
		t.Errorf("settings batch %+v, want notify [ops]", settings.Batch)
	}

	// Applying it again changes nothing.
	if out := srv.MustCLI(t, "apply", "../../examples/batch/demo.yaml", "--reason", "batch demo"); out != "no changes\n" {
		t.Errorf("a second apply: %q, want no changes", out)
	}
}
