// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestABReplayBuild(t *testing.T) {
	c, rest, ok := catalog.Find([]string{"ab", "replay"})
	if !ok || len(rest) != 0 {
		t.Fatal("ab replay: not found")
	}
	if catalog.ToolName(c) != "ab_replay" || !c.Write || c.NeedsReason || c.CLIOnly {
		t.Fatalf("tool %s, write %v, needs reason %v, CLI only %v; want ab_replay, a write with a default reason, on MCP",
			catalog.ToolName(c), c.Write, c.NeedsReason, c.CLIOnly)
	}
	for _, tc := range []struct {
		values catalog.Values
		body   string
	}{
		{catalog.Values{"name": "draft-concise", "suite": "s", "phase": 2, "sample": 20}, `{"suite":"s","phase":2,"sample":20}`},
		{catalog.Values{"name": "draft-concise", "suite": "s"}, `{"suite":"s"}`},
		{catalog.Values{"name": "draft-concise", "suite": "s", "sample": 20.0}, `{"suite":"s","sample":20}`},
	} {
		req, err := c.Prepare(tc.values)
		if err != nil {
			t.Fatalf("%v: %v", tc.values, err)
		}
		body, _ := json.Marshal(req.Body)
		if req.Method != "POST" || req.Path != "/admin/v1/experiments/draft-concise/replay" || string(body) != tc.body ||
			!strings.HasPrefix(req.Header[core.HeaderReason], "bobr ab replay draft-concise") {
			t.Errorf("%v: %s %s %s %v, want POST .../replay %s with the command line as the reason", tc.values, req.Method, req.Path, body, req.Header, tc.body)
		}
	}
	if _, err := c.Prepare(catalog.Values{"name": "draft-concise"}); err == nil || !strings.Contains(err.Error(), "--suite") {
		t.Errorf("ab replay without --suite: %v, want a usage error naming --suite", err)
	}
	req, err := c.Prepare(catalog.Values{"name": "draft-concise", "suite": "s", "dry-run": true, "reason": "check"})
	if err != nil || req.Query.Get("dry_run") != "true" || req.Header[core.HeaderReason] != "check" {
		t.Errorf("--dry-run --reason check: %+v, %v", req, err)
	}
}

func TestABReplayPrint(t *testing.T) {
	c, _, _ := catalog.Find([]string{"ab", "replay"})
	var out bytes.Buffer
	body := `{"run_id":"run-1","dataset":"ab.draft-concise.p2-1764000000","phase":2,"cases":{"default":10,"concise":10},` +
		`"baseline":"variant:default","candidates":["variant:default","variant:concise"],"changed":["concise"],"cap_usd":2}`
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "run run-1, dataset ab.draft-concise.p2-1764000000, phase 2: 20 cases (default 10, concise 10), cap 2 USD\n" +
		"concise changed since phase 2; the replay ran its current settings\n"
	if out.String() != want {
		t.Fatalf("print:\n%s\nwant:\n%s", out.String(), want)
	}

	out.Reset()
	dry := `{"run_id":"","dataset":"ab.draft-concise.p2-1764000000","phase":2,"cases":{"default":10,"concise":10},` +
		`"baseline":"variant:default","candidates":["variant:default","variant:concise"],"changed":[],"cap_usd":1.5}`
	if err := c.Print(&out, []byte(dry)); err != nil {
		t.Fatal(err)
	}
	if want := "dry run, dataset ab.draft-concise.p2-1764000000, phase 2: 20 cases (default 10, concise 10), cap 1.5 USD\n"; out.String() != want {
		t.Fatalf("print of a dry run:\n%s\nwant:\n%s", out.String(), want)
	}
}
