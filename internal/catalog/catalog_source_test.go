// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestCatalogSourceCommands(t *testing.T) {
	prepare := func(args ...string) (Command, Request) {
		t.Helper()
		c, rest, ok := Find(args)
		if !ok {
			t.Fatalf("no command for %q", args)
		}
		v := Values{}
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--source", "--cursor", "--reason":
				v[strings.TrimPrefix(rest[i], "--")] = rest[i+1]
				i++
			case "--limit":
				x, err := ParseValue(ArgInt, rest[i+1])
				if err != nil {
					t.Fatal(err)
				}
				v["limit"] = x
				i++
			case "--dry-run":
				v["dry-run"] = true
			default:
				v["name"] = rest[i]
			}
		}
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return c, req
	}
	body := func(req Request) map[string]any {
		t.Helper()
		b, err := json.Marshal(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("body %s: %v", b, err)
		}
		return m
	}

	c, req := prepare("catalog", "source", "list")
	if c.Write || req.Method != "GET" || req.Path != "/admin/v1/catalog/sources" || len(req.Query) != 0 || req.Body != nil {
		t.Errorf("source list: write %v, %+v", c.Write, req)
	}

	c, req = prepare("catalog", "source", "enable", "openrouter")
	if !c.Write || c.NeedsReason || req.Method != "PUT" || req.Path != "/admin/v1/catalog/sources/openrouter" ||
		!reflect.DeepEqual(body(req), map[string]any{"enabled": true}) || len(req.Query) != 0 ||
		req.Header[core.HeaderReason] != "bobr catalog source enable openrouter" {
		t.Errorf("source enable: write %v, needs reason %v, %+v body %v", c.Write, c.NeedsReason, req, body(req))
	}
	if !strings.Contains(c.Summary, "every project on the server") || !strings.Contains(c.Summary, "admin role in the catalog admin project") {
		t.Errorf("source enable summary %q: want it to say it changes every project and needs admin in the catalog admin project", c.Summary)
	}

	c, req = prepare("catalog", "source", "disable", "demo")
	if !c.Write || c.NeedsReason || req.Method != "PUT" || req.Path != "/admin/v1/catalog/sources/demo" ||
		!reflect.DeepEqual(body(req), map[string]any{"enabled": false}) || req.Header[core.HeaderReason] != "bobr catalog source disable demo" {
		t.Errorf("source disable: write %v, needs reason %v, %+v body %v", c.Write, c.NeedsReason, req, body(req))
	}
	if !strings.Contains(c.Summary, "every project on the server") || !strings.Contains(c.Summary, "admin role in the catalog admin project") {
		t.Errorf("source disable summary %q", c.Summary)
	}
	_, req = prepare("catalog", "source", "disable", "demo", "--reason", "too noisy", "--dry-run")
	if req.Query.Encode() != "dry_run=true" || req.Header[core.HeaderReason] != "too noisy" {
		t.Errorf("source disable --dry-run --reason: %+v", req)
	}

	c, req = prepare("catalog", "runs")
	if c.Write || req.Method != "GET" || req.Path != "/admin/v1/catalog/runs" || len(req.Query) != 0 {
		t.Errorf("runs: %+v", req)
	}
	_, req = prepare("catalog", "runs", "--source", "demo", "--limit", "5")
	if req.Query.Encode() != "limit=5&source=demo" {
		t.Errorf("runs --source demo --limit 5: %s", req.Query.Encode())
	}
	_, req = prepare("catalog", "runs", "--cursor", "41")
	if req.Query.Encode() != "cursor=41" {
		t.Errorf("runs --cursor 41: %s", req.Query.Encode())
	}
	if c, _ := prepare("catalog", "source", "enable", "x"); c.CLIOnly {
		t.Error("source enable is CLI-only; it is an MCP tool too")
	}

	cmd, _, _ := Find([]string{"catalog", "source", "enable"})
	if _, err := cmd.Prepare(Values{}); err == nil || !strings.Contains(err.Error(), "<name> is required") {
		t.Errorf("source enable with no name: %v", err)
	}
}

