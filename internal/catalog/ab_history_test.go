// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestABHistoryAndList(t *testing.T) {
	history := mustFind(t, "ab", "history")
	list := mustFind(t, "ab", "list")
	if history.Write || list.Write || history.CLIOnly || list.CLIOnly || ToolName(history) != "ab_history" || ToolName(list) != "ab_list" {
		t.Fatalf("ab history: write %v, tool %s; ab list: write %v, tool %s", history.Write, ToolName(history), list.Write, ToolName(list))
	}

	for _, tc := range []struct {
		c    Command
		v    Values
		want string
	}{
		{history, Values{"name": "draft-concise", "metric": "cost_per_call", "phase": 2},
			"GET /admin/v1/experiments/draft-concise/history?metric=cost_per_call&phase=2"},
		{history, Values{"name": "draft-concise", "metric": "cost_per_call"},
			"GET /admin/v1/experiments/draft-concise/history?metric=cost_per_call"},
		{history, Values{"name": "a b", "metric": "outcome:reply"},
			"GET /admin/v1/experiments/a%20b/history?metric=outcome%3Areply"},
		{list, Values{"op": "support.draft", "state": "running"}, "GET /admin/v1/experiments?operation=support.draft&state=running"},
		{list, Values{"state": "draft"}, "GET /admin/v1/experiments?state=draft"},
		{list, Values{}, "GET /admin/v1/experiments"},
	} {
		req, err := tc.c.Prepare(tc.v)
		if err != nil {
			t.Fatalf("%v %v: %v", tc.c.Path, tc.v, err)
		}
		got := req.Method + " " + req.Path
		if len(req.Query) > 0 {
			got += "?" + req.Query.Encode()
		}
		if got != tc.want || req.Body != nil {
			t.Errorf("%v %v = %s, want %s", tc.c.Path, tc.v, got, tc.want)
		}
	}
	if _, err := history.Prepare(Values{"name": "draft-concise"}); err == nil || !strings.Contains(err.Error(), "--metric") {
		t.Errorf("ab history without --metric: %v", err)
	}

	printed := func(c Command, body string) string {
		t.Helper()
		var b bytes.Buffer
		if err := c.Print(&b, []byte(body)); err != nil {
			t.Fatalf("%v print: %v", c.Path, err)
		}
		return b.String()
	}

	points := `{"points":[
		{"hour":"2026-11-24T10:00:00Z","computed_at":"2026-11-24T10:55:00Z","phase":2,"metric":"cost_per_call",
		 "arms":[{"variant":"default","value":0.004217733,"n":1010},{"variant":"concise","value":0.000358709,"n":990}],
		 "comparisons":[{"variant":"concise","change":-0.003859024,"low":-0.0039123456789,"high":-0.0038,"verdict":"better","alpha":0.05}]},
		{"hour":"2026-11-24T11:00:00Z","computed_at":"2026-11-24T11:05:00Z","phase":2,"metric":"cost_per_call",
		 "arms":[{"variant":"default","n":1},{"variant":"concise","value":0.0004,"n":1}],
		 "comparisons":[{"variant":"concise","verdict":"undecided","alpha":0.05}]}]}`
	want := "2026-11-24T10:00:00Z phase 2 cost_per_call: default 0.004217733 (n 1010), concise 0.000358709 (n 990); " +
		"concise -0.003859024 [-0.0039123457, -0.0038] better\n" +
		"2026-11-24T11:00:00Z phase 2 cost_per_call: default - (n 1), concise 0.0004 (n 1); concise - - undecided\n"
	if got := printed(history, points); got != want {
		t.Errorf("ab history printed:\n%s\nwant:\n%s", got, want)
	}
	if got := printed(history, `{"points":[]}`); got != "no hourly points yet\n" {
		t.Errorf("ab history with no point printed %q", got)
	}

	experiments := `{"experiments":[
		{"name":"draft-concise","version":3,"spec":{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running"},
		 "phase":{"number":2,"start":"2026-11-24T09:00:00Z","change_id":7,"weights":{"default":50,"concise":50},"arms":["concise","default"],"variants":[]},
		 "report_phase":2,"computed_at":"2026-11-24T10:55:00Z","split":"ok",
		 "verdict":{"status":"better","winner":"concise","decided":true},
		 "primary":{"metric":"cost_per_call","better":"lower","role":"decides","arms":[],
		  "comparisons":[{"variant":"concise","change":-0.0038,"relative":-0.915,"relative_low":-0.9204,"relative_high":-0.9097,"verdict":"better","alpha":0.05}]}},
		{"name":"draft-long","version":1,"spec":{"operation":"support.draft","primary":{"metric":"cost_per_call"}}},
		{"name":"reply-short","version":2,"spec":{"operation":"support.reply","primary":{"metric":"latency_ms"},"state":"running"},
		 "phase":{"number":1,"start":"2026-11-24T09:00:00Z","change_id":9,"weights":{"default":90,"short":10},"arms":["default","short"],"variants":[]},
		 "report_phase":1,"split":"too_few","verdict":{"status":"undecided","decided":false},
		 "primary":{"metric":"latency_ms","better":"lower","role":"decides","arms":[],
		  "comparisons":[{"variant":"short","change":-12.5,"low":-20,"high":-5,"verdict":"undecided","alpha":0.05}]}},
		{"name":"reply-stopped","version":4,"spec":{"operation":"support.reply","primary":{"metric":"latency_ms"},"state":"stopped"},
		 "phase":{"number":2,"start":"2026-11-25T09:00:00Z","change_id":12,"weights":{"default":50,"short":50},"arms":["default","short"],"variants":[]},
		 "report_phase":1,"split":"ok","verdict":{"status":"undecided","decided":false}}]}`
	want = "NAME           OPERATION      STATE    PHASE         WEIGHTS                 SPLIT    VERDICT    PRIMARY\n" +
		"draft-concise  support.draft  running  2             concise 50, default 50  ok       better     concise -91.5% [-92.0%, -91.0%]\n" +
		"draft-long     support.draft  draft    -             -                       -        -          -\n" +
		"reply-short    support.reply  running  1             default 90, short 10    too_few  undecided  short -12.5 [-20, -5]\n" +
		"reply-stopped  support.reply  stopped  2 (report 1)  default 50, short 50    ok       undecided  -\n"
	if got := printed(list, experiments); got != want {
		t.Errorf("ab list printed:\n%s\nwant:\n%s", got, want)
	}
	if got := printed(list, `{"experiments":[]}`); got != "no experiments\n" {
		t.Errorf("ab list with no experiment printed %q", got)
	}
	if got := printed(list, `{"experiments":[],"archived":2}`); got != "no experiments\n2 imported experiments: bobr ab archive list\n" {
		t.Errorf("ab list with no experiment and two archived printed %q", got)
	}
}
