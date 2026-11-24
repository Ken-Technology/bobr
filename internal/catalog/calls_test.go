// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"net/url"
	"testing"
)

func TestCallsList(t *testing.T) {
	c, _, ok := Find([]string{"calls", "list"})
	if !ok {
		t.Fatal("no calls list command")
	}
	req, err := c.Prepare(Values{"op": "support.reply", "status": "error", "since": "2026-11-01T00:00:00Z", "limit": 10, "cursor": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"operation": {"support.reply"}, "status": {"error"}, "since": {"2026-11-01T00:00:00Z"}, "limit": {"10"}, "cursor": {"abc"}}
	if req.Method != "GET" || req.Path != "/admin/v1/calls" || req.Query.Encode() != want.Encode() || req.Header != nil {
		t.Fatalf("request = %+v", req)
	}

	var out bytes.Buffer
	body := `{"calls":[{"started_at":"2026-11-20T10:00:00.123456Z","operation":"support.reply","model":"small-1","vendor":"fake-a",
		"status":"ok","usage":{"input_tokens":12,"output_tokens":5},"cost_usd":0.000022}],"next_cursor":"next-1"}`
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	const wantOut = "STARTED               OPERATION      MODEL    VENDOR  STATUS  IN  OUT  COST\n" +
		"2026-11-20T10:00:00Z  support.reply  small-1  fake-a  ok      12  5    0.000022\n" +
		"next cursor: next-1\n"
	if out.String() != wantOut {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), wantOut)
	}
}

func TestCallsListSeamFlags(t *testing.T) {
	c, _, ok := Find([]string{"calls", "list"})
	if !ok {
		t.Fatal("no calls list command")
	}
	req, err := c.Prepare(Values{"run": "r1", "source": "eval", "experiment": "x1", "lane": "batch", "job": "j1", "trace": "t1", "tagged": false})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"run": {"r1"}, "source": {"eval"}, "experiment": {"x1"}, "lane": {"batch"}, "job_id": {"j1"},
		"trace_id": {"t1"}, "tagged": {"false"}}
	if req.Query.Encode() != want.Encode() {
		t.Fatalf("query = %s, want %s", req.Query.Encode(), want.Encode())
	}
	// No --tagged sends no tagged: nothing is hidden by default.
	if req, err = c.Prepare(Values{}); err != nil || req.Query.Has("tagged") {
		t.Fatalf("no flags: query %s, %v", req.Query.Encode(), err)
	}
}
