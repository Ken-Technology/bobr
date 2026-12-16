// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// explainStart starts a server with the slice and makes n calls of support.reply, settled. The calls and
// what the test reads after them must fall in one month, so it first waits out a month that ends within
// two minutes.
func explainStart(t *testing.T, n int) *servertest.Server {
	t.Helper()
	now := time.Now().UTC()
	if next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC); next.Sub(now) < 2*time.Minute {
		time.Sleep(next.Sub(now) + time.Second)
	}
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for range n {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	srv.Settle(t)
	return srv
}

// explainRows are the project's trusted rows, oldest first, as the preview orders them.
func explainRows(t *testing.T, srv *servertest.Server) []core.CallRow {
	t.Helper()
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	rows = slices.DeleteFunc(rows, func(r core.CallRow) bool { return !r.Trusted })
	slices.SortFunc(rows, func(a, b core.CallRow) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.ID, b.ID))
	})
	return rows
}

// explainOf runs bobr budget explain name --json.
func explainOf(t *testing.T, srv *servertest.Server, name string) core.BudgetExplain {
	t.Helper()
	var e core.BudgetExplain
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "budget", "explain", name, "--json")), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// explainCounted waits up to 10 seconds for the recount job to count budget name, and answers its explain.
func explainCounted(t *testing.T, srv *servertest.Server, name string, want float64) core.BudgetExplain {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		e := explainOf(t, srv, name)
		if math.Abs(e.Counter-want) < 1e-9 && math.Abs(e.Ledger-want) < 1e-9 {
			return e
		}
		if time.Now().After(deadline) {
			t.Fatalf("explain %s: counter %g, ledger %g; want both %g within 10 seconds", name, e.Counter, e.Ledger, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestExplainAgreesWithLedger(t *testing.T) {
	srv := explainStart(t, 2)
	want := 0.0
	for _, r := range explainRows(t, srv) {
		if r.Vendor == "fake-a" {
			want += r.CostUSD
		}
	}
	if !(want > 0) {
		t.Fatalf("the two calls cost %g", want)
	}
	srv.MustCLI(t, "set", "budget", "b1", "--spec", `{"match":{"vendor":["fake-a"]},"limit":5}`, "--reason", "test")

	e := explainCounted(t, srv, "b1", want)
	month := time.Now().UTC().Format("January 2006")
	if e.Name != "b1" || e.Drift != 0 || e.Sentence != "dollars of calls through bobr sent to vendor fake-a, month of "+month+", UTC" {
		t.Errorf("explain %+v", e)
	}
	if wantStart := time.Date(time.Now().UTC().Year(), time.Now().UTC().Month(), 1, 0, 0, 0, 0, time.UTC); !e.WindowStart.Equal(wantStart) {
		t.Errorf("window start %v, want %v", e.WindowStart, wantStart)
	}
	var got float64
	if err := srv.Store.Pool().QueryRow(context.Background(), e.SQL).Scan(&got); err != nil || math.Abs(got-want) > 1e-9 {
		t.Errorf("the printed SQL gives %g %v, want %g\n%s", got, err, want, e.SQL)
	}

	// The human form: the sentence, the numbers, the SQL.
	out := srv.MustCLI(t, "budget", "explain", "b1")
	if !strings.Contains(out, e.Sentence) || !strings.Contains(out, "drift 0") || !strings.Contains(out, "FROM calls") {
		t.Errorf("bobr budget explain b1:\n%s", out)
	}

	// A change key, which agents hold, can explain.
	agent := tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
	tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/budgets/b1/explain", "", rolesAs(agent)...)

	// An unknown budget.
	stdout, _, code := srv.CLI(t, "budget", "explain", "nope", "--json")
	if code != 5 || !strings.Contains(stdout, `"not_found"`) || !strings.Contains(stdout, "budget nope does not exist") {
		t.Errorf("explain of an unknown budget: exit %d, %s; want 5 and not_found", code, stdout)
	}
}

func TestPreviewOverTheLedger(t *testing.T) {
	srv := explainStart(t, 4)
	rows := explainRows(t, srv)
	if len(rows) != 4 {
		t.Fatalf("%d rows, want 4", len(rows))
	}
	const spec = `{"match":{"operation":["support.reply"]},"metric":"calls","limit":3}`
	out := srv.MustCLI(t, "budget", "preview", "--spec", spec, "--json")
	var p core.BudgetPreview
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Windows) != 2 || len(p.Windows[0].Buckets) != 1 {
		t.Fatalf("preview %s, want two windows, the current one with one bucket", out)
	}
	b := p.Windows[0].Buckets[0]
	if b.Spent != 4 || b.Limit != 3 || b.CallsAfterLimit != 1 || b.ExhaustedAt == nil || !b.ExhaustedAt.Equal(rows[2].StartedAt) {
		t.Errorf("current bucket %+v, want spent 4, exhausted at the third row (%v), 1 call after", b, rows[2].StartedAt)
	}
	var days []string
	for _, r := range rows {
		if d := r.StartedAt.UTC().Format("2006-01-02"); !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	if len(b.Days) != len(days) || b.Days[len(b.Days)-1].Spent != 4 || b.Days[0].Day != days[0] {
		t.Errorf("days %+v, want one per date of %v, the last at 4", b.Days, days)
	}
	var raw struct {
		Windows []map[string]json.RawMessage `json:"windows"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil || len(raw.Windows) != 2 || string(raw.Windows[1]["buckets"]) != "[]" {
		t.Errorf("the previous window's buckets: %s, want []", out)
	}

	// The human form names the bucket's numbers.
	if human := srv.MustCLI(t, "budget", "preview", "--spec", spec); !strings.Contains(human, "spent 4 of 3") || !strings.Contains(human, "calls after the limit 1") {
		t.Errorf("bobr budget preview:\n%s", human)
	}

	// A spec that fails validation.
	stdout, _, code := srv.CLI(t, "budget", "preview", "--spec", `{"limit":0}`, "--json")
	if code != 5 || !strings.Contains(stdout, `"invalid"`) || !strings.Contains(stdout, "limit") {
		t.Errorf("preview of an invalid spec: exit %d, %s; want 5 and invalid", code, stdout)
	}
	// Anything but a JSON object is refused before it is sent.
	if _, _, code := srv.CLI(t, "budget", "preview", "--spec", `[1]`, "--json"); code == 0 {
		t.Error("preview of a JSON array exited 0")
	}

	// A change key, which agents hold, can preview.
	agent := tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
	tbStatus(t, srv, http.StatusOK, "POST", "/admin/v1/budget-preview", spec, rolesAs(agent)...)
}

func TestRecountRoute(t *testing.T) {
	ctx := context.Background()
	srv := explainStart(t, 2)
	srv.MustCLI(t, "set", "budget", "b1", "--spec", `{"match":{"vendor":["fake-a"]},"limit":5}`, "--reason", "test")
	want := 0.0
	for _, r := range explainRows(t, srv) {
		want += r.CostUSD
	}
	explainCounted(t, srv, "b1", want)
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	hash := snap.Budgets["b1"].CountHash()

	if _, err := srv.Store.Pool().Exec(ctx, `UPDATE budget_spend SET spent = 999 WHERE project = 'demo' AND budget = 'b1'`); err != nil {
		t.Fatal(err)
	}
	if e := explainOf(t, srv, "b1"); e.Drift == 0 {
		t.Fatalf("explain after the corruption: %+v, want drift", e)
	}
	out := srv.MustCLI(t, "budget", "recount", "b1", "--reason", "after a restore")
	if !strings.Contains(out, "b1") || !strings.Contains(out, hash) {
		t.Errorf("bobr budget recount b1: %q, want the name and def hash %s", out, hash)
	}
	if e := explainOf(t, srv, "b1"); e.Drift != 0 || math.Abs(e.Counter-want) > 1e-9 {
		t.Errorf("explain after the recount: %+v, want drift 0", e)
	}

	body := tbStatus(t, srv, http.StatusOK, "POST", "/admin/v1/budgets/b1/recount", "", core.HeaderReason, "again")
	if got := decode(t, body); got["name"] != "b1" || got["def_hash"] != hash {
		t.Errorf("recount answer %s", body)
	}
	// A recount needs no note.
	body = tbStatus(t, srv, http.StatusOK, "POST", "/admin/v1/budgets/b1/recount", "")
	if got := decode(t, body); got["name"] != "b1" || got["def_hash"] != hash {
		t.Errorf("recount with no note: answer %s", body)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/budgets/b1/recount", "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	resp, body = srv.Do(t, "POST", "/admin/v1/budgets/b1/recount?dry_run=true", "", core.HeaderReason, "try")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a recount has no dry run")
	resp, body = srv.Do(t, "POST", "/admin/v1/budgets/nope/recount", "", core.HeaderReason, "try")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "budget nope does not exist")
	agent := tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
	resp, body = srv.Do(t, "POST", "/admin/v1/budgets/b1/recount", "", rolesAs(agent, core.HeaderReason, "try")...)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"forbidden"`) {
		t.Errorf("recount with a change key: %d %s, want 403 forbidden", resp.StatusCode, body)
	}

	// A recount changes no config: the budget's only change row is its set.
	var changes struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "budget", "--json")), &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes.Changes) != 1 || changes.Changes[0].Name != "b1" {
		t.Errorf("budget changes %+v, want only the set", changes.Changes)
	}
}
