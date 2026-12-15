// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// billsImportAnswer is the answer of PUT /admin/v1/bills.
type billsImportAnswer struct {
	Imported int          `json:"imported"`
	Change   *core.Change `json:"change"`
}

// billsPut sends PUT /admin/v1/bills with a CSV file and returns the response and body.
func billsPut(t *testing.T, srv *servertest.Server, query, csv string, header ...string) (*http.Response, []byte) {
	t.Helper()
	body, err := json.Marshal(core.BillsImport{CSV: csv})
	if err != nil {
		t.Fatal(err)
	}
	return srv.Do(t, "PUT", "/admin/v1/bills"+query, string(body), append([]string{core.HeaderReason, "test"}, header...)...)
}

// billsStoredCount counts the demo project's stored bills.
func billsStoredCount(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM vendor_bills WHERE project = 'demo'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// billsCSV writes content to bills.csv in a temp folder and returns its path.
func billsCSV(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bills.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestBillsImportAndReconcile is acceptance step 15 in small: bills for one vendor that match the ledger and
// for one that has no calls, imported with the CLI, then reconciled and listed in the change log.
func TestBillsImportAndReconcile(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	// A run that crosses UTC midnight puts the calls on two days: the day checks then skip.
	startDay := time.Now().UTC().Format(time.DateOnly)
	for range 2 {
		if code := spendCall(t, srv, "support.reply"); code != http.StatusOK {
			t.Fatalf("call: status %d", code)
		}
	}
	srv.Settle(t)
	today := time.Now().UTC().Format(time.DateOnly)
	if startDay != today {
		t.Skipf("the calls started on %s and ended on %s (UTC): they fall on two days", startDay, today)
	}
	var cost float64
	for _, r := range spendGet(t, srv, "?by=vendor&since="+today+"T00:00:00Z") {
		if r.Key == "fake-a" {
			cost = r.CostUSD
		}
	}
	if cost <= 0 {
		t.Fatalf("fake-a's cost today is %v", cost)
	}
	path := billsCSV(t, fmt.Sprintf("vendor,day,amount_usd\nfake-a,%s,%s\nfake-b,%s,1\n", today, strconv.FormatFloat(cost, 'f', -1, 64), today))
	if out := srv.MustCLI(t, "bills", "import", path, "--reason", "test"); !strings.Contains(out, "imported 2 bills (change ") {
		t.Fatalf("bills import: %q", out)
	}

	var rec struct {
		Rows      []core.BillReconcileRow `json:"rows"`
		Tolerance float64                 `json:"tolerance"`
	}
	out := srv.MustCLI(t, "bills", "reconcile", "--since", today, "--json")
	if err := json.Unmarshal([]byte(out), &rec); err != nil || len(rec.Rows) != 2 || rec.Tolerance != 0.05 {
		t.Fatalf("bills reconcile --json: %v\n%s", err, out)
	}
	a, b := rec.Rows[0], rec.Rows[1]
	if a.Vendor != "fake-a" || a.Day != today || a.BilledUSD == nil || math.Abs(a.LedgerUSD-cost) > 1e-12 ||
		math.Abs(a.LedgerTrustedUSD-cost) > 1e-12 || a.Diff != 0 || a.DiffPct != 0 || a.Flag {
		t.Errorf("fake-a: %+v", a)
	}
	if b.Vendor != "fake-b" || b.Day != today || b.BilledUSD == nil || *b.BilledUSD != 1 || b.LedgerUSD != 0 || b.DiffPct != 1 || !b.Flag {
		t.Errorf("fake-b: %+v", b)
	}
	// The table says the same.
	if out := srv.MustCLI(t, "bills", "reconcile", "--since", today); !strings.Contains(out, "LEDGER (TRUSTED)") ||
		!strings.Contains(out, "1 of 2 days differ by more than 5%") {
		t.Errorf("bills reconcile:\n%s", out)
	}

	var list struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "bills", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Changes) != 1 || list.Changes[0].Kind != core.KindBills || list.Changes[0].Name != "import" || list.Changes[0].Reason != "test" {
		t.Fatalf("audit list --kind bills: %+v", list.Changes)
	}

	// The same file again changes nothing.
	if out := srv.MustCLI(t, "bills", "import", path, "--reason", "test"); strings.TrimSpace(out) != "no changes" {
		t.Fatalf("bills import again: %q", out)
	}
}

// TestBillsRoles: a change key, which agents hold, and a read key may reconcile but not import.
func TestBillsRoles(t *testing.T) {
	srv := servertest.Start(t)
	for _, role := range []core.Role4Key{core.RoleChange, core.RoleRead} {
		var created struct {
			Key string `json:"key"`
		}
		out := srv.MustCLI(t, "key", "create", "bills-"+string(role), "--role", string(role), "--json")
		if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
			t.Fatalf("key create %s: %v: %s", role, err, out)
		}
		resp, body := billsPut(t, srv, "", "vendor,day,amount_usd\nfake-a,2026-11-01,1\n", "Authorization", "Bearer "+created.Key)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
		if n := billsStoredCount(t, srv); n != 0 {
			t.Fatalf("a %s key stored %d bills", role, n)
		}
		resp, body = srv.Do(t, "GET", "/admin/v1/bills/reconcile", "", "Authorization", "Bearer "+created.Key)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"rows":[]`) {
			t.Fatalf("a %s key reconciles: %d %s", role, resp.StatusCode, body)
		}

		// The CLI exits 5 on the refusal.
		admin := srv.Env["BOBR_KEY"]
		srv.Env["BOBR_KEY"] = created.Key
		_, _, code := srv.CLI(t, "bills", "import", billsCSV(t, "vendor,day,amount_usd\nfake-a,2026-11-01,1\n"), "--reason", "test", "--json")
		srv.Env["BOBR_KEY"] = admin
		if code != 5 {
			t.Fatalf("bobr bills import with a %s key: exit %d, want 5", role, code)
		}
	}
}

// TestBillsDryRunAndRevert: a dry run answers the change with id 0 and stores nothing, and a bills change
// cannot be reverted.
func TestBillsDryRunAndRevert(t *testing.T) {
	srv := servertest.Start(t)
	file := "vendor,day,amount_usd\nfake-a,2026-11-01,1.5\nfake-a,2026-11-02,2\n"

	resp, body := billsPut(t, srv, "?dry_run=true", file)
	var ans billsImportAnswer
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK || ans.Imported != 2 || ans.Change == nil ||
		ans.Change.ID != 0 || ans.Change.Kind != core.KindBills {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	if n := billsStoredCount(t, srv); n != 0 {
		t.Fatalf("a dry run stored %d bills", n)
	}
	if out := srv.MustCLI(t, "bills", "import", billsCSV(t, file), "--reason", "test", "--dry-run"); out != "would import 2 bills\ndry run: nothing was written\n" {
		t.Fatalf("bills import --dry-run: %q", out)
	}

	resp, body = billsPut(t, srv, "", file)
	ans = billsImportAnswer{}
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK || ans.Imported != 2 || ans.Change == nil || ans.Change.ID == 0 {
		t.Fatalf("import: %d %s", resp.StatusCode, body)
	}
	if n := billsStoredCount(t, srv); n != 2 {
		t.Fatalf("stored %d bills, want 2", n)
	}
	// The same file again: {"imported": 0} and no change.
	resp, body = billsPut(t, srv, "", file)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"imported":0}` {
		t.Fatalf("the same import again: %d %s", resp.StatusCode, body)
	}

	out, errOut, code := srv.CLI(t, "audit", "revert", strconv.FormatInt(ans.Change.ID, 10), "--reason", "r")
	if code == 0 || !strings.Contains(out+errOut, "cannot be reverted") {
		t.Fatalf("audit revert of a bills change: exit %d\nstdout %s\nstderr %s", code, out, errOut)
	}
}

// TestBillsBadRequests: a bad body or query is 400 invalid with the parser's or the store's message.
func TestBillsBadRequests(t *testing.T) {
	srv := servertest.Start(t)

	resp, body := srv.Do(t, "PUT", "/admin/v1/bills", `{"csv":"vendor,day,amount_usd\nfake-a,2026-11-01,1\n","extra":1}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "PUT", "/admin/v1/bills", `{"csv":"vendor,day,amount_usd\nfake-a,2026-11-01,1\n"}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	for _, c := range []struct{ csv, msg string }{
		{"vendor,day\nfake-a,2026-11-01\n", "the first line must be vendor,day,amount_usd"},
		{"vendor,day,amount_usd\nfake-a,2026-11-01,$1\n", `line 2: amount_usd "$1" is not a number`},
		{"vendor,day,amount_usd\n\nfake-a,2026-11-01,1,2\n", "line 3: a row has 3 fields, vendor,day,amount_usd, not 4"},
		{"vendor,day,amount_usd\n", "the file has no bills"},
		{"vendor,day,amount_usd\nfake-a,2026-11-01,1\nfake-a,11/02/2026,1\n", `bill 2: day must be YYYY-MM-DD, not "11/02/2026"`},
		{"vendor,day,amount_usd\nfake-a,2026-11-01,-1\n", "bill 1: amount_usd must be 0 or more, and less than 1000000000000"},
	} {
		resp, body := billsPut(t, srv, "", c.csv)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}

	for q, msg := range map[string]string{
		"?since=11/01/2026":                  "since must be YYYY-MM-DD",
		"?until=tomorrow":                    "until must be YYYY-MM-DD",
		"?tolerance=lots":                    "tolerance must be a number from 0 to 1",
		"?tolerance=2":                       "tolerance must be from 0 to 1, not 2",
		"?since=2026-11-02&until=2026-11-01": "until must be after since",
		"?since=2025-01-01&until=2026-11-01": "a reconcile covers at most 366 days",
		"?vendor=Fake%20A&since=2026-11-01":  `vendor name "Fake A" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`,
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/bills/reconcile"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", msg)
	}
	if n := billsStoredCount(t, srv); n != 0 {
		t.Fatalf("bad requests stored %d bills", n)
	}
}

// TestBillsImportLog: the import's log line says what happened (a dry run, a write, or nothing to change) and
// names at most 20 vendors next to how many there are.
func TestBillsImportLog(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv := servertest.Start(t)
	var file strings.Builder
	file.WriteString("vendor,day,amount_usd\n")
	for i := range 21 {
		fmt.Fprintf(&file, "fake-%02d,2026-11-01,1\n", i)
	}
	for _, query := range []string{"?dry_run=true", "", ""} {
		if resp, body := billsPut(t, srv, query, file.String()); resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT /admin/v1/bills%s: %d %s", query, resp.StatusCode, body)
		}
	}

	type line struct {
		Msg         string   `json:"msg"`
		VendorCount int      `json:"vendor_count"`
		Vendors     []string `json:"vendors"`
		Written     int      `json:"written"`
		DryRun      bool     `json:"dry_run"`
	}
	var lines []line
	for text := range strings.Lines(log.String()) {
		var l line
		if err := json.Unmarshal([]byte(text), &l); err == nil && strings.HasPrefix(l.Msg, "bills import") {
			lines = append(lines, l)
		}
	}
	want := []struct {
		msg     string
		written int
		dryRun  bool
	}{{"bills import dry run", 21, true}, {"bills imported", 21, false}, {"bills import changed nothing", 0, false}}
	if len(lines) != len(want) {
		t.Fatalf("bills import log lines: %+v, want %d", lines, len(want))
	}
	for i, w := range want {
		l := lines[i]
		if l.Msg != w.msg || l.Written != w.written || l.DryRun != w.dryRun || l.VendorCount != 21 || len(l.Vendors) != 20 ||
			l.Vendors[0] != "fake-00" || l.Vendors[19] != "fake-19" {
			t.Errorf("log line %d: %+v, want %q, written %d, dry_run %v, vendor_count 21 and the first 20 vendors", i+1, l, w.msg, w.written, w.dryRun)
		}
	}
}

