// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// diffServer is a catalog server that ran the file source demo on demo-v1 to demo-v4, one run each, and the four
// runs. The runs skip the guards: this file tests history, not guards.
func diffServer(t *testing.T) (*catalogServer, [4]core.CatalogRun) {
	t.Helper()
	srv := startCatalog(t, config.Config{})
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "demo")
	var runs [4]core.CatalogRun
	for i := range runs {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", fmt.Sprintf("demo-v%d.yaml", i+1)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srv.dir, "demo.yaml"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		rr, err := srv.Parts.Catalog.Run(context.Background(), "demo", "", modelcat.RunOptions{SkipGuards: true})
		if err != nil || rr.Run.Status != "ok" {
			t.Fatalf("demo-v%d: run %+v %v, want ok", i+1, rr.Run, err)
		}
		runs[i] = rr.Run
	}
	return srv, runs
}

// diffAnswer decodes a diff answer, checking every change has exactly the five keys of the contract.
func diffAnswer(t *testing.T, body []byte) []core.CatalogChange {
	t.Helper()
	var raw struct {
		Changes []map[string]json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.Changes == nil {
		t.Fatalf("not a diff: %v: %s", err, body)
	}
	for _, c := range raw.Changes {
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"after", "before", "field", "run_id", "subject"}) {
			t.Fatalf("a change has keys %q: %s", keys, body)
		}
	}
	var ans core.CatalogDiff
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	return ans.Changes
}

// diffCompact is raw JSON without spacing.
func diffCompact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return buf.String()
}

