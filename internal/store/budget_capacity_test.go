// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// capRow is a saved capacity row of (credential, vendor model) by project under vendor, with concurrency c.
func capRow(credential, vendorModel, project, vendor string, c float64) core.VendorCapacity {
	return core.VendorCapacity{Credential: credential, VendorModel: vendorModel, Project: project, Vendor: vendor,
		Concurrency: c, RPM: 60, TPM: 1000, InFlight: 1, LimitsSource: "learned"}
}

// exec runs one statement on the store's pool.
func exec(t *testing.T, st *store.PG, sql string, args ...any) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// nodeIDs is the ids of nodes, in order.
func nodeIDs(nodes []core.NodeInfo) []string {
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.ID
	}
	return ids
}

// capKeys is "credential/vendor model/node" of each row, in order.
func capKeys(rows []core.VendorCapacity) []string {
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = r.Credential + "/" + r.VendorModel + "/" + r.Node
	}
	return keys
}

func TestHeartbeatAndLiveNodes(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n1", Version: "v1"}); err != nil {
		t.Fatal(err)
	}
	first, err := st.LiveNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].ID != "n1" || first[0].Version != "v1" {
		t.Fatalf("live nodes %+v, want n1 at v1", first)
	}
	time.Sleep(20 * time.Millisecond)
	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n1", Version: "v2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n2", Version: "v2"}); err != nil {
		t.Fatal(err)
	}
	live, err := st.LiveNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := nodeIDs(live); !slices.Equal(got, []string{"n1", "n2"}) {
		t.Fatalf("live nodes %v, want [n1 n2]", got)
	}
	n1 := live[0]
	if !n1.StartedAt.Equal(first[0].StartedAt) {
		t.Errorf("n1 started at %v after a second heartbeat, want %v kept", n1.StartedAt, first[0].StartedAt)
	}
	if !n1.LastSeen.After(first[0].LastSeen) {
		t.Errorf("n1 last seen %v after a second heartbeat, want after %v", n1.LastSeen, first[0].LastSeen)
	}
	if n1.Version != "v2" {
		t.Errorf("n1 version %q, want v2", n1.Version)
	}
	if n1.StartedAt.Location() != time.UTC || n1.LastSeen.Location() != time.UTC {
		t.Errorf("n1 times %v, %v: want UTC", n1.StartedAt, n1.LastSeen)
	}

	// Silent for 31 seconds: not live, but its row stays.
	exec(t, st, `UPDATE budget_nodes SET last_seen = now() - interval '31 seconds' WHERE id = 'n2'`)
	live, err = st.LiveNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := nodeIDs(live); !slices.Equal(got, []string{"n1"}) {
		t.Fatalf("live nodes %v after n2 went silent, want [n1]", got)
	}
	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n1", Version: "v2"}); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM budget_nodes WHERE id = 'n2'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("n2 silent for 31 seconds: %d rows, want its row kept", rows)
	}

	// Silent for over an hour: the next heartbeat deletes it.
	exec(t, st, `UPDATE budget_nodes SET last_seen = now() - interval '61 minutes' WHERE id = 'n2'`)
	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n1", Version: "v2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM budget_nodes WHERE id = 'n2'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("n2 silent for 61 minutes: %d rows after a heartbeat, want it deleted", rows)
	}
}

func TestHeartbeatPrunesOldCapacity(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	// (c1, m1): dead nodes d1 and d2 saved 8 and 9 days ago, n1 saved now: d1's and d2's rows go.
	// (c2, m1): a lone row saved 30 days ago, the newest of its pair: it stays.
	// (c3, m1): rows saved 10 and 20 days ago: the older goes, the newest of the pair stays.
	for _, s := range []struct {
		node, credential string
		age              string
	}{
		{"d1", "c1", "8 days"}, {"d2", "c1", "9 days"}, {"n1", "c1", ""},
		{"d3", "c2", "30 days"},
		{"d4", "c3", "10 days"}, {"d5", "c3", "20 days"},
	} {
		if err := st.SaveCapacity(ctx, s.node, []core.VendorCapacity{capRow(s.credential, "m1", "p1", "va", 4)}); err != nil {
			t.Fatal(err)
		}
		if s.age != "" {
			exec(t, st, `UPDATE vendor_capacity SET updated_at = now() - $1::interval WHERE node = $2`, s.age, s.node)
		}
	}
	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n1"}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := capKeys(rows), []string{"c1/m1/n1", "c2/m1/d3", "c3/m1/d4"}; !slices.Equal(got, want) {
		t.Fatalf("rows after a heartbeat %v, want %v", got, want)
	}
}

