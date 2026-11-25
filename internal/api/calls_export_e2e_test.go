// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// exportRow is one ok row of project demo on support.reply, at, through vendor, costing cost.
func exportRow(at time.Time, vendor string, cost float64) core.CallRow {
	id := core.NewID()
	src := core.CostPriceTable
	if cost == 0 {
		src = core.CostNone
	}
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: "ok",
		Usage: core.Usage{InputTokens: 10, OutputTokens: 4}, CostUSD: cost, CostSource: src, CacheStatus: core.CacheOff,
		Trusted: true, Source: core.SourceGateway}
}

func exportInsert(t *testing.T, srv *servertest.Server, rows []core.CallRow) {
	t.Helper()
	if n, err := srv.Store.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert %d rows: stored %d, %v", len(rows), n, err)
	}
}

// exportLines reads the NDJSON calls export printed: each line one core.CallRow, as bobr ledger import reads it
// (unknown fields refused), with an external_id.
func exportLines(t *testing.T, stdout string) []core.CallRow {
	t.Helper()
	if stdout == "" {
		return nil
	}
	if !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("the export does not end in a line end: %q", stdout[max(0, len(stdout)-80):])
	}
	var rows []core.CallRow
	for i, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		var r core.CallRow
		if err := dec.Decode(&r); err != nil {
			t.Fatalf("line %d: %v: %s", i+1, err, line)
		}
		if r.ExternalID == "" {
			t.Fatalf("line %d has no external_id: %s", i+1, line)
		}
		rows = append(rows, r)
	}
	return rows
}

// TestCallsExport: 1,200 rows, three pages of 500, come out as 1,200 lines, each row once; a row with no
// external_id gets bobr:<id>, one with its own keeps it.
func TestCallsExport(t *testing.T) {
	srv := servertest.Start(t)
	base := time.Now().UTC().Add(-50 * time.Minute)
	var rows []core.CallRow
	wantExt := map[string]string{} // id -> the external_id its line must carry
	for i := range 1200 {
		r := exportRow(base.Add(time.Duration(i/2)*time.Second), "fake-a", float64(i+1)/1e9) // pairs share a time
		wantExt[r.ID] = "bobr:" + r.ID
		if i%10 == 0 {
			r.ExternalID = fmt.Sprintf("billing-export-%d", i)
			wantExt[r.ID] = r.ExternalID
		}
		rows = append(rows, r)
	}
	exportInsert(t, srv, rows)

	stdout, stderr, code := srv.CLI(t, "calls", "export")
	if code != cli.ExitOK || stderr != "exported 1200 rows\n" {
		t.Fatalf("calls export: exit %d, stderr %q", code, stderr)
	}
	got := exportLines(t, stdout)
	if len(got) != 1200 {
		t.Fatalf("calls export wrote %d lines, want 1200", len(got))
	}
	seen := map[string]bool{}
	for _, r := range got {
		want, ok := wantExt[r.ID]
		if !ok || seen[r.ID] {
			t.Fatalf("row %s: stored %v, seen before %v", r.ID, ok, seen[r.ID])
		}
		seen[r.ID] = true
		if r.ExternalID != want {
			t.Errorf("row %s: external_id %q, want %q", r.ID, r.ExternalID, want)
		}
	}
}

