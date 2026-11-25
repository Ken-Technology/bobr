// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestBudgetCommands(t *testing.T) {
	list := mustFind(t, "budget", "list")
	if list.Write || list.Print == nil || len(list.Args) != 0 {
		t.Fatalf("budget list: write %v, args %v", list.Write, list.Args)
	}
	req, err := list.Prepare(Values{})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/budgets" || len(req.Query) != 0 {
		t.Fatalf("budget list request: %+v %v", req, err)
	}

	show := mustFind(t, "budget", "show")
	if show.Write || show.Print == nil || show.Usage() != "budget show <name>" {
		t.Fatalf("budget show: write %v, usage %q", show.Write, show.Usage())
	}
	// The name is escaped into the path; bucket, limit and cursor go in the query.
	req, err = show.Prepare(Values{"name": "b 1/x", "bucket": "tenant=acme", "limit": 50, "cursor": "100"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"bucket": {"tenant=acme"}, "limit": {"50"}, "cursor": {"100"}}
	if req.Method != "GET" || req.Path != "/admin/v1/budgets/b%201%2Fx" || req.Query.Encode() != want.Encode() {
		t.Fatalf("budget show request: %+v, want the query %s", req, want.Encode())
	}
	if !strings.Contains(req.Query.Encode(), "bucket=tenant%3Dacme") {
		t.Fatalf("the bucket is not escaped in the query: %s", req.Query.Encode())
	}
	// Only the name: no query.
	if req, err = show.Prepare(Values{"name": "b1"}); err != nil || req.Path != "/admin/v1/budgets/b1" || len(req.Query) != 0 {
		t.Fatalf("budget show b1: %+v %v", req, err)
	}
	if _, err := show.Prepare(Values{}); err == nil || !strings.Contains(err.Error(), "<name>") {
		t.Fatalf("budget show with no name: %v", err)
	}
}