// A cleanup that fails does not undo the heartbeat: the node stays live.
func TestHeartbeatSurvivesAFailedCleanup(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	// Another session holds vendor_capacity, so the cleanup's delete waits until the heartbeat's context ends.
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `LOCK TABLE vendor_capacity IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := st.Heartbeat(short, core.NodeInfo{ID: "n1", Version: "v1"}); err == nil {
		t.Fatal("Heartbeat with its cleanup blocked answered nil, want the cleanup's error")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	live, err := st.LiveNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := nodeIDs(live); !slices.Equal(got, []string{"n1"}) {
		t.Errorf("live nodes after a heartbeat whose cleanup failed %v, want [n1]", got)
	}
}

func TestLeaveNode(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	if err := st.Heartbeat(ctx, core.NodeInfo{ID: "n1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCapacity(ctx, "n1", []core.VendorCapacity{capRow("c1", "m1", "p1", "va", 5)}); err != nil {
		t.Fatal(err)
	}
	if err := st.LeaveNode(ctx, "n1"); err != nil {
		t.Fatal(err)
	}
	var nodes int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM budget_nodes`).Scan(&nodes); err != nil {
		t.Fatal(err)
	}
	if nodes != 0 {
		t.Fatalf("%d node rows after n1 left, want 0", nodes)
	}
	rows, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := capKeys(rows); !slices.Equal(got, []string{"c1/m1/n1"}) || rows[0].Concurrency != 5 {
		t.Fatalf("capacity after n1 left %+v, want its row kept", rows)
	}
	if err := st.LeaveNode(ctx, "nobody"); err != nil {
		t.Fatalf("leaving an unknown node: %v, want no error", err)
	}
}

