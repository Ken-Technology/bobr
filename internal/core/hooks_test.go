// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"
	"testing"
	"time"
)

func TestParseTraceParent(t *testing.T) {
	const (
		trace  = "4bf92f3577b34da6a3ce929d0e0e4736"
		parent = "00f067aa0ba902b7"
		valid  = "00-" + trace + "-" + parent + "-01"
	)
	got := ParseTraceParent(valid, "k=v")
	if got != (TraceContext{TraceID: trace, ParentID: parent, Sampled: true, State: "k=v"}) {
		t.Fatalf("valid: %+v", got)
	}
	if got := ParseTraceParent("00-"+trace+"-"+parent+"-00", ""); got.TraceID != trace || got.Sampled {
		t.Fatalf("not sampled: %+v", got)
	}
	for name, v := range map[string]string{
		"uppercase hex":  "00-" + strings.ToUpper(trace) + "-" + parent + "-01",
		"zero trace id":  "00-" + strings.Repeat("0", 32) + "-" + parent + "-01",
		"zero parent id": "00-" + trace + "-" + strings.Repeat("0", 16) + "-01",
		"version ff":     "ff-" + trace + "-" + parent + "-01",
		"version 01":     "01-" + trace + "-" + parent + "-01",
		"54 characters":  valid[:54],
		"56 characters":  valid + "0",
		"not hex":        "00-" + trace[:31] + "g-" + parent + "-01",
		"no dashes":      "00x" + trace + "x" + parent + "x01",
		"empty":          "",
	} {
		if got := ParseTraceParent(v, "k=v"); got != (TraceContext{}) {
			t.Errorf("%s: %+v, want the zero value", name, got)
		}
	}
	if got := ParseTraceParent(valid, strings.Repeat("s", 512)); len(got.State) != 512 {
		t.Fatalf("a tracestate of 512 bytes was not kept: %d", len(got.State))
	}
	if got := ParseTraceParent(valid, strings.Repeat("s", 513)); got.State != "" || got.TraceID != trace {
		t.Fatalf("a tracestate of 513 bytes: %+v", got)
	}
	if got := ParseTraceParent(valid, "k=\x01"); got.State != "" {
		t.Fatalf("a tracestate with a control character was kept: %q", got.State)
	}
}

func TestParseCacheControl(t *testing.T) {
	for v, want := range map[string]CacheControl{
		"no-store, max-age=60":                 {NoStore: true, HasMaxAge: true, MaxAge: 60 * time.Second},
		" No-Cache ":                           {NoCache: true},
		"NO-CACHE,no-store":                    {NoCache: true, NoStore: true},
		"foo, max-age=x, max-age=-1":           {},
		"max-age=31536001":                     {},
		"max-age=31536000":                     {HasMaxAge: true, MaxAge: 31536000 * time.Second},
		"max-age=0":                            {HasMaxAge: true},
		"MAX-AGE = 0 ":                         {HasMaxAge: true},
		"max-age=+5":                           {},
		"max-age=99999999999999999999":         {},
		"":                                     {},
		"no-store, max-age=60, foo":            {NoStore: true, HasMaxAge: true, MaxAge: 60 * time.Second},
		"no-cache=x":                           {},
		strings.Repeat(" ", 250) + ",no-store": {},
	} {
		if got := ParseCacheControl(v); got != want {
			t.Errorf("%q: %+v, want %+v", v, got, want)
		}
	}
	if got := ParseCacheControl("no-store," + strings.Repeat(" ", 247)); !got.NoStore {
		t.Fatalf("256 bytes: %+v", got)
	}
	if got := ParseCacheControl("no-store," + strings.Repeat(" ", 247) + "x"); got != (CacheControl{}) {
		t.Fatalf("257 bytes: %+v", got)
	}
}

func TestFormatBudgetHeader(t *testing.T) {
	resets := time.Unix(1764547200, 0)
	m := &BudgetMark{Action: BudgetOver, Budget: "b1", Bucket: "tenant=t1", Used: 0.8333, Remaining: 51, ResetsAt: &resets}
	if got, want := FormatBudgetHeader(m), `name="b1", bucket="tenant=t1", used=0.833, remaining=51.0, resets=1764547200, action=over`; got != want {
		t.Fatalf("full mark:\n got %s\nwant %s", got, want)
	}
	m = &BudgetMark{Action: BudgetBlocked, Budget: "b1", Used: 1.25, Remaining: 0}
	if got, want := FormatBudgetHeader(m), `name="b1", used=1.25, remaining=0.0, action=blocked`; got != want {
		t.Fatalf("no bucket, no reset:\n got %s\nwant %s", got, want)
	}
	m = &BudgetMark{Action: BudgetRerouted, Budget: `a"b\c`, Used: 0.0004, Remaining: -2.5}
	if got, want := FormatBudgetHeader(m), `name="a\"b\\c", used=0.0, remaining=-2.5, action=rerouted`; got != want {
		t.Fatalf("escapes:\n got %s\nwant %s", got, want)
	}
	m = &BudgetMark{Action: BudgetOver, Budget: "b1", Bucket: "tenant=é", Used: 2}
	if got, want := FormatBudgetHeader(m), `name="b1", bucket="tenant=??", used=2.0, remaining=0.0, action=over`; got != want {
		t.Fatalf("non-ASCII:\n got %s\nwant %s", got, want)
	}
	if got := FormatBudgetHeader(nil); got != "" {
		t.Fatalf("nil mark: %q", got)
	}
}