func TestBudgetListPrint(t *testing.T) {
	const body = `{"budgets":[
		{"name":"fake-a-monthly","spec":{"limit":5,"metric":"usd","window":"month","mode":"enforce"},"state":"alert","spent":4,"limit":5,"used":0.8,
		 "bucket_counts":{"alert":1}},
		{"name":"tenant-cap","spec":{"split_by":["tenant"],"limit":3,"metric":"calls","window":"day","mode":"enforce","hard":true},"state":"exhausted",
		 "spent":4.5,"limit":3,"used":1,"bucket_counts":{"ok":2,"exhausted":1}},
		{"name":"watch","spec":{"limit":100,"metric":"tokens","window":"total","mode":"observe"},"state":"counting","spent":0.0000221,"limit":100,"used":0,
		 "bucket_counts":{"ok":1}}]}`
	var out bytes.Buffer
	if err := printBudgetList(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	got := spendLines(out.String())
	want := [][]string{
		strings.Fields("NAME STATE SPENT LIMIT METRIC WINDOW MODE BUCKETS"),
		strings.Fields("fake-a-monthly alert 4 5 usd month enforce 1 (1 alert)"),
		strings.Fields("tenant-cap exhausted 4.5 3 calls day enforce hard 3 (1 exhausted)"),
		strings.Fields("watch counting 0.000022 100 tokens total observe 1"),
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("budget list prints\n%s\nwant\n%q", out.String(), want)
	}

	out.Reset()
	if err := printBudgetList(&out, []byte(`{"budgets":[]}`)); err != nil || out.String() != "no budgets\n" {
		t.Fatalf("no budgets: %q %v", out.String(), err)
	}
	if err := printBudgetList(&out, []byte(`not json`)); err == nil {
		t.Fatal("a body that is not JSON printed")
	}
	if got := budgetBucketCounts(map[core.BudgetLevel]int{core.BudgetLevelOver: 1, core.BudgetLevelExhausted: 1, core.BudgetLevelAlert: 2, core.BudgetLevelOK: 3}); got != "7 (1 over, 1 exhausted, 2 alert)" {
		t.Fatalf("bucket counts: %q", got)
	}
}

func TestBudgetShowPrint(t *testing.T) {
	const body = `{"name":"tenant-cap","spec":{"split_by":["tenant"],"limit":3,"metric":"usd","window":"month","mode":"enforce","hard":true},
		"def_hash":"abc","state":"exhausted","window_start":"2026-11-01T00:00:00Z","resets_at":"2026-12-01T00:00:00Z",
		"spent":4,"limit":3,"used":1,"bucket_counts":{"ok":1,"exhausted":1},
		"buckets":[{"bucket":"tenant=t-new","spent":3,"limit":3,"used":1,"remaining":0,"state":"exhausted"},
		           {"bucket":"tenant=t1","spent":1,"limit":3,"used":0.3333333333,"remaining":2,"state":"ok"}],
		"next_cursor":"2",
		"forecast":{"bucket":"tenant=t1","spent":1,"remaining":2,"rate_per_day":0.5,"since":"2026-11-18T00:00:00Z",
		            "runs_out_at":"2026-11-29T00:00:00Z","runs_out_in_window":true},
		"bounds":{"in_flight":2,"overshoot_estimate":0.01,"early_refusal_max":0.02},
		"untrusted_spent":0.25}`
	var out bytes.Buffer
	if err := printBudgetShow(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := `budget tenant-cap: exhausted
spent 4, limit 3 usd per bucket (fullest bucket at 100%)
window month from 2026-11-01T00:00:00Z, resets 2026-12-01T00:00:00Z

BUCKET         SPENT  LIMIT  USED   STATE
tenant=t-new   3      3      100%   exhausted
tenant=t1      1      3      33.3%  ok

forecast: bucket tenant=t1 runs out 2026-11-29T00:00:00Z, at 0.5 usd a day
bounds: 2 tries in flight, may go over by about 0.01, may refuse up to 0.02 early
untrusted spend: 0.25 usd from rows apps posted, which never count
more buckets: bobr budget show tenant-cap --cursor 2
`
	// Compared word by word, so the table's padding is tabwriter's business.
	if got := spendLines(out.String()); !slices.EqualFunc(got, spendLines(want), slices.Equal) {
		t.Fatalf("budget show prints\n%s\nwant\n%s", out.String(), want)
	}

	// The same budget with --bucket: the top holds that bucket's numbers, and the line names it.
	out.Reset()
	const one = `{"name":"tenant-cap","spec":{"split_by":["tenant"],"limit":3,"metric":"usd","window":"month","mode":"enforce","hard":true},
		"state":"ok","window_start":"2026-11-01T00:00:00Z","spent":1,"limit":3,"used":0.3333333333,"bucket_counts":{"ok":1,"exhausted":1},
		"buckets":[{"bucket":"tenant=t1","spent":1,"limit":3,"used":0.3333333333,"remaining":2,"state":"ok"}]}`
	if err := printBudgetShow(&out, []byte(one)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "bucket tenant=t1: spent 1 of 3 usd (33.3%)\n") || strings.Contains(out.String(), "fullest") {
		t.Errorf("budget show tenant-cap --bucket tenant=t1 prints\n%s", out.String())
	}

	// An unsplit total budget with none of the parts other tasks compute: its one bucket is (all), it never resets,
	// and no forecast, bounds or untrusted line is printed.
	out.Reset()
	const plain = `{"name":"watch","spec":{"limit":5,"metric":"calls","window":"total","mode":"observe"},"state":"ok",
		"window_start":"2026-01-01T00:00:00Z","spent":1,"limit":5,"used":0.2,"bucket_counts":{"ok":1},
		"buckets":[{"bucket":"","spent":1,"limit":5,"used":0.2,"remaining":4,"state":"ok"}]}`
	if err := printBudgetShow(&out, []byte(plain)); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"budget watch: ok", "spent 1 of 5 calls (20%)", "window total from 2026-01-01T00:00:00Z, never resets", "(all)"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("budget show watch prints\n%s\nwithout %q", out.String(), line)
		}
	}
	for _, word := range []string{"forecast", "bounds", "untrusted", "more buckets"} {
		if strings.Contains(out.String(), word) {
			t.Errorf("budget show watch prints %q:\n%s", word, out.String())
		}
	}
}