func TestCatalogDiffRoutes(t *testing.T) {
	srv, runs := diffServer(t)
	id := func(i int) string { return strconv.FormatInt(runs[i].ID, 10) }

	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/diff?since="+id(2), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("diff since the v3 run: %d %s", resp.StatusCode, body)
	}
	changes := diffAnswer(t, body)
	if len(changes) != 1 || changes[0].RunID != runs[3].ID || changes[0].Subject != "offer:demo-a/swift-3" ||
		changes[0].Field != "price.input" || diffCompact(t, changes[0].Before) != "3" || diffCompact(t, changes[0].After) != "2.4" {
		t.Fatalf("diff since the v3 run: %s, want the v4 price cut only", body)
	}

	// Newest first, the limit kept; a time takes the runs started at or after it.
	_, body = srv.Do(t, "GET", "/admin/v1/catalog/diff?limit=2&since="+id(0), "")
	if changes := diffAnswer(t, body); len(changes) != 2 || changes[0].Field != "price.input" || changes[1].RunID != runs[2].ID ||
		changes[1].Subject != "offer:demo-b/swift-4" || changes[1].Field != "*" || string(changes[1].Before) != "null" {
		t.Fatalf("diff since the v1 run, limit 2: %s", body)
	}
	since := url.QueryEscape(runs[0].StartedAt.Add(-time.Hour).Format(time.RFC3339))
	_, body = srv.Do(t, "GET", "/admin/v1/catalog/diff?since="+since, "")
	if changes := diffAnswer(t, body); len(changes) != 13 {
		t.Fatalf("diff since an hour before the first run: %d changes, want the 13 of the four runs: %s", len(changes), body)
	}
	_, body = srv.Do(t, "GET", "/admin/v1/catalog/diff?since="+id(3), "")
	if string(bytes.TrimSpace(body)) != `{"changes":[]}` {
		t.Fatalf("diff since the last run: %s, want no changes", body)
	}

	for _, c := range []struct{ query, want string }{
		{"", "since is required: a run id or an RFC 3339 time"},
		{"?since=nonsense", "since must be a run id or an RFC 3339 time"},
		{"?since=1&limit=0", "limit must be a whole number from 1 to 500"},
		{"?since=1&limit=501", "limit must be a whole number from 1 to 500"},
		{"?since=1&limit=ten", "limit must be a whole number from 1 to 500"},
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/diff"+c.query, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.want)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/runs/"+id(3), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run %d: %d %s", runs[3].ID, resp.StatusCode, body)
	}
	var detail struct {
		Run  core.CatalogRun `json:"run"`
		Diff json.RawMessage `json:"diff"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatal(err)
	}
	if changes := diffAnswer(t, detail.Diff); detail.Run.ID != runs[3].ID || detail.Run.Status != "ok" || detail.Run.Source != "demo" ||
		len(changes) != 1 || changes[0].Field != "price.input" {
		t.Fatalf("run %d: %s", runs[3].ID, body)
	}
	_, body = srv.Do(t, "GET", "/admin/v1/catalog/runs/"+id(0), "")
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatal(err)
	}
	if changes := diffAnswer(t, detail.Diff); len(changes) != 6 || changes[0].Field != "*" || string(changes[0].Before) != "null" {
		t.Fatalf("run %d: %s, want the 6 rows it created", runs[0].ID, body)
	}

	// A sign is not part of a run id: "+<id>" names no run, though the run exists.
	for _, bad := range []string{"abc", "0", "-1", "1.5", "+" + id(0)} {
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/runs/"+bad, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "catalog run id must be a positive whole number")
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/runs/999", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "catalog run 999 does not exist")

	reader, _ := rolesNewKey(t, srv.Server, "reader", core.RoleRead)
	for _, path := range []string{"/admin/v1/catalog/diff?since=" + id(0), "/admin/v1/catalog/runs/" + id(0)} {
		if resp, body := srv.Do(t, "GET", path, "", rolesAs(reader)...); resp.StatusCode != http.StatusOK {
			t.Errorf("read key, %s: %d %s", path, resp.StatusCode, body)
		}
	}
}

func TestCatalogDiffCommand(t *testing.T) {
	srv, runs := diffServer(t)
	id := func(i int) string { return strconv.FormatInt(runs[i].ID, 10) }

	out := srv.MustCLI(t, "catalog", "diff", "--since", id(2))
	want := fmt.Sprintf("run %d  offer:demo-a/swift-3  price.input  3 -> 2.4\n", runs[3].ID)
	if out != want {
		t.Errorf("catalog diff --since %s printed %q, want %q", id(2), out, want)
	}
	out = srv.MustCLI(t, "catalog", "diff", "--run", id(1))
	for _, line := range []string{"offer:demo-b/swift-3  added", "offer:demo-a/swift-3  added", "model:acme/swift-3    added"} {
		if !strings.Contains(out, fmt.Sprintf("run %d  %s\n", runs[1].ID, line)) {
			t.Errorf("catalog diff --run %s printed %q, want a line %q", id(1), out, line)
		}
	}
	if n := strings.Count(out, "\n"); n != 3 {
		t.Errorf("catalog diff --run %s printed %d lines, want 3", id(1), n)
	}
	// With no --since, the last 7 days: every run here started now.
	if out := srv.MustCLI(t, "catalog", "diff", "--limit", "500"); strings.Count(out, "\n") != 13 {
		t.Errorf("catalog diff with no --since printed %q, want the 13 changes of the four runs", out)
	}
	if out := srv.MustCLI(t, "catalog", "diff", "--since", id(3)); out != "No catalog changes.\n" {
		t.Errorf("catalog diff since the last run printed %q", out)
	}
	var ans core.CatalogDiff
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "catalog", "diff", "--since", id(2), "--json")), &ans); err != nil ||
		len(ans.Changes) != 1 || ans.Changes[0].Field != "price.input" {
		t.Errorf("catalog diff --json: %+v %v", ans, err)
	}

	_, stderr, code := srv.CLI(t, "catalog", "diff", "--run", id(1), "--since", id(0))
	if code == 0 || !strings.Contains(stderr, "use --run or --since, not both") {
		t.Errorf("--run with --since: exit %d, stderr %q, want refused", code, stderr)
	}
	_, stderr, code = srv.CLI(t, "catalog", "diff", "--since", "yesterday")
	if code == 0 || !strings.Contains(stderr, "since must be a run id or an RFC 3339 time") {
		t.Errorf("--since yesterday: exit %d, stderr %q", code, stderr)
	}

	cmd := diffCommand(t)
	before := time.Now().UTC().AddDate(0, 0, -7).Truncate(time.Second)
	req, err := cmd.Prepare(catalog.Values{})
	after := time.Now().UTC().AddDate(0, 0, -7)
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/catalog/diff" || req.Query.Get("limit") != "50" {
		t.Fatalf("no arguments: %+v %v", req, err)
	}
	at, err := time.Parse(time.RFC3339, req.Query.Get("since"))
	if err != nil || at.Before(before) || at.After(after) || !strings.HasSuffix(req.Query.Get("since"), "Z") {
		t.Errorf("default since %q, want 7 days ago in UTC, between %s and %s", req.Query.Get("since"), before, after)
	}
	if req, err := cmd.Prepare(catalog.Values{"run": 12}); err != nil || req.Path != "/admin/v1/catalog/runs/12" || len(req.Query) != 0 {
		t.Errorf("--run 12: %+v %v", req, err)
	}
	// A run's changes come whole: a --limit other than the default is refused, not dropped.
	if _, err := cmd.Prepare(catalog.Values{"run": 12, "limit": 10}); err == nil || err.Error() != "--limit applies to --since, not to --run" {
		t.Errorf("--run 12 --limit 10: %v, want refused", err)
	}
	if cmd.Write || cmd.Mutates || cmd.CLIOnly {
		t.Errorf("catalog diff is not a read-only MCP tool: %+v", cmd)
	}
}

// diffCommand is the catalog diff command of the command catalog.
func diffCommand(t *testing.T) catalog.Command {
	t.Helper()
	for _, c := range catalog.All() {
		if strings.Join(c.Path, " ") == "catalog diff" {
			return c
		}
	}
	t.Fatal("the command catalog has no catalog diff")
	return catalog.Command{}
}

// The printed values are fetched data: plain text with control characters made "?", cut to 120 characters.
func TestCatalogDiffPrint(t *testing.T) {
	cmd := diffCommand(t)
	long := strings.Repeat("x", 200)
	body, err := json.Marshal(map[string]any{
		"run": map[string]any{"id": 7, "source": "demo", "project": "", "started_at": "2026-11-20T09:30:00Z", "status": "ok"},
		"diff": map[string]any{"changes": []map[string]any{
			{"run_id": 7, "subject": "offer:demo-a/swift-3", "field": "successor", "before": nil, "after": "acme/\x1b[31mred‮ line\u2028para\u2029end"},
			{"run_id": 7, "subject": "offer:demo-a/swift-3", "field": "capabilities", "before": map[string]any{"tools": true},
				"after": map[string]any{"tools": false, "note": long}},
			{"run_id": 7, "subject": "offer:demo-a/swift-3", "field": "source_url", "before": "", "after": long},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cmd.Print(&out, body); err != nil {
		t.Fatal(err)
	}
	cut := strings.Repeat("x", 117) + "..."
	note := `{"note":"` + strings.Repeat("x", 117-len(`{"note":"`)) + "..."
	want := "run 7  offer:demo-a/swift-3  successor     null -> acme/?[31mred? line?para?end\n" +
		`run 7  offer:demo-a/swift-3  capabilities  {"tools":true} -> ` + note + "\n" +
		"run 7  offer:demo-a/swift-3  source_url    \"\" -> " + cut + "\n"
	if out.String() != want {
		t.Errorf("printed\n%s\nwant\n%s", out.String(), want)
	}
	out.Reset()
	if err := cmd.Print(&out, []byte(`{"run": {"id": 7}, "diff": {"changes": []}}`)); err != nil || out.String() != "No catalog changes.\n" {
		t.Errorf("a run with no changes printed %q %v", out.String(), err)
	}
}
