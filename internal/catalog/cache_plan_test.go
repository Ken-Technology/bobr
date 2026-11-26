// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCachePlanCommands(t *testing.T) {
	show := mustFind(t, "cache", "plan", "show")
	req, err := show.Prepare(Values{"op": "support.reply"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/cache/plans" || req.Query.Encode() != "operation=support.reply" || req.Body != nil {
		t.Fatalf("show --op: %+v %v", req, err)
	}
	if req, err = show.Prepare(Values{}); err != nil || req.Query != nil {
		t.Fatalf("show: %+v %v, want no query", req, err)
	}

	history := mustFind(t, "cache", "plan", "history")
	req, err = history.Prepare(Values{"op": "support.reply", "variant": "a"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/cache/plans/history" || req.Query.Encode() != "operation=support.reply&variant=a" {
		t.Fatalf("history: %+v %v", req, err)
	}
	if req, err = history.Prepare(Values{"op": "support.reply"}); err != nil || req.Query.Encode() != "operation=support.reply" {
		t.Fatalf("history --op: %+v %v", req, err)
	}
	if _, err := history.Prepare(Values{"variant": "a"}); err == nil || !strings.Contains(err.Error(), "--op") {
		t.Errorf("history without --op: %v, want a usage error naming --op", err)
	}

	compute := mustFind(t, "cache", "plan", "compute")
	for _, tc := range []struct {
		v    Values
		body string
	}{
		{Values{"op": "support.reply"}, `{"operation":"support.reply"}`},
		{Values{"op": "support.reply", "variant": "a"}, `{"operation":"support.reply","variant":"a"}`},
	} {
		req, err := compute.Prepare(tc.v)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(req.Body)
		if req.Method != "POST" || req.Path != "/admin/v1/cache/plans/compute" || string(body) != tc.body || req.Query != nil || req.Header != nil {
			t.Errorf("compute %v: %+v, body %s; want %s", tc.v, req, body, tc.body)
		}
	}
	if _, err := compute.Prepare(Values{}); err == nil {
		t.Error("compute without --op: no error")
	}
	for _, c := range []Command{show, history, compute} {
		if c.Write || c.CLIOnly || c.Print == nil {
			t.Errorf("%v: write %v, CLI only %v, print %v", c.Path, c.Write, c.CLIOnly, c.Print != nil)
		}
	}
	if show.Mutates || history.Mutates || !compute.Mutates {
		t.Errorf("mutates: show %v, history %v, compute %v; want only compute", show.Mutates, history.Mutates, compute.Mutates)
	}
	if ToolName(show) != "cache_plan_show" || ToolName(history) != "cache_plan_history" || ToolName(compute) != "cache_plan_compute" {
		t.Errorf("tool names %s %s %s", ToolName(show), ToolName(history), ToolName(compute))
	}
}

func TestPrintCachePlans(t *testing.T) {
	var buf bytes.Buffer
	if err := printCachePlans(&buf, []byte(`{"plans":[]}`)); err != nil || buf.String() != "no plans\n" {
		t.Fatalf("empty: %q %v", buf.String(), err)
	}
	buf.Reset()
	body := `{"plans":[
		{"id":12,"project":"demo","operation":"support.reply","variant":"a",
		 "plan":{"ttl":"long","breakpoints":["system"],"affinity":"signature","affinity_split":2,"warm_first":true},
		 "expected_read_share":0.64,"saving_usd_day":1,"levers":[],"reason":"saves","active":true,"created_at":"2026-11-20T12:00:00Z"},
		{"id":9,"project":"demo","operation":"support.reply","variant":"a","plan":{"affinity_split":1},
		 "expected_read_share":0.5,"saving_usd_day":0.125,"levers":[],"reason":"saves","active":false,
		 "created_at":"2026-11-18T09:30:00+02:00","ended_at":"2026-11-20T12:00:00Z","end_reason":"replaced"}]}`
	if err := printCachePlans(&buf, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines: %q", len(lines), buf.String())
	}
	if got := strings.Fields(lines[0]); !slices.Equal(got, []string{"ID", "OPERATION", "VARIANT", "PLAN", "EXPECTED", "SAVING/DAY", "CREATED", "ENDED"}) {
		t.Errorf("header %q", lines[0])
	}
	cells := func(line string) []string {
		var out []string
		for _, c := range strings.Split(line, "  ") {
			if c = strings.TrimSpace(c); c != "" {
				out = append(out, c)
			}
		}
		return out
	}
	want := []string{"12", "support.reply", "a", "ttl long, bp system, affinity signature, split 2, warm first", "64%", "$1.00",
		"2026-11-20T12:00:00Z", "active"}
	if got := cells(lines[1]); !slices.Equal(got, want) {
		t.Errorf("active row %q\n want %q", got, want)
	}
	want = []string{"9", "support.reply", "a", "-", "50%", "$0.12", "2026-11-18T07:30:00Z", "2026-11-20T12:00:00Z (replaced)"}
	if got := cells(lines[2]); !slices.Equal(got, want) {
		t.Errorf("ended row %q\n want %q", got, want)
	}
	if err := printCachePlans(&buf, []byte(`not json`)); err == nil {
		t.Error("a body that is not JSON printed")
	}
}
