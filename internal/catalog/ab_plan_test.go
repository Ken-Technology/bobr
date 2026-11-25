// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"net/url"
	"strings"
	"testing"
)

func TestAbPlanBuild(t *testing.T) {
	c := mustFind(t, "ab", "plan")
	req, err := c.Prepare(Values{"op": "support.draft", "metric": "cost_per_call", "mde": 0.05, "share": 0.5, "since": "14d"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"metric": {"cost_per_call"}, "mde": {"0.05"}, "share": {"0.5"}, "since": {"14d"}}
	if req.Method != "GET" || req.Path != "/admin/v1/operations/support.draft/plan" || req.Query.Encode() != want.Encode() || req.Body != nil {
		t.Errorf("request %s %s?%s, want GET /admin/v1/operations/support.draft/plan?%s", req.Method, req.Path, req.Query.Encode(), want.Encode())
	}

	req, err = c.Prepare(Values{"op": "support.draft", "metric": "cost_per_call", "mde": 0.1, "alpha": 0.01, "power": 0.9,
		"variant": "default", "unit": "tenant"})
	want = url.Values{"metric": {"cost_per_call"}, "mde": {"0.1"}, "alpha": {"0.01"}, "power": {"0.9"}, "variant": {"default"}, "unit": {"tenant"}}
	if err != nil || req.Query.Encode() != want.Encode() {
		t.Errorf("query %s, %v; want %s", req.Query.Encode(), err, want.Encode())
	}

	full := Values{"op": "support.draft", "metric": "cost_per_call", "mde": 0.05}
	for _, name := range []string{"op", "metric", "mde"} {
		v := Values{}
		for k, x := range full {
			if k != name {
				v[k] = x
			}
		}
		if _, err := c.Prepare(v); err == nil || !strings.Contains(err.Error(), "--"+name+" is required") {
			t.Errorf("without --%s: %v", name, err)
		}
	}
}

func TestAbPlanPrint(t *testing.T) {
	body := `{"operation":"support.draft","metric":"cost_per_call","mde":0.05,"alpha":0.05,"power":0.8,"share":1,` +
		`"since":"2026-11-11T03:05:56.08Z","units":200,"baseline":0.004197599999999998,"unit_variance":1.9066305527640512e-7,` +
		`"units_per_day":200,"units_per_arm":{"fixed":68,"sequential":207},"days":3,"days_fixed":1}`
	var out bytes.Buffer
	if err := printPlan(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "support.draft, cost_per_call, since 2026-11-11: 200 units, 200 a day\n" +
		"baseline 0.0041976, per-unit variance 1.907e-07\n" +
		"to find a 5% change: 207 units per arm sequential (3 days at 100% traffic), 68 fixed (1 day)\n"
	if out.String() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want)
	}

	out.Reset()
	body = `{"operation":"support.draft","metric":"cost_per_call","mde":0.025,"share":0.5,"since":"2026-11-11T00:00:00Z",` +
		`"units":200,"units_per_day":66.66666666666667,"units_per_arm":{"fixed":272,"sequential":820},"days":50,"days_fixed":17}`
	if err := printPlan(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), ": 200 units, 66.7 a day\n") ||
		!strings.Contains(out.String(), "to find a 2.5% change: 820 units per arm sequential (50 days at 50% traffic), 272 fixed (17 days)\n") {
		t.Errorf("printed:\n%s", out.String())
	}
}

func TestAbPlanToolName(t *testing.T) {
	c := mustFind(t, "ab", "plan")
	if ToolName(c) != "ab_plan" || c.Write || c.CLIOnly {
		t.Errorf("tool %s, write %v, CLI only %v; want ab_plan, a read served over MCP", ToolName(c), c.Write, c.CLIOnly)
	}
}
