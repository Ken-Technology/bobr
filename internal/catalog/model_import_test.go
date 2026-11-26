// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestModelImportCommand(t *testing.T) {
	c, rest, ok := Find([]string{"model", "import"})
	if !ok || len(rest) != 0 {
		t.Fatal("no command model import")
	}
	if !c.Write || !c.NeedsReason || ToolName(c) != "model_import" || c.Usage() != "model import <name> <identity>" {
		t.Errorf("model import: write %v, needs reason %v, tool %s, usage %q", c.Write, c.NeedsReason, ToolName(c), c.Usage())
	}

	req, err := c.Prepare(Values{"name": "swift-1", "identity": "acme/swift-1", "tier": []string{"fake-a", " fake-b, fake-c"},
		"reason": "demo", "on-behalf-of": "DEMO-1", "dry-run": true})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if req.Method != "POST" || req.Path != "/admin/v1/catalog/models/acme/swift-1/import" ||
		string(body) != `{"name":"swift-1","tiers":[["fake-a"],["fake-b","fake-c"]]}` {
		t.Errorf("request %s %s %s", req.Method, req.Path, body)
	}
	if req.Header[core.HeaderReason] != "demo" || req.Header[core.HeaderOnBehalf] != "DEMO-1" || req.Query.Encode() != "dry_run=true" {
		t.Errorf("headers %v, query %s", req.Header, req.Query.Encode())
	}

	// An MCP client sends the tiers as a JSON array; each part of the identity is escaped.
	req, err = c.Prepare(Values{"name": "swift-1", "identity": "acme/swift 1", "tier": []any{"fake-a"}, "reason": "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := json.Marshal(req.Body); req.Path != "/admin/v1/catalog/models/acme/swift%201/import" ||
		string(body) != `{"name":"swift-1","tiers":[["fake-a"]]}` || len(req.Query) != 0 {
		t.Errorf("request %s %s %v", req.Path, body, req.Query)
	}

	for _, tc := range []struct {
		v    Values
		want string
	}{
		{Values{"name": "swift-1", "identity": "swift-1", "tier": []string{"fake-a"}, "reason": "demo"},
			"the identity must be <lab>/<model>, like acme/swift-1"},
		{Values{"name": "swift-1", "identity": "acme/", "tier": []string{"fake-a"}, "reason": "demo"},
			"the identity must be <lab>/<model>, like acme/swift-1"},
		{Values{"name": "swift-1", "identity": "acme/swift-1", "tier": []string{"fake-a,"}, "reason": "demo"},
			`--tier "fake-a,": a vendor name is empty`},
		{Values{"name": "swift-1", "identity": "acme/swift-1", "tier": []string{"fake-a"}}, "--reason is required"},
		{Values{"name": "swift-1", "identity": "acme/swift-1", "reason": "demo"}, "--tier is required"},
	} {
		if _, err := c.Prepare(tc.v); err == nil || err.Error() != tc.want {
			t.Errorf("%v: %v, want %q", tc.v, err, tc.want)
		}
	}
}
