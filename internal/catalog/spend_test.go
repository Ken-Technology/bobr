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

func TestSpendTime(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"2026-10-01", "2026-10-01T00:00:00Z"},
		{"2026-10-01T15:04:05+02:00", "2026-10-01T15:04:05+02:00"},
		{"2026-10-01T15:04:05Z", "2026-10-01T15:04:05Z"},
	} {
		if got, err := spendTime("since", tc.in); err != nil || got != tc.want {
			t.Errorf("spendTime(since, %q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{"soon", "2026-13-01", "2026-10-01 15:04"} {
		if _, err := spendTime("since", in); err == nil || !strings.Contains(err.Error(), "--since") {
			t.Errorf("spendTime(since, %q) = %v, want an error naming --since", in, err)
		}
	}
	if _, err := spendTime("until", "later"); err == nil || !strings.Contains(err.Error(), "--until") {
		t.Errorf("spendTime(until, later) = %v, want an error naming --until", err)
	}
}

func TestSpendCommand(t *testing.T) {
	c, _, ok := Find([]string{"spend"})
	if !ok || c.Write || c.Print == nil {
		t.Fatalf("spend command: found %v, write %v", ok, c.Write)
	}
	// No flags: by=group only, and no limit.
	req, err := c.Prepare(Values{})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/spend" || req.Query.Encode() != "by=group" || req.Header != nil {
		t.Fatalf("request = %+v", req)
	}
	// Every flag: a date becomes midnight UTC, an RFC 3339 time is kept, --op is sent as operation.
	req, err = c.Prepare(Values{"by": "operation", "interval": "day", "since": "2026-10-01", "until": "2026-11-01T00:00:00+02:00",
		"group": "support", "op": "support.reply", "limit": 5})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"by": {"operation"}, "interval": {"day"}, "since": {"2026-10-01T00:00:00Z"}, "until": {"2026-11-01T00:00:00+02:00"},
		"group": {"support"}, "operation": {"support.reply"}, "limit": {"5"}}
	if req.Query.Encode() != want.Encode() {
		t.Fatalf("query = %s, want %s", req.Query.Encode(), want.Encode())
	}
	if _, err := c.Prepare(Values{"until": "soon"}); err == nil || !strings.Contains(err.Error(), "--until") {
		t.Fatalf("--until soon: %v", err)
	}
	// --by variant passes through as by=variant, and the help and summary name it.
	req, err = c.Prepare(Values{"by": "variant", "op": "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Path != "/admin/v1/spend" || req.Query.Encode() != "by=variant&operation=support.reply" {
		t.Fatalf("--by variant --op support.reply: %s %s", req.Path, req.Query.Encode())
	}
	i := slices.IndexFunc(c.Args, func(a Arg) bool { return a.Name == "by" })
	if i < 0 || !strings.HasSuffix(c.Args[i].Help, "variant or caller") || !strings.HasSuffix(c.Summary, "variant or caller") {
		t.Fatalf("the by help and the summary do not name variant and caller: %+v, %q", c.Args, c.Summary)
	}
	// --by caller and --caller pass through as by=caller and caller=.
	req, err = c.Prepare(Values{"by": "caller", "caller": "ci-bot"})
	if err != nil || req.Query.Encode() != "by=caller&caller=ci-bot" {
		t.Fatalf("--by caller --caller ci-bot: %v %s", err, req.Query.Encode())
	}
}

// spendLines is the printed table, each line split into its fields.
func spendLines(out string) [][]string {
	var lines [][]string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		lines = append(lines, strings.Fields(l))
	}
	return lines
}

