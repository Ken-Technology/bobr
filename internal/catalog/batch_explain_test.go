// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

// batch explain is one GET: the job id path-escaped, --row as custom_id escaped by the query, no query without
// it; a read, so not a write, and the MCP tool batch_explain.
func TestBatchExplainCommand(t *testing.T) {
	c := mustFind(t, "batch", "explain")
	id := "0190a8b2-7c3d-7e4f-8a1b-2c3d4e5f6a7b"
	req, err := c.Prepare(Values{"id": id, "row": "a/b c"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/batch/jobs/"+id+"/explain" || req.Body != nil {
		t.Fatalf("explain: %s %s %v", req.Method, req.Path, req.Body)
	}
	if got := req.Query.Encode(); got != "custom_id=a%2Fb+c" || req.Query.Get("custom_id") != "a/b c" {
		t.Fatalf("query %q, want custom_id=a%%2Fb+c", got)
	}

	req, err = c.Prepare(Values{"id": id})
	if err != nil || len(req.Query) != 0 {
		t.Fatalf("explain without --row: query %v, %v; want none", req.Query, err)
	}
	if req, err = c.Prepare(Values{"id": "a/b ?c"}); err != nil || req.Path != "/admin/v1/batch/jobs/a%2Fb%20%3Fc/explain" {
		t.Fatalf("the id is not path-escaped: %q, %v", req.Path, err)
	}
	if _, err := c.Prepare(Values{"row": "x"}); err == nil {
		t.Fatal("explain without an id built a request")
	}
	if ToolName(c) != "batch_explain" || c.Write || c.CLIOnly || c.Mutates {
		t.Fatalf("tool %q, write %v, CLI only %v, mutates %v", ToolName(c), c.Write, c.CLIOnly, c.Mutates)
	}
}

// The human form: the events table with the kinds in order, a chunk or "-", and with a row its attempts.
func TestBatchExplainPrint(t *testing.T) {
	c := mustFind(t, "batch", "explain")
	body := `{"job":{"id":"j1","state":"completed"},"chunks":[],
		"events":[
			{"id":1,"job_id":"j1","at":"2026-11-01T10:00:00Z","kind":"planned","rows":3,"detail":{"assignments":[]}},
			{"id":2,"job_id":"j1","at":"2026-11-01T10:00:01Z","kind":"submitted","chunk_id":"c-1","rows":3},
			{"id":3,"job_id":"j1","at":"2026-11-01T12:00:00Z","kind":"cancel_ahead","chunk_id":"c-1","rows":3},
			{"id":4,"job_id":"j1","at":"2026-11-01T12:00:05Z","kind":"escalated","rows":3},
			{"id":5,"job_id":"j1","at":"2026-11-01T12:01:00Z","kind":"completed"}],
		"plans":[],"escalations":[],
		"call_id":"r-1",
		"row":{"custom_id":"b","state":"succeeded","cost_usd":0.003,"attempts":[
			{"attempt":1,"lane":"batch","vendor":"fake-a","vendor_model":"m","tier":0,"status":"error","error_kind":"canceled","latency_ms":1,"usage":{},"cost_usd":0,"cost_source":"none","fell_back":false},
			{"attempt":2,"lane":"sync","vendor":"fake-b","vendor_model":"m","tier":0,"status":"ok","latency_ms":1,"usage":{},"cost_usd":0.003,"cost_source":"none","fell_back":true}]}}`
	var out bytes.Buffer
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	want := [][]string{
		{"AT", "KIND", "CHUNK", "ROWS"},
		{"2026-11-01T10:00:00Z", "planned", "-", "3"},
		{"2026-11-01T10:00:01Z", "submitted", "c-1", "3"},
		{"2026-11-01T12:00:00Z", "cancel_ahead", "c-1", "3"},
		{"2026-11-01T12:00:05Z", "escalated", "-", "3"},
		{"2026-11-01T12:01:00Z", "completed", "-", "0"},
		nil,
		{"row", "b", "(call", "r-1):", "succeeded"},
		{"ATTEMPT", "LANE", "VENDOR", "STATUS", "KIND", "COST_USD"},
		{"1", "batch", "fake-a", "error", "canceled", "0"},
		{"2", "sync", "fake-b", "ok", "-", "0.003"},
	}
	if len(lines) != len(want) {
		t.Fatalf("%d lines, want %d:\n%s", len(lines), len(want), out.String())
	}
	for i, w := range want {
		if got := strings.Fields(lines[i]); strings.Join(got, " ") != strings.Join(w, " ") {
			t.Errorf("line %d: %q, want %q", i, got, w)
		}
	}

	// Without a row, only the events table.
	out.Reset()
	if err := c.Print(&out, []byte(`{"job":{"id":"j1"},"chunks":[],"events":[{"id":1,"job_id":"j1","at":"2026-11-01T10:00:00Z","kind":"planned"}],"plans":[],"escalations":[]}`)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "ATTEMPT") || strings.Count(out.String(), "\n") != 2 {
		t.Fatalf("without a row:\n%s", out.String())
	}
}
