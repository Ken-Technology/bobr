// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"net/url"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

func TestThinkingLevelsRequest(t *testing.T) {
	cmd := mustFind(t, "thinking", "levels")
	for _, c := range []struct {
		v     Values
		query url.Values
	}{
		{Values{}, nil},
		{Values{"model": "large 1"}, url.Values{"model": {"large 1"}}},
	} {
		req, err := cmd.Prepare(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != "GET" || req.Path != "/admin/v1/thinking/levels" || !reflect.DeepEqual(req.Query, c.query) {
			t.Errorf("%v: %+v", c.v, req)
		}
	}
}

// TestPrintThinkingLevels prints the answer for a model on an OpenAI-compatible vendor and an Anthropic one (the
// example of docs/concepts/thinking-levels.md), its family, and a model with no thinking control.
func TestPrintThinkingLevels(t *testing.T) {
	all := []core.ThinkingLevel{core.ThinkingNone, core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh, core.ThinkingMax}
	reg := thinking.Registry{
		Models: map[string]core.ModelSpec{
			"large-1": {Types: []core.OperationType{core.TypeChat}, Capabilities: core.Capabilities{ThinkingLevels: all},
				Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a"}}}, {Vendors: []core.RouteVendor{{Vendor: "fake-b"}}}}},
			"plain-1": {Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a"}}}}},
		},
		Families: map[string]core.FamilySpec{"large": {Current: "large-1"}},
	}
	vendors := map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}, "fake-b": {Adapter: "anthropic"}}
	body, err := json.Marshal(map[string]any{"models": thinking.ModelsThinking(reg, vendors)})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printThinkingLevels(&out, body); err != nil {
		t.Fatal(err)
	}
	want := `family large (now model large-1): none, low, medium, high and max
  fake-a, tier 1: none -> None, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> Xhigh
  fake-b, tier 2: none -> Off, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> Max
model large-1: none, low, medium, high and max
  fake-a, tier 1: none -> None, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> Xhigh
  fake-b, tier 2: none -> Off, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> Max
model plain-1: no thinking control
  fake-a, tier 1: none -> nothing, minimal -> nothing, low -> nothing, medium -> nothing, high -> nothing, max -> nothing
`
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}
