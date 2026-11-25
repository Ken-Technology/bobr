// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestDriftCommand(t *testing.T) {
	c, _, ok := Find([]string{"verdicts", "drift"})
	if !ok || c.Write || c.Print == nil || c.CLIOnly {
		t.Fatalf("verdicts drift: found %v, write %v, print %v, CLI only %v", ok, c.Write, c.Print != nil, c.CLIOnly)
	}
	if got := ToolName(c); got != "verdicts_drift" {
		t.Fatalf("tool name %q", got)
	}
	i := slices.IndexFunc(c.Args, func(a Arg) bool { return a.Name == "threshold" })
	if i < 0 || !strings.Contains(c.Args[i].Help, "mean level index") {
		t.Fatalf("the threshold help does not say a score is its mean level index: %+v", c.Args)
	}

	// Only --op: the defaults, and no question.
	req, err := c.Prepare(Values{"op": "lead.fit"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"operation": {"lead.fit"}, "days": {"14"}, "min": {"50"}, "threshold": {"0.15"}}
	if req.Method != "GET" || req.Path != "/admin/v1/verdicts/drift" || req.Query.Encode() != want.Encode() || req.Body != nil || req.Header != nil {
		t.Fatalf("request = %+v, want query %s", req, want.Encode())
	}
	// Every flag, as the MCP server hands numbers over: float64.
	req, err = c.Prepare(Values{"op": "lead.fit", "question": "b2b", "min": float64(5), "days": float64(30), "threshold": 0.2})
	if err != nil {
		t.Fatal(err)
	}
	want = url.Values{"operation": {"lead.fit"}, "question": {"b2b"}, "days": {"30"}, "min": {"5"}, "threshold": {"0.2"}}
	if req.Query.Encode() != want.Encode() {
		t.Fatalf("query = %s, want %s", req.Query.Encode(), want.Encode())
	}
	if _, err := c.Prepare(Values{"question": "b2b"}); err == nil || !strings.Contains(err.Error(), "--op") {
		t.Fatalf("no --op: %v", err)
	}

	// One row flagged shift, one with no baseline, one that disagrees with two vendors.
	var out bytes.Buffer
	body := `{"rows":[
		{"operation":"lead.fit","question":"b2b","kind":"boolean","vendor":"fake-w1","day":"2026-11-25","n":6,"abstained":0,
		 "value":0,"baseline_n":1400,"baseline":0.9,"abstain_rate":0,"baseline_abstain_rate":0,"flags":["shift"]},
		{"operation":"lead.fit","question":"b2b","kind":"boolean","vendor":"fake-w2","day":"2026-11-25","n":10,"abstained":2,
		 "value":0.123456,"baseline_n":0,"baseline":null,"abstain_rate":0.2,"baseline_abstain_rate":null,"flags":[]},
		{"operation":"lead.fit","question":"size\u001b[31m","kind":"choice","vendor":"fake-w3","day":"2026-11-25","n":100,"abstained":0,
		 "value":null,"baseline_n":0,"baseline":null,"abstain_rate":0,"baseline_abstain_rate":null,
		 "distribution":{"small":1},"flags":["abstain","disagree"],"disagree_with":["fake-w1","fake-w2"]}]}`
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	// The question cell shows the escape as U+FFFD; no flag prints "-".
	const table = "DAY         QUESTION   VENDOR   N    VALUE  BASELINE  FLAGS\n" +
		"2026-11-25  b2b        fake-w1  6    0.000  0.900     shift\n" +
		"2026-11-25  b2b        fake-w2  10   0.123  -         -\n" +
		"2026-11-25  size�[31m  fake-w3  100  -      -         abstain,disagree (with fake-w1, fake-w2)\n"
	if out.String() != table {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), table)
	}

	for _, body := range []string{`{"rows":[]}`, `{}`} {
		out.Reset()
		if err := c.Print(&out, []byte(body)); err != nil || out.String() != "no verdicts for this operation in these days\n" {
			t.Errorf("%s printed %q, %v", body, out.String(), err)
		}
	}
}