// TestBillsReconcileDefaults: with no query, a reconcile covers the 31 days up to today (UTC): a bill 30 days
// ago is in, one 31 days ago is not.
func TestBillsReconcileDefaults(t *testing.T) {
	srv := servertest.Start(t)
	now := time.Now().UTC()
	day := func(back int) string { return now.AddDate(0, 0, -back).Format(time.DateOnly) }
	file := fmt.Sprintf("vendor,day,amount_usd\nfake-a,%s,1\nfake-a,%s,2\n", day(30), day(31))
	if resp, body := billsPut(t, srv, "", file); resp.StatusCode != http.StatusOK {
		t.Fatalf("import: %d %s", resp.StatusCode, body)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/bills/reconcile", "")
	if today := time.Now().UTC().Format(time.DateOnly); today != now.Format(time.DateOnly) {
		t.Skipf("the test started on %s and ended on %s (UTC)", now.Format(time.DateOnly), today)
	}
	var rec struct {
		Rows      []core.BillReconcileRow `json:"rows"`
		Tolerance float64                 `json:"tolerance"`
	}
	if err := json.Unmarshal(body, &rec); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("reconcile: %v: %d %s", err, resp.StatusCode, body)
	}
	if len(rec.Rows) != 1 || rec.Rows[0].Day != day(30) || rec.Rows[0].BilledUSD == nil || *rec.Rows[0].BilledUSD != 1 || rec.Tolerance != 0.05 {
		t.Fatalf("reconcile with no query: %s, want only the bill of %s and tolerance 0.05", body, day(30))
	}
}