// TestCallsExportWhere: --where and --since (or --until) as durations write only the rows they keep.
func TestCallsExportWhere(t *testing.T) {
	srv := servertest.Start(t)
	now := time.Now().UTC()
	var rows []core.CallRow
	recentB, oldB := map[string]bool{}, map[string]bool{}
	for i := range 60 {
		switch {
		case i < 30:
			rows = append(rows, exportRow(now.Add(-time.Duration(i+1)*time.Minute/2), "fake-a", 0.001))
		case i < 50:
			rows = append(rows, exportRow(now.Add(-time.Duration(i+1)*time.Minute/2), "fake-b", 0.002))
			recentB[rows[i].ID] = true
		default:
			rows = append(rows, exportRow(now.Add(-3*time.Hour-time.Duration(i)*time.Minute), "fake-b", 0.003))
			oldB[rows[i].ID] = true
		}
	}
	exportInsert(t, srv, rows)

	for _, c := range []struct {
		args []string
		want map[string]bool
	}{
		{[]string{"--where", "vendor:fake-b", "--since", "1h"}, recentB},
		{[]string{"--where", "vendor:fake-b", "--until", "2h"}, oldB},
	} {
		stdout, stderr, code := srv.CLI(t, append([]string{"calls", "export"}, c.args...)...)
		if code != cli.ExitOK || stderr != fmt.Sprintf("exported %d rows\n", len(c.want)) {
			t.Fatalf("calls export %v: exit %d, stderr %q", c.args, code, stderr)
		}
		got := exportLines(t, stdout)
		var ids []string
		for _, r := range got {
			if !c.want[r.ID] {
				t.Errorf("calls export %v wrote row %s on %s at %s, which it does not keep", c.args, r.ID, r.Vendor, r.StartedAt)
			}
			ids = append(ids, r.ID)
		}
		if slices.Sort(ids); len(slices.Compact(ids)) != len(c.want) {
			t.Errorf("calls export %v wrote %d distinct rows, want %d", c.args, len(ids), len(c.want))
		}
	}
}

