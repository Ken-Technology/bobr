// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// runsServer is a server with project demo, a second project other, and six finished runs made through the
// store: two of the server source demo, two of demo's vendors and two of other's, alternating.
func runsServer(t *testing.T) (*servertest.Server, map[string][]int64) {
	t.Helper()
	srv := servertest.Start(t)
	ctx := context.Background()
	other := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := srv.Store.CreateProject(ctx, "other", other, fmt.Sprintf("%064x", 7), false); err != nil {
		t.Fatal(err)
	}
	ids := map[string][]int64{}
	at := time.Date(2026, 11, 23, 14, 0, 0, 0, time.UTC)
	for i := range 2 {
		for _, r := range []struct{ source, project, status string }{
			{"demo", "", []string{"ok", "failed"}[i]},
			{"vendors", "demo", "ok"},
			{"vendors", "other", "ok"},
		} {
			run, err := srv.Store.StartRun(ctx, r.source, r.project, at)
			if err != nil {
				t.Fatal(err)
			}
			run.Status, run.FinishedAt, run.Counts = r.status, at.Add(time.Second), map[string]int{"listings": 1}
			if r.status == "failed" {
				run.Error = "demo.yaml does not exist in BOBR_CATALOG_DIR"
			}
			if err := srv.Store.FinishRun(ctx, run); err != nil {
				t.Fatal(err)
			}
			key := r.source + ":" + r.project
			ids[key] = append(ids[key], run.ID)
			at = at.Add(time.Minute)
		}
	}
	return srv, ids
}

// runPage is the answer of GET /admin/v1/catalog/runs.
type runPage struct {
	Runs       []core.CatalogRun `json:"runs"`
	NextCursor string            `json:"next_cursor"`
}

// getRuns calls GET /admin/v1/catalog/runs with query and the given header pairs, and wants 200.
func getRuns(t *testing.T, srv *servertest.Server, query string, header ...string) runPage {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/runs"+query, "", header...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET runs%s: %d %s", query, resp.StatusCode, body)
	}
	var page runPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("GET runs%s: %v: %s", query, err, body)
	}
	if !strings.Contains(string(body), `"next_cursor":`) || !strings.Contains(string(body), `"runs":[`) {
		t.Fatalf("GET runs%s: %s, want runs and next_cursor always", query, body)
	}
	return page
}

func runIDs(runs []core.CatalogRun) []int64 {
	out := make([]int64, 0, len(runs))
	for _, r := range runs {
		out = append(out, r.ID)
	}
	return out
}

func TestCatalogRunsList(t *testing.T) {
	srv, ids := runsServer(t)
	server, demo, other := ids["demo:"], ids["vendors:demo"], ids["vendors:other"]

	// The server's runs and demo's, newest first; never other's.
	page := getRuns(t, srv, "")
	want := []int64{demo[1], server[1], demo[0], server[0]}
	if got := runIDs(page.Runs); !slices.Equal(got, want) || page.NextCursor != "" {
		t.Fatalf("runs %v next %q, want %v and no next page", got, page.NextCursor, want)
	}
	for _, r := range page.Runs {
		if slices.Contains(other, r.ID) || r.Project == "other" {
			t.Errorf("run %+v of project other is listed", r)
		}
	}
	if r := page.Runs[1]; r.Source != "demo" || r.Project != "" || r.Status != "failed" || r.Error == "" || r.FinishedAt.IsZero() ||
		r.Counts["listings"] != 1 || !r.StartedAt.Equal(time.Date(2026, 11, 23, 14, 3, 0, 0, time.UTC)) {
		t.Errorf("run %+v, want the failed server run with its fields", r)
	}

	// One source's runs.
	if got := runIDs(getRuns(t, srv, "?source=demo").Runs); !slices.Equal(got, []int64{server[1], server[0]}) {
		t.Errorf("?source=demo: %v, want %v", got, []int64{server[1], server[0]})
	}
	if got := runIDs(getRuns(t, srv, "?source=vendors").Runs); !slices.Equal(got, []int64{demo[1], demo[0]}) {
		t.Errorf("?source=vendors: %v, want demo's %v", got, []int64{demo[1], demo[0]})
	}

	// Pages of one: next_cursor is the page's last run, and the last page has none.
	var paged []int64
	cursor := ""
	for range 10 {
		q := "?limit=1"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		page := getRuns(t, srv, q)
		paged = append(paged, runIDs(page.Runs)...)
		if len(page.Runs) == 1 && page.NextCursor != fmt.Sprint(page.Runs[0].ID) {
			t.Fatalf("%s: next_cursor %q, want the run's id %d", q, page.NextCursor, page.Runs[0].ID)
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	if !slices.Equal(paged, want) {
		t.Errorf("paged one by one: %v, want %v", paged, want)
	}

	// A read key may list them.
	var read struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "reader", "--role", "read", "--json")), &read); err != nil || read.Key == "" {
		t.Fatalf("key create: %v", err)
	}
	if got := runIDs(getRuns(t, srv, "?limit=2", "Authorization", "Bearer "+read.Key).Runs); !slices.Equal(got, want[:2]) {
		t.Errorf("with a read key: %v, want %v", got, want[:2])
	}

	// The CLI.
	var cli runPage
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "catalog", "runs", "--source", "demo", "--limit", "1", "--json")), &cli); err != nil ||
		!slices.Equal(runIDs(cli.Runs), []int64{server[1]}) || cli.NextCursor != fmt.Sprint(server[1]) {
		t.Errorf("catalog runs --source demo --limit 1 --json: %+v %v", cli, err)
	}
	out := srv.MustCLI(t, "catalog", "runs")
	for _, line := range []string{
		fmt.Sprintf("%-2d  demo     server   failed  2026-11-23 14:03 UTC  listings 1  demo.yaml does not exist in BOBR_CATALOG_DIR", server[1]),
		fmt.Sprintf("%-2d  vendors  demo     ok      2026-11-23 14:04 UTC  listings 1  -", demo[1]),
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("catalog runs printed:\n%s\nwant a line %q", out, line)
		}
	}
}