func TestSpendPrint(t *testing.T) {
	const rows = `{"key":"","calls":2,"cost_usd":0.000022,"wasted_cost_usd":0,"unpriced_calls":1,"input_tokens":22,"cache_read_tokens":0,
		"cache_write_tokens":0,"cache_write_long_tokens":0,"reasoning_tokens":0,"output_tokens":10,"errors":0@DAY@},
		{"key":"","others":true,"calls":3,"cost_usd":0.000066,"wasted_cost_usd":0.000022,"unpriced_calls":0,"input_tokens":36,
		"cache_read_tokens":4,"cache_write_tokens":1,"cache_write_long_tokens":2,"reasoning_tokens":3,"output_tokens":15,"errors":1@DAY@}`
	header := strings.Fields("KEY CALLS COST_USD WASTED_USD UNPRICED IN CACHE_READ CACHE_WRITE CACHE_WRITE_LONG REASONING OUT ERRORS")
	none := strings.Fields("(none) 2 0.000022 0.000000 1 22 0 0 0 0 10 0")
	others := strings.Fields("(others) 3 0.000066 0.000022 0 36 4 1 2 3 15 1")
	// The total is the answer's, which counts each call once: 4 calls, not the 5 the rows add up to.
	const answerTotal = `,"total":{"calls":4,"cost_usd":0.000088,"wasted_cost_usd":0.000022,"unpriced_calls":1,"input_tokens":58,
		"cache_read_tokens":4,"cache_write_tokens":1,"cache_write_long_tokens":2,"reasoning_tokens":3,"output_tokens":25,"errors":1}`
	total := strings.Fields("TOTAL 4 0.000088 0.000022 1 58 4 1 2 3 25 1")

	// No day: no DAY column.
	var out bytes.Buffer
	if err := printSpend(&out, []byte(`{"rows":[`+strings.ReplaceAll(rows, "@DAY@", "")+`]`+answerTotal+`}`)); err != nil {
		t.Fatal(err)
	}
	got := spendLines(out.String())
	if len(got) != 4 || !slices.Equal(got[0], header) || !slices.Equal(got[1], none) || !slices.Equal(got[2], others) || !slices.Equal(got[3], total) {
		t.Fatalf("printed:\n%s", out.String())
	}
	// The columns line up: every line's second field starts where the header's CALLS does.
	lines := strings.Split(out.String(), "\n")
	at := strings.Index(lines[0], "CALLS")
	for _, l := range lines[1:4] {
		if len(l) <= at || l[at-1] != ' ' || l[at] == ' ' {
			t.Fatalf("line %q is not aligned under CALLS:\n%s", l, out.String())
		}
	}

	// With a day: the DAY column comes first, and TOTAL stands in it.
	out.Reset()
	if err := printSpend(&out, []byte(`{"rows":[`+strings.ReplaceAll(rows, "@DAY@", `,"day":"2026-10-01"`)+`]`+answerTotal+`}`)); err != nil {
		t.Fatal(err)
	}
	got = spendLines(out.String())
	if len(got) != 4 || !slices.Equal(got[0], append([]string{"DAY"}, header...)) || !slices.Equal(got[1], append([]string{"2026-10-01"}, none...)) ||
		!slices.Equal(got[2], append([]string{"2026-10-01"}, others...)) || !slices.Equal(got[3], total) {
		t.Fatalf("printed with a day:\n%s", out.String())
	}

	// No rows.
	out.Reset()
	if err := printSpend(&out, []byte(`{"rows":[],"total":{"calls":0}}`)); err != nil || out.String() != "no calls in this period\n" {
		t.Fatalf("no rows: %q, %v", out.String(), err)
	}
}

func TestSpendSeamFlags(t *testing.T) {
	c, _, ok := Find([]string{"spend"})
	if !ok {
		t.Fatal("no spend command")
	}
	req, err := c.Prepare(Values{"by": "lane", "run": "r1", "source": "gateway", "tagged": true, "trusted": "false"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"by": {"lane"}, "run": {"r1"}, "source": {"gateway"}, "tagged": {"true"}, "trusted": {"false"}}
	if req.Query.Encode() != want.Encode() {
		t.Fatalf("query = %s, want %s", req.Query.Encode(), want.Encode())
	}
	if _, err := c.Prepare(Values{"trusted": "yes"}); err == nil || !strings.Contains(err.Error(), "--trusted") {
		t.Fatalf("--trusted yes: %v", err)
	}
}
