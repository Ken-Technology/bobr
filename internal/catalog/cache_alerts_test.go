// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestCacheAlertsCommand(t *testing.T) {
	c := mustFind(t, "cache", "alerts")
	if c.Write || c.CLIOnly || c.Mutates || c.Print == nil {
		t.Fatalf("write %v, CLI only %v, mutates %v: want a read command MCP serves, with a printer", c.Write, c.CLIOnly, c.Mutates)
	}
	if ToolName(c) != "cache_alerts" {
		t.Errorf("tool name %q, want cache_alerts", ToolName(c))
	}

	req, err := c.Prepare(Values{"op": "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/cache/alerts" || req.Body != nil ||
		req.Query.Encode() != "operation=support.reply" {
		t.Fatalf("request %+v, query %s", req, req.Query.Encode())
	}
	req, err = c.Prepare(Values{"since": "2026-11-01"})
	if err != nil || req.Query.Encode() != "since=2026-11-01T00%3A00%3A00Z" {
		t.Fatalf("--since 2026-11-01: %s %v", req.Query.Encode(), err)
	}
	// An RFC 3339 time is sent in UTC with its fraction of a second.
	req, err = c.Prepare(Values{"since": "2026-11-20T15:04:05.25+01:00"})
	if err != nil || req.Query.Get("since") != "2026-11-20T14:04:05.25Z" {
		t.Fatalf("--since 2026-11-20T15:04:05.25+01:00: %s %v, want since 2026-11-20T14:04:05.25Z", req.Query.Encode(), err)
	}
	req, err = c.Prepare(Values{"since": "7d"})
	if err != nil {
		t.Fatal(err)
	}
	since, err := time.Parse(time.RFC3339, req.Query.Get("since"))
	if want := time.Now().Add(-7 * 24 * time.Hour); err != nil || since.Sub(want).Abs() > time.Minute || since.Location() != time.UTC {
		t.Fatalf("--since 7d: %s", req.Query.Encode())
	}
	if _, err := c.Prepare(Values{"since": "soon"}); err == nil || !strings.Contains(err.Error(), "--since") {
		t.Errorf("--since soon: %v, want an error naming --since", err)
	}
}

func TestCacheAlertsPrint(t *testing.T) {
	c := mustFind(t, "cache", "alerts")
	var out bytes.Buffer
	if err := c.Print(&out, []byte(`{"alerts":[]}`)); err != nil || out.String() != "no cache alerts\n" {
		t.Fatalf("no alerts: %q %v", out.String(), err)
	}

	out.Reset()
	body := `{"alerts":[
		{"id":2,"project":"demo","type":"cache.plan_reverted","operation":"support.reply","variant":"b","vendor":"fake-a","day":"2026-11-20T00:00:00Z",
		 "body":{},"created_at":"2026-11-20T15:04:05.5+01:00",
		 "delivered":{"ops":{"state":"sent","at":"2026-11-20T14:04:06Z"},"hook":{"state":"failed","error":"boom","at":"2026-11-20T14:04:06Z"}}},
		{"id":1,"project":"demo","type":"cache.tier_changed","operation":"support.long","variant":"","day":"2026-11-19T00:00:00Z",
		 "body":{},"created_at":"2026-11-19T09:00:00Z","delivered":{}}]}`
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("table:\n%s", out.String())
	}
	want := [][]string{
		{"CREATED", "TYPE", "OPERATION", "VARIANT", "VENDOR", "DAY", "DELIVERED"},
		{"2026-11-20T14:04:05Z", "cache.plan_reverted", "support.reply", "b", "fake-a", "2026-11-20", "hook=failed,ops=sent"},
		{"2026-11-19T09:00:00Z", "cache.tier_changed", "support.long", "-", "-", "2026-11-19", "-"},
	}
	for i, w := range want {
		if got := strings.Fields(lines[i]); strings.Join(got, " ") != strings.Join(w, " ") {
			t.Errorf("line %d: %q, want %q", i, got, w)
		}
	}
}
