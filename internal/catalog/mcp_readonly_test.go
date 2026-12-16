// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// readingPosts are the routes that take their input as a POST body yet store nothing and send nothing out, so
// their MCP tools may be read-only.
var readingPosts = map[string]bool{
	"POST /admin/v1/budget-preview":  true, // budget preview
	"POST /admin/v1/cache/predict":   true, // cache predict
	"POST /admin/v1/cache/simulate":  true, // cache simulate
	"POST /admin/v1/prompts/x/check": true, // prompt check: "writing nothing"
	"POST /admin/v1/prompts/render":  true, // prompt render: no model call
	"POST /admin/v1/query":           true, // query and explain cost, cache, errors
	"POST /admin/v1/vendors/x/test":  true, // vendor test: the samples run inside bobr, not at the vendor
	"POST /v1/batch/plan":            true, // batch plan: "without storing anything"
}

// walkValues are values for arguments by name, so every command builds: a "since" takes a time, not any word.
var walkValues = map[string]any{
	"change-id": "1", "for": "1h", "id": "1", "identity": "acme/swift-1", "kind": "operation", "lever": "ttl=1h",
	"name": "x", "requests": "{}", "rows": `{"custom_id":"r1","request":{}}`, "set-id": "1", "since": "1h", "spec": "{}",
	"template": "https://t.example/{trace_id}", "type": "webhook", "version": 1, "weights": "default=100",
	"file": "kind: operation\nname: x\nspec: {}\n",
}

// walkExtra are the optional arguments a command needs to build: one of a set, or a flag another one needs.
var walkExtra = map[string]catalog.Values{
	"audit origin":      {"at": "2025-03-01T10:00:00Z"},
	"audit set":         {"set-id": "1"},
	"audit write-set":   {"file": `{"writes": [{"kind": "group", "name": "x", "spec": {}}]}`},
	"budget recount":    {"reason": "r"},
	"cache purge":       {"all": true},
	"channel set":       {"url": "https://h.example/x"},
	"comment add":       {"trace": "t1"},
	"comment list":      {"trace": "t1"},
	"dataset add":       {"from-calls": true, "since": "1h"},
	"dataset create":    {"op": "x"},
	"label enqueue":     {"from-run": "1"},
	"op set":            {"model": "m"},
	"outcome add":       {"call": "c1"},
	"prompt run":        {"op": "x"},
	"prompt set":        {"text": "hi"},
	"query":             {"measure": "calls"},
	"rename-many":       {"pair": []string{"x=y"}},
	"quota set":         {"caller": []string{"ci-bot"}},
	"score add":         {"call": "c1"},
	"score list":        {"call": "c1"},
	"set":               {"patch": "{}"},
	"traces delete":     {"trace-id": "t1"},
	"traces settings":   {"sample": 1.0},
	"upstream set":      {"kind": "price_change", "rule": "auto"},
	"variant set":       {"model": "m"},
	"vendor add":        {"adapter": "openai", "base-url": "http://127.0.0.1:1/v1"},
	"vendor add-models": {"id": []string{"small-1-1214"}},
}

// TestMCPReadOnlyOnlyOnReads walks every MCP tool, builds its request and fails when a tool behind a route other
// than GET is listed read-only, unless the route only reads (readingPosts). A client that runs read-only tools
// without asking would otherwise create, start or cancel a batch job, or recount a budget, unasked.
func TestMCPReadOnlyOnlyOnReads(t *testing.T) {
	commands := map[string]catalog.Command{}
	for _, c := range catalog.All() {
		commands[catalog.ToolName(c)] = c
	}
	seen := map[string]bool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		c := commands[tool.Name]
		words := strings.Join(c.Path, " ")
		v := catalog.Values{}
		for _, a := range c.AllArgs() {
			if x, ok := walkValues[a.Name]; ok && (a.Required || a.Positional) {
				v[a.Name] = x
			} else if a.Required {
				v[a.Name] = map[catalog.ArgKind]any{catalog.ArgString: "x", catalog.ArgInt: 1, catalog.ArgFloat: 1.0,
					catalog.ArgBool: true, catalog.ArgList: []string{"x"}}[a.Kind]
			}
		}
		for name, x := range walkExtra[words] {
			v[name] = x
		}
		req, err := c.Prepare(v)
		if err != nil {
			t.Errorf("bobr %s: %v; give it values in walkValues or walkExtra", words, err)
			continue
		}
		route := req.Method + " " + req.Path
		if req.Method == http.MethodGet || !tool.Annotations.ReadOnlyHint {
			continue
		}
		if !readingPosts[route] {
			t.Errorf("bobr %s calls %s and its MCP tool is read-only: set Mutates, Destructive or Write", words, route)
		}
		seen[route] = true
	}
	for route := range readingPosts {
		if !seen[route] {
			t.Errorf("readingPosts lists %s, which no read-only tool calls: remove it", route)
		}
	}
}
