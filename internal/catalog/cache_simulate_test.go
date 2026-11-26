// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCacheSimulateLevers(t *testing.T) {
	c := mustFind(t, "cache", "simulate")
	if c.Write || c.Print == nil {
		t.Fatalf("cache simulate: write %v, print %v", c.Write, c.Print != nil)
	}
	raw := func(v Values) string {
		t.Helper()
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/cache/simulate" || req.Query != nil {
			t.Fatalf("request %s %s %v", req.Method, req.Path, req.Query)
		}
		b, err := json.Marshal(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, c2 := range []struct {
		v    Values
		want string
	}{
		{Values{"op": "support.reply", "lever": []string{"ttl=long", "breakpoints=system,message:-1", "affinity=signature", "affinity_split=4", "warm_first=on"}},
			`{"operation":"support.reply","plans":[{"ttl":"long","breakpoints":["system","message:-1"],"affinity":"signature","affinity_split":4,"warm_first":true}]}`},
		{Values{"op": "support.reply", "lever": []string{"breakpoints=none", "warm_first=off"}},
			`{"operation":"support.reply","plans":[{"affinity_split":0}]}`},
		// An MCP list arrives as []any.
		{Values{"op": "support.reply", "variant": "concise", "since": "2026-11-01", "lever": []any{"affinity=tenant"}},
			`{"operation":"support.reply","plans":[{"affinity":"tenant","affinity_split":0}],"since":"2026-11-01T00:00:00Z","variant":"concise"}`},
	} {
		if got := raw(c2.v); got != c2.want {
			t.Errorf("%v: body %s, want %s", c2.v, got, c2.want)
		}
	}
	var b struct {
		Since string `json:"since"`
	}
	_ = json.Unmarshal([]byte(raw(Values{"op": "support.reply", "since": "24h", "lever": []string{"ttl=short"}})), &b)
	since, err := time.Parse(time.RFC3339, b.Since)
	if want := time.Now().Add(-24 * time.Hour); err != nil || since.Sub(want).Abs() > time.Minute {
		t.Errorf("--since 24h gives %q, want about %v", b.Since, want)
	}

	for _, c2 := range []struct {
		levers []string
		want   string
	}{
		{[]string{"ttl"}, `lever must be K=V, got "ttl"`},
		{[]string{"color=red"}, `lever must be ttl, breakpoints, affinity, affinity_split or warm_first, got "color"`},
		{[]string{"ttl=long", "ttl=short"}, "lever ttl is given twice"},
		{[]string{"affinity_split=x"}, `lever affinity_split must be a whole number, got "x"`},
		{[]string{"warm_first=maybe"}, `lever warm_first must be on or off, got "maybe"`},
		{[]string{"ttl=forever"}, `plan: ttl must be short or long, got "forever"`},
	} {
		if _, err := c.Prepare(Values{"op": "support.reply", "lever": c2.levers}); err == nil || err.Error() != c2.want {
			t.Errorf("levers %q: %v, want %q", c2.levers, err, c2.want)
		}
	}
	for _, v := range []Values{{"lever": []string{"ttl=long"}}, {"op": "support.reply"}} {
		if _, err := c.Prepare(v); err == nil || !strings.Contains(err.Error(), "is required") {
			t.Errorf("%v: %v, want a required flag", v, err)
		}
	}

	var out bytes.Buffer
	err = c.Print(&out, []byte(`{"calls":600,"baseline":{"read_share":0.4693,"write_share":0.5,"input_cost_usd_day":0.0317,"added_wait_ms":0},`+
		`"plans":[{"plan":{"ttl":"long","breakpoints":["system"],"affinity_split":1},"read_share":0.825,"write_share":0.15,"input_cost_usd_day":0.0133,"added_wait_ms":950}]}`))
	want := "600 calls\n" +
		"RUN                          READ   WRITE  USD/DAY   ADDED WAIT\n" +
		"as recorded                  46.9%  50.0%  0.031700  0 ms\n" +
		"ttl=long breakpoints=system  82.5%  15.0%  0.013300  950 ms\n"
	if err != nil || out.String() != want {
		t.Errorf("print: %v\n%s\nwant\n%s", err, out.String(), want)
	}
}