func TestCatalogSourcePrint(t *testing.T) {
	render := func(f func(w *bytes.Buffer) error) string {
		t.Helper()
		var b bytes.Buffer
		if err := f(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	list := `{"sources": [
		{"name": "litellm", "kind": "litellm", "location": "https://example.com/prices.json", "enabled": true, "every_seconds": 21600,
		 "built_in": true, "version": 0, "state": {"name": "litellm", "last_ok_at": "2026-11-23T14:05:00Z", "failures": 0}, "skipped": "offline"},
		{"name": "openrouter", "kind": "openrouter", "enabled": false, "every_seconds": 21600, "built_in": true, "version": 2,
		 "state": {"name": "openrouter", "failures": 0}, "skipped": "disabled"},
		{"name": "demo", "kind": "file", "location": "demo.yaml", "enabled": true, "every_seconds": 600, "built_in": false, "version": 1,
		 "state": {"name": "demo", "failures": 2, "last_error": "demo.yaml does not exist"}, "last_status": "failed", "skipped": ""},
		{"name": "modelsdev", "kind": "modelsdev", "enabled": true, "every_seconds": 21600, "built_in": true, "version": 0,
		 "state": {"name": "modelsdev", "last_ok_at": "2026-11-23T14:05:00Z", "failures": 0}, "last_status": "guarded", "skipped": ""}]}`
	got := render(func(w *bytes.Buffer) error { return printSourceList(w, []byte(list)) })
	for _, want := range []string{
		"NAME        KIND        ON   EVERY  BUILT-IN  SKIPPED   LAST RUN  LAST GOOD             FAILURES",
		"litellm     litellm     on   6h     built-in  offline   -         2026-11-23 14:05 UTC  0",
		"openrouter  openrouter  off  6h     built-in  disabled  -         -                     0",
		"demo        file        on   10m    -         -         failed    -                     2",
		"modelsdev   modelsdev   on   6h     built-in  -         guarded   2026-11-23 14:05 UTC  0",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("source list printed:\n%s\nwant a line %q", got, want)
		}
	}
	if got := render(func(w *bytes.Buffer) error { return printSourceList(w, []byte(`{"sources": []}`)) }); got != "no catalog sources\n" {
		t.Errorf("no sources printed %q", got)
	}

	long := strings.Repeat("e", 100)
	runs := `{"runs": [
		{"id": 9, "source": "vendors", "project": "demo", "started_at": "2026-11-23T15:00:00Z", "status": "ok",
		 "counts": {"listings": 2, "matched": 2, "unmatched": 0}},
		{"id": 8, "source": "demo", "project": "", "started_at": "2026-11-23T14:05:00Z", "status": "failed",
		 "error": "line one\nline two ` + long + `"}], "next_cursor": "8"}`
	got = render(func(w *bytes.Buffer) error { return printRuns(w, []byte(runs)) })
	for _, want := range []string{
		"ID  SOURCE   PROJECT  STATUS  STARTED               COUNTS                 ERROR",
		"9   vendors  demo     ok      2026-11-23 15:00 UTC  listings 2, matched 2  -",
		"8   demo     server   failed  2026-11-23 14:05 UTC  -                      line one line two " + strings.Repeat("e", 59) + "...",
		"next: --cursor 8",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("runs printed:\n%s\nwant a line %q", got, want)
		}
	}
	if got := render(func(w *bytes.Buffer) error { return printRuns(w, []byte(`{"runs": [], "next_cursor": ""}`)) }); got != "no catalog runs\n" {
		t.Errorf("no runs printed %q", got)
	}
}

func TestSourceStatusState(t *testing.T) {
	for _, c := range []struct {
		in   sourceInfo
		want string
	}{
		{sourceInfo{Skipped: "offline", LastStatus: "guarded", State: core.SourceState{LastRun: 4}}, "skipped: offline"},
		{sourceInfo{}, "never"},
		// A guarded run wrote nothing, though the source had a good run before it.
		{sourceInfo{LastStatus: "guarded", State: core.SourceState{LastRun: 4, LastOKRun: 3}}, "guarded"},
		{sourceInfo{LastStatus: "guarded", State: core.SourceState{LastRun: 4}}, "guarded"},
		{sourceInfo{LastStatus: "failed", State: core.SourceState{LastRun: 4, LastOKRun: 3, Failures: 1, LastError: "a\nb"}}, "failed (1 in a row): a b"},
		{sourceInfo{LastStatus: "dry_run", State: core.SourceState{LastRun: 4}}, "no good run yet"},
		{sourceInfo{LastStatus: "not_modified", State: core.SourceState{LastRun: 4, LastOKRun: 3}}, "ok"},
	} {
		if got := sourceStatusState(c.in); got != c.want {
			t.Errorf("sourceStatusState(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}
