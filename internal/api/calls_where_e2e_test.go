// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// whereLedger makes two calls on support.reply: the first fails on fake-a (a scripted 429) and falls back to
// fake-b, the second is answered by fake-a. The ledger then holds an error row on fake-a and ok rows on both.
// It returns the server and the id of the error row on fake-a.
func whereLedger(t *testing.T) (*servertest.Server, string) {
	t.Helper()
	srv, fakeA, _ := routeTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Status: 429})
	for range 2 {
		if resp, body := routeChat(t, srv); resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	all := whereCalls(t, srv, "")
	var errorRows []string
	vendors := map[string]bool{}
	for _, r := range all {
		if r.Vendor == "fake-a" && r.Status == "error" {
			errorRows = append(errorRows, r.ID)
		}
		if r.Status == "ok" {
			vendors[r.Vendor] = true
		}
	}
	if len(all) != 3 || len(errorRows) != 1 || !vendors["fake-a"] || !vendors["fake-b"] {
		t.Fatalf("the ledger holds %+v; want one error row on fake-a and ok rows on fake-a and fake-b", all)
	}
	return srv, errorRows[0]
}

// whereCalls answers GET /admin/v1/calls?<query>, which must be 200, and returns its rows.
func whereCalls(t *testing.T, srv *servertest.Server, query string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/calls?%s: %d %s", query, resp.StatusCode, body)
	}
	var out struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Calls
}

func whereRowIDs(rows []core.CallRow) []string {
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

// TestListCallsQ: q on the call list keeps the rows its filter grammar keeps, ANDed with the other parameters;
// an unknown key is 400 invalid listing the keys.
func TestListCallsQ(t *testing.T) {
	srv, errorRow := whereLedger(t)

	if got := whereRowIDs(whereCalls(t, srv, "q=vendor:fake-a%20-status:ok")); !slices.Equal(got, []string{errorRow}) {
		t.Errorf("q=vendor:fake-a -status:ok: rows %v, want only the error row on fake-a %s", got, errorRow)
	}
	if got := whereCalls(t, srv, "q=vendor:fake-a%20-status:ok&operation=other"); len(got) != 0 {
		t.Errorf("q with operation=other: rows %+v, want none", got)
	}
	if got := whereRowIDs(whereCalls(t, srv, "q=status:error&vendor=fake-a&operation=support.reply")); !slices.Equal(got, []string{errorRow}) {
		t.Errorf("q=status:error with vendor=fake-a: rows %v, want %s", got, errorRow)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/calls?q=nope:1", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, "unknown key nope") || !strings.Contains(msg, "operation") {
		t.Errorf("q=nope:1: message %q, want unknown key nope and the keys, operation among them", msg)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?q="+url.QueryEscape("vendor:"+strings.Repeat("a", 2048)), "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "q must be at most 2048 bytes")
}

// TestCallsListWhereCLI is acceptance step 18 on this ledger: calls list --where with --since 1h prints exactly the
// error rows on fake-a; a --since that is neither a time nor a duration is a usage error and sends nothing.
func TestCallsListWhereCLI(t *testing.T) {
	srv, errorRow := whereLedger(t)

	out := srv.MustCLI(t, "calls", "list", "--where", "vendor:fake-a status:error", "--since", "1h", "--json")
	var ans struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(out), &ans); err != nil {
		t.Fatalf("calls list --json: %v: %s", err, out)
	}
	if got := whereRowIDs(ans.Calls); !slices.Equal(got, []string{errorRow}) {
		t.Errorf("calls list --where 'vendor:fake-a status:error' --since 1h: rows %v, want %s", got, errorRow)
	}
	// A duration until is sent as a time: 1h before now is before every row.
	if out := srv.MustCLI(t, "calls", "list", "--until", "1h", "--json"); !strings.Contains(out, `"calls": []`) {
		t.Errorf("calls list --until 1h: %s, want no rows", out)
	}

	// With bobr unreachable, exit 2 (not 4) shows nothing was sent.
	srv.Env["BOBR_URL"] = "http://127.0.0.1:9"
	defer func() { srv.Env["BOBR_URL"] = srv.URL }()
	stdout, stderr, code := srv.CLI(t, "calls", "list", "--since", "soon")
	if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, "--since takes an RFC 3339 time or a duration like 1h or 7d") {
		t.Errorf("calls list --since soon: exit %d\nstdout: %s\nstderr: %s\nwant exit 2 and the --since rule", code, stdout, stderr)
	}
}