func TestSaveAndLoadCapacity(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	empty, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("nothing saved: %#v, want an empty list", empty)
	}

	a, b := capRow("c1", "m1", "p1", "va", 4), capRow("c1", "m2", "p1", "va", 8)
	a.Node = "ignored"
	if err := st.SaveCapacity(ctx, "n1", []core.VendorCapacity{a, b}); err != nil {
		t.Fatal(err)
	}
	before, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := capKeys(before); !slices.Equal(got, []string{"c1/m1/n1", "c1/m2/n1"}) {
		t.Fatalf("rows %v, want [c1/m1/n1 c1/m2/n1]", got)
	}
	time.Sleep(20 * time.Millisecond)

	at := time.Date(2026, 3, 1, 12, 0, 0, 123456000, time.UTC)
	a2 := core.VendorCapacity{Credential: "c1", VendorModel: "m1", Project: "p2", Vendor: "vx", Concurrency: 6.5, RPM: 6000,
		TPM: 1000000, InFlight: 3, LimitsSource: "vendor_header", LastRateLimitAt: &at}
	b2 := b
	b2.Concurrency, b2.InFlight = 9, 2
	if err := st.SaveCapacity(ctx, "n1", []core.VendorCapacity{a2, b2}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCapacity(ctx, "n2", []core.VendorCapacity{capRow("c1", "m1", "p1", "va", 3)}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := capKeys(rows), []string{"c1/m1/n1", "c1/m1/n2", "c1/m2/n1"}; !slices.Equal(got, want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
	got := rows[0]
	if got.Project != "p2" || got.Vendor != "vx" || got.Concurrency != 6.5 || got.RPM != 6000 || got.TPM != 1000000 ||
		got.InFlight != 3 || got.LimitsSource != "vendor_header" || got.LastRateLimitAt == nil || !got.LastRateLimitAt.Equal(at) {
		t.Errorf("c1/m1/n1 after a second save %+v, want the new values of %+v", got, a2)
	}
	if !got.UpdatedAt.After(before[0].UpdatedAt) || got.UpdatedAt.Location() != time.UTC {
		t.Errorf("c1/m1/n1 updated at %v, want a UTC time after %v", got.UpdatedAt, before[0].UpdatedAt)
	}
	if rows[2].Concurrency != 9 || rows[2].InFlight != 2 || rows[2].LastRateLimitAt != nil {
		t.Errorf("c1/m2/n1 %+v, want concurrency 9, in flight 2 and no rate limit", rows[2])
	}

	// A save of one row keeps the node's other rows as they were.
	a3 := a2
	a3.Concurrency, a3.LastRateLimitAt = 7, nil
	if err := st.SaveCapacity(ctx, "n1", []core.VendorCapacity{a3}); err != nil {
		t.Fatal(err)
	}
	after, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 3 || after[0].Concurrency != 7 || after[0].LastRateLimitAt != nil {
		t.Fatalf("rows after saving c1/m1 alone %+v, want c1/m1/n1 at 7 with no rate limit", after)
	}
	if k := after[2]; k.Concurrency != rows[2].Concurrency || k.InFlight != rows[2].InFlight || !k.UpdatedAt.Equal(rows[2].UpdatedAt) {
		t.Errorf("c1/m2/n1 after a save without it %+v, want %+v unchanged", after[2], rows[2])
	}

	if err := st.SaveCapacity(ctx, "n1", nil); err != nil {
		t.Errorf("saving no rows: %v, want no error", err)
	}
}

func TestListCapacity(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	// One vendor account in two projects: p1 calls it va, p2 calls it vx.
	if err := st.SaveCapacity(ctx, "n1", []core.VendorCapacity{capRow("c1", "m1", "p1", "va", 4), capRow("c1", "m2", "p1", "va", 2)}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCapacity(ctx, "n2", []core.VendorCapacity{capRow("c1", "m1", "p2", "vx", 6)}); err != nil {
		t.Fatal(err)
	}
	// Another account p2 alone saved.
	if err := st.SaveCapacity(ctx, "n2", []core.VendorCapacity{capRow("c9", "m1", "p2", "vz", 1)}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		project, vendor, vendorModel string
		want                         []string
		wantVendor                   string
	}{
		{"p1", "", "", []string{"c1/m1/n1", "c1/m1/n2", "c1/m2/n1"}, "va"},
		{"p1", "va", "m1", []string{"c1/m1/n1", "c1/m1/n2"}, "va"},
		{"p1", "vb", "", nil, ""},
		{"p2", "vx", "", []string{"c1/m1/n1", "c1/m1/n2"}, "vx"},
		{"p3", "", "", nil, ""},
	} {
		rows, err := st.ListCapacity(ctx, c.project, c.vendor, c.vendorModel)
		if err != nil {
			t.Fatal(err)
		}
		if rows == nil {
			t.Errorf("ListCapacity(%s, %q, %q) is nil, want a list", c.project, c.vendor, c.vendorModel)
		}
		if got := capKeys(rows); !slices.Equal(got, c.want) && (len(got) > 0 || len(c.want) > 0) {
			t.Errorf("ListCapacity(%s, %q, %q) = %v, want %v", c.project, c.vendor, c.vendorModel, got, c.want)
		}
		for _, r := range rows {
			if r.Project != c.project || r.Vendor != c.wantVendor {
				t.Errorf("ListCapacity(%s, %q, %q): row %s/%s/%s has project %s and vendor %s, want %s and %s",
					c.project, c.vendor, c.vendorModel, r.Credential, r.VendorModel, r.Node, r.Project, r.Vendor, c.project, c.wantVendor)
			}
		}
	}

	// p2 with no filter: its vendors in name order, vx before vz.
	rows, err := st.ListCapacity(ctx, "p2", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := capKeys(rows), []string{"c1/m1/n1", "c1/m1/n2", "c9/m1/n2"}; !slices.Equal(got, want) {
		t.Fatalf("ListCapacity(p2) = %v, want %v", got, want)
	}
	if rows[0].Concurrency != 4 || rows[1].Concurrency != 6 || rows[2].Vendor != "vz" {
		t.Errorf("ListCapacity(p2) %+v: want each node's own numbers and vz for c9", rows)
	}
}

// resetBefore is what a reset's change row holds of each deleted row.
type resetBefore struct {
	Credential   string  `json:"credential"`
	VendorModel  string  `json:"vendor_model"`
	Node         string  `json:"node"`
	Concurrency  float64 `json:"concurrency"`
	RPM          int     `json:"rpm"`
	TPM          int64   `json:"tpm"`
	InFlight     int     `json:"in_flight"`
	LimitsSource string  `json:"limits_source"`
}

func TestResetCapacity(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "p1")
	newProject(t, st, "p2")
	for i, n := range []string{"n1", "n2", "n3"} {
		if err := st.SaveCapacity(ctx, n, []core.VendorCapacity{capRow("c1", "m1", "p1", "va", float64(i+1))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveCapacity(ctx, "n1", []core.VendorCapacity{capRow("c1", "m2", "p1", "va", 7)}); err != nil {
		t.Fatal(err)
	}
	// The same account saved from p2: one account, so a reset in p1 deletes it too.
	if err := st.SaveCapacity(ctx, "n4", []core.VendorCapacity{capRow("c1", "m1", "p2", "vx", 9)}); err != nil {
		t.Fatal(err)
	}
	// Another account of p2 under a vendor p1 does not name.
	if err := st.SaveCapacity(ctx, "n4", []core.VendorCapacity{capRow("c2", "m1", "p2", "vx", 1)}); err != nil {
		t.Fatal(err)
	}
	audit := core.Audit{Reason: "vendor raised our limit", Actor: "admin", ActorKind: "key", OnBehalfOf: "OPS-1"}

	// A dry run answers the change with ID 0 and deletes nothing.
	dry, err := st.ResetCapacity(ctx, "p1", core.CapacityReset{Vendor: "va", VendorModel: "m1"}, audit, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.ID != 0 || dry.Kind != core.KindCapacity || dry.Name != "va" || dry.Version != 1 {
		t.Fatalf("dry run %+v, want ID 0, kind capacity, name va, version 1", dry)
	}
	rows, err := st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 6 {
		t.Fatalf("%d rows after a dry run, want all 6 kept", len(rows))
	}

	ch, err := st.ResetCapacity(ctx, "p1", core.CapacityReset{Vendor: "va", VendorModel: "m1"}, audit, false)
	if err != nil {
		t.Fatal(err)
	}
	if ch.ID == 0 || ch.Project != "p1" || ch.Kind != core.KindCapacity || ch.Name != "va" || ch.Version != 1 ||
		ch.Reason != audit.Reason || ch.Actor != "admin" || ch.ActorKind != "key" || ch.OnBehalfOf != "OPS-1" || len(ch.After) != 0 {
		t.Fatalf("change %+v, want a stored capacity change of va with the audit and no after", ch)
	}
	var before []resetBefore
	if err := json.Unmarshal(ch.Before, &before); err != nil {
		t.Fatalf("before %s: %v", ch.Before, err)
	}
	want := []resetBefore{
		{"c1", "m1", "n1", 1, 60, 1000, 1, "learned"}, {"c1", "m1", "n2", 2, 60, 1000, 1, "learned"},
		{"c1", "m1", "n3", 3, 60, 1000, 1, "learned"}, {"c1", "m1", "n4", 9, 60, 1000, 1, "learned"},
	}
	if !slices.Equal(before, want) {
		t.Fatalf("before %+v, want %+v", before, want)
	}
	if !slices.Equal(before, func() []resetBefore {
		var d []resetBefore
		_ = json.Unmarshal(dry.Before, &d)
		return d
	}()) {
		t.Errorf("dry run before %s, want the rows the reset deleted", dry.Before)
	}
	rows, err = st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := capKeys(rows), []string{"c1/m2/n1", "c2/m1/n4"}; !slices.Equal(got, want) {
		t.Fatalf("rows after the reset of va m1 %v, want %v", got, want)
	}

	// The vendor alone: every vendor model of it.
	ch2, err := st.ResetCapacity(ctx, "p1", core.CapacityReset{Vendor: "va"}, audit, false)
	if err != nil {
		t.Fatal(err)
	}
	if ch2.Version != 2 {
		t.Errorf("second reset of va: version %d, want 2", ch2.Version)
	}
	rows, err = st.LoadCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := capKeys(rows); !slices.Equal(got, []string{"c2/m1/n4"}) {
		t.Fatalf("rows after the reset of va %v, want [c2/m1/n4]", got)
	}
	changes, err := st.ListChanges(ctx, "p1", core.KindCapacity, "va", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Errorf("%d capacity changes of va, want 2 (a dry run writes none)", len(changes))
	}

	// Nothing to delete.
	_, err = st.ResetCapacity(ctx, "p1", core.CapacityReset{Vendor: "va"}, audit, false)
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("reset with nothing saved: %v, want ErrNotFound", err)
	}
	_, err = st.ResetCapacity(ctx, "p1", core.CapacityReset{Vendor: "va", VendorModel: "m9"}, audit, true)
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("dry run with nothing saved: %v, want ErrNotFound", err)
	}

	// Refused as a key write is.
	for _, c := range []struct {
		r core.CapacityReset
		a core.Audit
	}{
		{core.CapacityReset{Vendor: "vx"}, core.Audit{Actor: "admin", ActorKind: "key"}},
		{core.CapacityReset{Vendor: "vx"}, core.Audit{Reason: "x", ActorKind: "key"}},
		{core.CapacityReset{Vendor: "vx"}, core.Audit{Reason: "x", Actor: "admin", ActorKind: "robot"}},
		{core.CapacityReset{}, audit},
	} {
		if _, err := st.ResetCapacity(ctx, "p2", c.r, c.a, false); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("reset %+v with %+v: %v, want ErrInvalid", c.r, c.a, err)
		}
	}
	if rows, _ := st.LoadCapacity(ctx); len(rows) != 1 {
		t.Errorf("%d rows after refused resets, want 1", len(rows))
	}
}

func TestCapacityUsage(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Now().UTC()
	row := func(project string, ago time.Duration, status string, kind core.ErrorKind) core.CallRow {
		r := estimateRow(project, "fake-a", 0.01, now.Add(-ago))
		r.Status, r.ErrorKind = status, kind
		return r
	}
	rows := []core.CallRow{
		row("demo", time.Minute, "error", core.ErrRateLimit),
		row("demo", 2*time.Minute, "error", core.ErrRateLimit),
		row("demo", 3*time.Minute, "ok", ""),
		row("demo", 4*time.Minute, "ok", ""),
		row("demo", 5*time.Minute, "ok", ""),
		// Left out: too old, bobr's own refusals, untrusted, imported, otel and another project's.
		row("demo", 2*time.Hour, "error", core.ErrRateLimit),
		row("demo", 6*time.Minute, "error", core.ErrLimited),
		row("demo", 7*time.Minute, "error", core.ErrCircuitOpen),
		row("demo", 8*time.Minute, "error", core.ErrBudget),
		row("demo", 9*time.Minute, "error", core.ErrPrivacy),
		row("demo", 10*time.Minute, "refused", core.ErrRefused),
		row("other", time.Minute, "error", core.ErrRateLimit),
	}
	untrusted := row("demo", 11*time.Minute, "error", core.ErrRateLimit)
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	imported := row("demo", 12*time.Minute, "error", core.ErrRateLimit)
	imported.Source = core.SourceImport
	otel := row("demo", 13*time.Minute, "ok", "")
	otel.Source = core.SourceOTel
	rows = append(rows, untrusted, imported, otel)
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}

	got, err := st.CapacityUsage(ctx, "demo", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []core.CapacityUsage{{Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Tries: 5, RateLimits: 2}}
	if !slices.Equal(got, want) {
		t.Fatalf("usage %+v, want %+v", got, want)
	}

	none, err := st.CapacityUsage(ctx, "nobody", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if none == nil || len(none) != 0 {
		t.Errorf("usage of a project with no rows %#v, want an empty list", none)
	}
}
