// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// guardSync copies testdata/catalog/<file> over demo.yaml, moves the clock a minute on, syncs demo with args
// added, and returns its one run.
func guardSync(t *testing.T, srv *catalogServer, file string, args ...string) core.CatalogRun {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", file))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	srv.clock.Add(time.Minute)
	var res syncResult
	out := srv.MustCLI(t, append([]string{"catalog", "sync", "--source", "demo", "--json"}, args...)...)
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Runs) != 1 {
		t.Fatalf("sync of %s: %v: %s", file, err, out)
	}
	return res.Runs[0]
}

// growDemo syncs demo-v1 to demo-v4 in turn; each run must end ok. It returns v4's run.
func growDemo(t *testing.T, srv *catalogServer) core.CatalogRun {
	t.Helper()
	res := srv.demoSource(t)
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("demo-v1: %+v", res.Runs)
	}
	var run core.CatalogRun
	for _, file := range []string{"demo-v2.yaml", "demo-v3.yaml", "demo-v4.yaml"} {
		if run = guardSync(t, srv, file); run.Status != "ok" || run.Error != "" {
			t.Fatalf("%s: run %+v, want ok", file, run)
		}
	}
	if run.Counts["models"] != 4 || run.Counts["offers"] != 8 {
		t.Fatalf("demo-v4 counts %v, want 4 models and 8 offers", run.Counts)
	}
	return run
}

// guardItem is an open guard review item, as the review_items table holds it.
type guardItem struct {
	project, text, guard, source string
	runID                        int64
}

// openGuards is the open guard items, by subject.
func openGuards(t *testing.T, srv *catalogServer) map[string]guardItem {
	t.Helper()
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT subject, project, details->>'text', details->>'guard',
		details->>'source', (details->>'run_id')::bigint FROM review_items WHERE kind = 'guard' AND status = 'open'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]guardItem{}
	for rows.Next() {
		var subject string
		var it guardItem
		if err := rows.Scan(&subject, &it.project, &it.text, &it.guard, &it.source, &it.runID); err != nil {
			t.Fatal(err)
		}
		out[subject] = it
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// auditCount is how many registry changes bobr audit list shows.
func auditCount(t *testing.T, srv *catalogServer) int {
	t.Helper()
	var audit struct {
		Changes    []core.Change `json:"changes"`
		NextCursor string        `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--limit", "500", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	if audit.NextCursor != "" {
		t.Fatalf("audit list has more than one page")
	}
	return len(audit.Changes)
}

// Success criterion: the four growing demo files trip no guard.
func TestGuardsPassGrowingCatalog(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	growDemo(t, srv)
	if items := openGuards(t, srv); len(items) != 0 {
		t.Fatalf("guard items %+v, want none", items)
	}
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM review_items WHERE kind = 'guard'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d guard items (%v), want none", n, err)
	}
}

// Success criterion: demo-v5 after demo-v4 shrinks and moves demo-a/swift-3's input from 2.4 to 2400. The run is
// guarded, nothing changes, two guard items open and one catalog.guarded notice lists both problems.
func TestGuardsTripOnV5(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	v4 := growDemo(t, srv)
	changes := auditCount(t, srv)
	show := srv.MustCLI(t, "catalog", "show", "acme/swift-3", "--json")

	run := guardSync(t, srv, "demo-v5.yaml")
	if run.Status != "guarded" || run.Counts["models"] != 2 || run.Counts["offers"] != 4 {
		t.Fatalf("demo-v5: run %+v, want guarded with 2 models and 4 offers", run)
	}
	if got := auditCount(t, srv); got != changes {
		t.Errorf("registry changes %d after a guarded run, want %d", got, changes)
	}
	if got := srv.MustCLI(t, "catalog", "show", "acme/swift-3", "--json"); got != show {
		t.Errorf("catalog show changed:\n%s\nwas:\n%s", got, show)
	}
	d := srv.show(t, "acme/swift-3")
	if len(d.Offers) != 2 || d.Offers[0].Provider != "demo-a" || d.Offers[0].Price.Input != 2.4 {
		t.Fatalf("acme/swift-3 offers %+v, want demo-a at input 2.4", d.Offers)
	}
	if out := srv.MustCLI(t, "catalog", "show", "acme/swift-1"); !strings.Contains(out, "acme/swift-1") {
		t.Errorf("acme/swift-1, which demo-v5 leaves out, is gone:\n%s", out)
	}

	shrink := fmt.Sprintf("the source shrank from 4 to 2 models and from 8 to 4 offers, below 80%% of its last good run %d", v4.ID)
	price := "offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens"
	items := openGuards(t, srv)
	if len(items) != 2 {
		t.Fatalf("open guard items %+v, want two", items)
	}
	for subject, want := range map[string]guardItem{
		"demo:size":                             {text: shrink, guard: "shrink", source: "demo", runID: run.ID},
		"demo:offer:demo-a/swift-3 price.input": {text: price, guard: "price", source: "demo", runID: run.ID},
	} {
		if got, ok := items[subject]; !ok || got != want {
			t.Errorf("guard item %s = %+v, want %+v", subject, got, want)
		}
	}
	if !strings.Contains(items["demo:size"].text, "from 4 to 2 models") || !strings.Contains(items["demo:offer:demo-a/swift-3 price.input"].text, "from 2.4 to 2400") {
		t.Errorf("guard texts %+v", items)
	}

	var notices noticePage
	if out := srv.MustCLI(t, "notice", "list", "--type", "catalog.guarded", "--json"); json.Unmarshal([]byte(out), &notices) != nil {
		t.Fatalf("notice list: %s", out)
	}
	if len(notices.Notices) != 1 {
		t.Fatalf("catalog.guarded notices %+v, want one", notices.Notices)
	}
	n := notices.Notices[0]
	if n.Subject != "source:demo" || n.Project != "demo" ||
		!strings.HasPrefix(n.Text, fmt.Sprintf("Catalog source demo was guarded: run %d wrote nothing", run.ID)) ||
		!strings.Contains(n.Text, "\n- "+shrink+"\n") || !strings.Contains(n.Text, "\n- "+price+"\n") {
		t.Errorf("notice %+v", n)
	}
}

// A dry run of demo-v5 after demo-v4 runs the guards too, and writes nothing.
func TestGuardsDryRun(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	growDemo(t, srv)
	show := srv.MustCLI(t, "catalog", "show", "acme/swift-3", "--json")
	changes := auditCount(t, srv)

	if run := guardSync(t, srv, "demo-v5.yaml", "--dry-run", "--reason", "r"); run.Status != "guarded" {
		t.Fatalf("dry run of demo-v5: %+v, want guarded", run)
	}
	if got := srv.MustCLI(t, "catalog", "show", "acme/swift-3", "--json"); got != show {
		t.Errorf("a guarded dry run changed the catalog:\n%s\nwas:\n%s", got, show)
	}
	if got := auditCount(t, srv); got != changes {
		t.Errorf("registry changes %d after a guarded dry run, want %d", got, changes)
	}
	// The source's last good run is still demo-v4: the same file synced for real is guarded too.
	if run := guardSync(t, srv, "demo-v5.yaml"); run.Status != "guarded" {
		t.Fatalf("demo-v5 after a dry run: %+v, want guarded", run)
	}
}