func TestCatalogRunsBadQuery(t *testing.T) {
	srv, _ := runsServer(t)
	for _, c := range []struct{ query, message string }{
		{"?limit=0", "limit must be a whole number from 1 to 500"},
		{"?limit=501", "limit must be a whole number from 1 to 500"},
		{"?limit=x", "limit must be a whole number from 1 to 500"},
		{"?cursor=x", "cursor must be a run id"},
		{"?cursor=0", "cursor must be a run id"},
		{"?source=%00", "source is not a source name"},
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/runs"+c.query, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.message)
	}
}

// Acceptance step 16, in part: a change key cannot turn a source off; an admin key of the catalog admin project
// turns a built-in source on that has no object yet.
func TestCatalogSourceRoles(t *testing.T) {
	srv := servertest.Start(t)
	change := registryChangeKey(t, srv)

	srv.Env["BOBR_KEY"] = change
	stdout, stderr, code := srv.CLI(t, "catalog", "source", "disable", "demo")
	srv.Env["BOBR_KEY"] = srv.AdminKey
	if code == 0 || !strings.Contains(stderr, "needs the admin role") {
		t.Fatalf("catalog source disable demo with a change key: exit %d, stdout %q, stderr %q; want a failure with the 403 message",
			code, stdout, stderr)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/catalog/sources/demo", `{"enabled": false}`, "Authorization", "Bearer "+change,
		core.HeaderReason, "bobr catalog source disable demo")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	if out := srv.MustCLI(t, "catalog", "source", "enable", "openrouter"); !strings.Contains(out, "catalog_source openrouter is now version 1") {
		t.Errorf("catalog source enable openrouter printed %q", out)
	}
	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "catalog_source", "openrouter", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	var spec core.CatalogSourceSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil || spec.Enabled == nil || !*spec.Enabled || spec.Kind != "openrouter" {
		t.Fatalf("catalog_source openrouter: %s %v, want enabled true", obj.Spec, err)
	}
	if out := srv.MustCLI(t, "catalog", "source", "enable", "openrouter"); !strings.Contains(out, "unchanged") {
		t.Errorf("enabling openrouter again printed %q, want unchanged", out)
	}

	type listed struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		BuiltIn bool   `json:"built_in"`
	}
	var list struct {
		Sources []listed `json:"sources"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "catalog", "source", "list", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Sources, func(s listed) bool { return s.Name == "openrouter" })
	if i < 0 || !list.Sources[i].Enabled || !list.Sources[i].BuiltIn {
		t.Fatalf("catalog source list --json: %+v, want openrouter on", list.Sources)
	}

	srv.MustCLI(t, "catalog", "source", "disable", "openrouter")
	if out := srv.MustCLI(t, "catalog", "source", "list"); !strings.Contains(out, "\nopenrouter  openrouter  off ") {
		t.Errorf("catalog source list after disable printed:\n%s", out)
	}
}