// exportTotals is the rows of project demo: how many, their cost summed as a decimal, and a digest of every
// row's id, time and cost.
func exportTotals(t *testing.T, srv *servertest.Server) (int64, string, string) {
	t.Helper()
	srv.Settle(t)
	var n int64
	var sum, digest string
	err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*), coalesce(sum(cost_usd), 0)::text,
		coalesce(md5(string_agg(id::text || '|' || started_at::text || '|' || cost_usd::text, ',' ORDER BY id)), '')
		FROM calls WHERE project = $1`, srv.Project).Scan(&n, &sum, &digest)
	if err != nil {
		t.Fatal(err)
	}
	return n, sum, digest
}

// TestCallsExportRoundTrip is the export half of acceptance step 26: rows exported from one bobr and imported
// into another give the same count and the same total cost to the nano-dollar, and a second import skips them all.
func TestCallsExportRoundTrip(t *testing.T) {
	src := servertest.Start(t)
	base := time.Now().UTC().Add(-20 * 24 * time.Hour)
	var rows []core.CallRow
	for i := range 1050 {
		cost := float64(1+(i*7919)%1000003) / 1e9 // nine decimals, up to about 0.001 USD
		if i%50 == 0 {
			cost = 0
		}
		r := exportRow(base.Add(time.Duration(i)*time.Minute), "fake-a", cost)
		if i%3 == 0 {
			r.Vendor, r.Status, r.ErrorKind, r.HTTPStatus = "fake-b", "error", core.ErrRateLimit, 429
		}
		if i%7 == 0 {
			r.ExternalID = fmt.Sprintf("billing-export-%d", i)
		}
		rows = append(rows, r)
	}
	exportInsert(t, src, rows)
	wantN, wantSum, wantDigest := exportTotals(t, src)
	if wantN != 1050 || wantSum == "0" {
		t.Fatalf("the source holds %d rows costing %s", wantN, wantSum)
	}

	stdout, stderr, code := src.CLI(t, "calls", "export", "--since", "30d")
	if code != cli.ExitOK || stderr != "exported 1050 rows\n" {
		t.Fatalf("calls export --since 30d: exit %d, stderr %q", code, stderr)
	}
	file := filepath.Join(t.TempDir(), "calls.ndjson")
	if err := os.WriteFile(file, []byte(stdout), 0o600); err != nil {
		t.Fatal(err)
	}

	dst := servertest.Start(t)
	type importResult struct {
		Inserted int64 `json:"inserted"`
		Skipped  int64 `json:"skipped"`
	}
	var first, second importResult
	if err := json.Unmarshal([]byte(dst.MustCLI(t, "ledger", "import", file, "--json")), &first); err != nil {
		t.Fatal(err)
	}
	if first != (importResult{Inserted: 1050}) {
		t.Fatalf("first import: %+v, want 1050 inserted", first)
	}
	if n, sum, digest := exportTotals(t, dst); n != wantN || sum != wantSum || digest != wantDigest {
		t.Fatalf("after the import: %d rows costing %s (digest %s), want %d costing %s (digest %s)", n, sum, digest, wantN, wantSum, wantDigest)
	}
	if err := json.Unmarshal([]byte(dst.MustCLI(t, "ledger", "import", file, "--json")), &second); err != nil {
		t.Fatal(err)
	}
	if second != (importResult{Skipped: 1050}) {
		t.Fatalf("second import: %+v, want 1050 skipped", second)
	}
	if n, sum, _ := exportTotals(t, dst); n != wantN || sum != wantSum {
		t.Fatalf("after the second import: %d rows costing %s, want %d costing %s", n, sum, wantN, wantSum)
	}
}

// TestCallsExportErrors: a bad flag is a usage error with nothing sent; a key without the read role exits 5
// with nothing on standard output; an error after some pages keeps the rows written and says how many.
func TestCallsExportErrors(t *testing.T) {
	srv := servertest.Start(t)
	exportInsert(t, srv, []core.CallRow{exportRow(time.Now().UTC().Add(-time.Minute), "fake-a", 0.001)})

	// With bobr unreachable, exit 2 (not 4) shows nothing was sent.
	srv.Env["BOBR_URL"] = "http://127.0.0.1:9"
	for _, args := range [][]string{{"--since", "soon"}, {"--until", "-1h"}, {"extra"}} {
		stdout, stderr, code := srv.CLI(t, append([]string{"calls", "export"}, args...)...)
		if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, "Usage: bobr calls export") {
			t.Errorf("calls export %v: exit %d\nstdout: %s\nstderr: %s\nwant exit 2 and the usage", args, code, stdout, stderr)
		}
	}
	srv.Env["BOBR_URL"] = srv.URL
	if _, stderr, _ := srv.CLI(t, "calls", "export", "--since", "soon"); !strings.Contains(stderr, "--since takes an RFC 3339 time or a duration like 1h or 7d") {
		t.Errorf("calls export --since soon: stderr %q, want the --since rule", stderr)
	}

	caller, _ := rolesNewKey(t, srv, "caller", core.RoleCall)
	srv.Env["BOBR_KEY"] = caller
	stdout, stderr, code := srv.CLI(t, "calls", "export")
	srv.Env["BOBR_KEY"] = srv.AdminKey
	if code != cli.ExitAPI || stdout != "" || !strings.HasPrefix(stderr, "error: forbidden: ") || !strings.HasSuffix(stderr, " (after 0 rows)\n") {
		t.Errorf("calls export with a call key: exit %d\nstdout: %s\nstderr: %s\nwant exit 5, nothing on stdout, and forbidden", code, stdout, stderr)
	}

	// A server that answers one page, then fails.
	row := exportRow(time.Now().UTC(), "fake-a", 0.001)
	page, _ := json.Marshal(map[string]any{"calls": []core.CallRow{row}, "next_cursor": "c1"})
	var mu sync.Mutex
	var queries []url.Values
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Query())
		mu.Unlock()
		if r.URL.Path != "/admin/v1/calls" || r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write(page)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"unavailable","message":"down for a moment"}}`))
	}))
	defer fake.Close()
	env := map[string]string{"BOBR_URL": fake.URL, "BOBR_KEY": "bobr_test_key", "HOME": t.TempDir()}
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{Args: []string{"calls", "export", "--where", "vendor:fake-a"},
		Getenv: func(k string) string { return env[k] }, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Version: "test"})
	if code != cli.ExitAPIRetry || errOut.String() != "error: unavailable: down for a moment (after 1 rows)\n" {
		t.Errorf("an error after one page: exit %d, stderr %q", code, errOut.String())
	}
	if got := exportLines(t, out.String()); len(got) != 1 || got[0].ID != row.ID || got[0].ExternalID != "bobr:"+row.ID {
		t.Errorf("an error after one page: stdout %q, want the page's row", out.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 2 || queries[0].Get("limit") != "500" || queries[0].Get("q") != "vendor:fake-a" || queries[0].Has("cursor") ||
		queries[1].Get("cursor") != "c1" || queries[1].Get("limit") != "500" || queries[1].Get("q") != "vendor:fake-a" {
		t.Errorf("the export asked %v; want limit=500 and the q on every page, then cursor c1", queries)
	}
}
