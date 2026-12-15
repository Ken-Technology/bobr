// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// vkCall is one gateway attempt of project at vendor, ago before now.
func vkCall(project, vendor string, now time.Time, ago time.Duration, status string, kind core.ErrorKind, code int, payer string) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: project, StartedAt: now.Add(-ago), Operation: "support.reply",
		Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1",
		Status: status, ErrorKind: kind, HTTPStatus: code, CostSource: core.CostNone, Trusted: true, Source: core.SourceGateway,
		Payer: payer}
}

func vkVendor(t *testing.T, st *store.PG, project, name string) {
	t.Helper()
	if _, _, err := st.Put(context.Background(), core.PutObject{Project: project, Kind: core.KindVendor, Name: name,
		Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
}

func TestVendorAuthFailures(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	for _, v := range []string{"fake-a", "fake-b", "fake-c", "fake-d", "fake-e"} {
		vkVendor(t, st, "demo", v)
	}
	vkVendor(t, st, "other", "fake-a")
	now := time.Now().UTC().Truncate(time.Second)
	op, tenant := core.PayerOperator, core.PayerTenant
	fail := func(project, vendor string, ago time.Duration, code int, payer string) core.CallRow {
		return vkCall(project, vendor, now, ago, "error", core.ErrAuth, code, payer)
	}
	ok := func(vendor string, ago time.Duration, payer string) core.CallRow {
		return vkCall("demo", vendor, now, ago, "ok", "", 200, payer)
	}
	rows := []core.CallRow{
		// fake-a: an earlier failure an ok call cleared, then three refusals and a rate limit, which does not count.
		fail("demo", "fake-a", 7*time.Hour, 401, op), ok("fake-a", 6*time.Hour, op),
		fail("demo", "fake-a", 5*time.Hour, 401, op), fail("demo", "fake-a", 3*time.Hour, 401, op),
		vkCall("demo", "fake-a", now, 150*time.Minute, "error", core.ErrRateLimit, 429, op),
		fail("demo", "fake-a", 2*time.Hour, 403, op),
		// fake-b: an ok call after the failure clears it.
		fail("demo", "fake-b", 4*time.Hour, 401, op), ok("fake-b", time.Hour, op),
		// fake-c: only a tenant's key is refused, and a tenant's ok call clears nothing of bobr's.
		fail("demo", "fake-c", 2*time.Hour, 401, tenant),
		// fake-d: the failure is older than since.
		fail("demo", "fake-d", 30*time.Hour, 401, op),
		// fake-e: one failure before since, one after: only the second counts.
		fail("demo", "fake-e", 26*time.Hour, 401, op), fail("demo", "fake-e", time.Hour, 0, op),
		// Another project's failures are its own.
		fail("other", "fake-a", time.Hour, 401, op),
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.VendorAuthFailures(ctx, "demo", now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []core.VendorAuthFailure{
		{Vendor: "fake-a", First: now.Add(-5 * time.Hour), Last: now.Add(-2 * time.Hour), Calls: 3, HTTPStatus: 403},
		{Vendor: "fake-e", First: now.Add(-time.Hour), Last: now.Add(-time.Hour), Calls: 1, HTTPStatus: 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	for i, w := range want {
		g := got[i]
		if g.Vendor != w.Vendor || !g.First.Equal(w.First) || !g.Last.Equal(w.Last) || g.Calls != w.Calls || g.HTTPStatus != w.HTTPStatus {
			t.Errorf("row %d: got %+v, want %+v", i, g, w)
		}
	}

	// A deleted vendor is left out.
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-e", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.VendorAuthFailures(ctx, "demo", now.Add(-24*time.Hour)); err != nil || len(got) != 1 || got[0].Vendor != "fake-a" {
		t.Fatalf("after deleting fake-e: %+v %v", got, err)
	}
	if got, err := st.VendorAuthFailures(ctx, "nobody", now.Add(-24*time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("unknown project: %+v %v", got, err)
	}
}

// The read scans calls only through calls_project_vendor_time: with sequential scans off, every index it reads
// calls through is that one, and it reads calls at least once.
func TestVendorAuthFailuresReadsOneVendorAtATime(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := tx.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+store.VendorAuthFailuresSQL, "demo", time.Now(), string(core.ErrAuth),
		core.PayerOperator, core.SourceGateway).Scan(&out); err != nil {
		t.Fatal(err)
	}
	var plan []struct{ Plan map[string]any }
	if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan) != 1 {
		t.Fatalf("plan %s: %v", out, err)
	}
	uses := 0
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if n["Relation Name"] == "calls" && n["Node Type"] == "Seq Scan" {
			t.Errorf("a sequential scan of calls:\n%s", out)
		}
		if idx, _ := n["Index Name"].(string); strings.HasPrefix(idx, "calls") {
			if idx != "calls_project_vendor_time" {
				t.Errorf("reads calls through %s, want calls_project_vendor_time:\n%s", idx, out)
			}
			uses++
		}
		children, _ := n["Plans"].([]any)
		for _, c := range children {
			if m, ok := c.(map[string]any); ok {
				walk(m)
			}
		}
	}
	walk(plan[0].Plan)
	if uses == 0 {
		t.Errorf("the plan reads no calls through an index:\n%s", out)
	}
}

// vkOKCalls writes n ok gateway calls of demo at vendor paid by the operator, one a minute back from end.
func vkOKCalls(t *testing.T, st *store.PG, vendor string, end time.Time, n int) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp,
		variant, type, model, vendor, vendor_model, status, cost_source, trusted, source, payer)
		SELECT gen_random_uuid(), gen_random_uuid(), 1, 'demo', $2::timestamptz - i * interval '1 minute', 'support.reply', 'support',
			'default', $3, 'small-1', $1, 'small-1', 'ok', $4, true, $5, $6
		FROM generate_series(1, $7::int) i`, vendor, end, string(core.TypeChat), string(core.CostNone), core.SourceGateway,
		core.PayerOperator, n); err != nil {
		t.Fatal(err)
	}
}

// The read costs the refusals since each vendor's last ok call, not the vendor's calls: on a ledger where a healthy
// vendor has thousands of ok calls in the window, the plan Postgres picks (sequential scans allowed) reads a few
// rows of calls, all through calls_project_vendor_time.
func TestVendorAuthFailuresSkipsAHealthyVendorsCalls(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	vkVendor(t, st, "demo", "fake-a")
	vkVendor(t, st, "demo", "fake-b")
	now := time.Now().UTC().Truncate(time.Second)
	vkOKCalls(t, st, "fake-a", now, 2000)                   // healthy
	vkOKCalls(t, st, "fake-b", now.Add(-5*time.Hour), 2000) // worked until 5 hours ago, then refused
	var fails []core.CallRow
	for i := range 5 {
		fails = append(fails, vkCall("demo", "fake-b", now, time.Duration(4-i)*time.Hour, "error", core.ErrAuth, 401, core.PayerOperator))
	}
	if _, err := st.InsertCalls(ctx, fails); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, "ANALYZE calls"); err != nil {
		t.Fatal(err)
	}
	since := now.Add(-7 * 24 * time.Hour)
	if got, err := st.VendorAuthFailures(ctx, "demo", since); err != nil || len(got) != 1 || got[0].Vendor != "fake-b" || got[0].Calls != 5 {
		t.Fatalf("failures: %+v %v", got, err)
	}

	var out string
	if err := st.Pool().QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+store.VendorAuthFailuresSQL, "demo", since, string(core.ErrAuth),
		core.PayerOperator, core.SourceGateway).Scan(&out); err != nil {
		t.Fatal(err)
	}
	var plan []struct{ Plan map[string]any }
	if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan) != 1 {
		t.Fatalf("plan %s: %v", out, err)
	}
	read := 0.0
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if n["Relation Name"] == "calls" {
			if n["Node Type"] == "Seq Scan" {
				t.Errorf("a sequential scan of calls:\n%s", out)
			}
			num := func(k string) float64 { f, _ := n[k].(float64); return f }
			read += (num("Actual Rows") + num("Rows Removed by Filter") + num("Rows Removed by Index Recheck")) * num("Actual Loops")
		}
		if idx, _ := n["Index Name"].(string); strings.HasPrefix(idx, "calls") && idx != "calls_project_vendor_time" {
			t.Errorf("reads calls through %s, want calls_project_vendor_time:\n%s", idx, out)
		}
		children, _ := n["Plans"].([]any)
		for _, c := range children {
			if m, ok := c.(map[string]any); ok {
				walk(m)
			}
		}
	}
	walk(plan[0].Plan)
	// fake-a: its last ok call. fake-b: the 5 refusals, twice (on the way back to its last ok call, then counted),
	// and that ok call.
	if read > 20 {
		t.Errorf("the read went through %.0f rows of calls, want at most 20 of the 4005:\n%s", read, out)
	}
}
