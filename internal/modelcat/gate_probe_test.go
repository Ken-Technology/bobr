// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// probeFake is a prober that records each call and answers with status (ok or error; error is unavailable,
// HTTP 500, or kind with no HTTP status when kind is set). Like the pipeline's ledger, it writes the row it answers.
type probeFake struct {
	e      *dbEnv
	status string
	kind   core.ErrorKind
	calls  []string // "<project> <model> <vendor>" per call
}

func (f *probeFake) Probe(ctx context.Context, project, model, vendor string) (core.CallRow, error) {
	f.calls = append(f.calls, project+" "+model+" "+vendor)
	row := probeRow(model, vendor, f.e.clock.Now(), f.status)
	row.Project = project
	if f.kind != "" && row.Status != "ok" {
		row.ErrorKind, row.HTTPStatus = f.kind, 0
	}
	if _, err := f.e.st.InsertCalls(ctx, []core.CallRow{row}); err != nil {
		return core.CallRow{}, err
	}
	if row.Status != "ok" {
		return row, &core.VendorError{Kind: row.ErrorKind, HTTPStatus: row.HTTPStatus, Message: "the fake vendor failed"}
	}
	return row, nil
}

// probeRow is one probe of model on vendor for project demo, started at at with that UTC day's run tag. A status
// other than ok is unavailable, HTTP 500.
func probeRow(model, vendor string, at time.Time, status string) core.CallRow {
	id := core.NewID()
	r := core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: probeOperation,
		Group: core.UnsortedGroup, Variant: core.DefaultVariant, Type: core.TypeChat, Model: model, Vendor: vendor, VendorModel: model,
		Status: status, CostSource: core.CostNone, CacheStatus: core.CacheOff, Trusted: true, Source: core.SourceGateway,
		Run: probeTag(at), Caller: "catalog"}
	if status != "ok" {
		r.ErrorKind, r.HTTPStatus = core.ErrUnavailable, 500
	}
	return r
}

// probeNotOurs is r as a row the catalog's probe did not write: posted by an app (source ingest) or a gateway call
// of another key, named bobr.probe and tagged like a probe.
func probeNotOurs(r core.CallRow, source string) core.CallRow {
	r.Source, r.Caller, r.Trusted = source, "app-key", source != core.SourceIngest
	return r
}

// probeInsert writes ledger rows.
func probeInsert(t *testing.T, e *dbEnv, rows ...core.CallRow) {
	t.Helper()
	if n, err := e.st.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert probes: %d %v", n, err)
	}
}

// probeSetup is a test database and family swift's plan once gate 60 has built swift-3 for acme/swift-3: its route
// fake-b in tier 1, which does not serve it, then fake-a in tier 2, which does. Its prober is a probeFake that passes.
func probeSetup(t *testing.T) (*dbEnv, *famPlan, *probeFake) {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	f := &probeFake{e: e, status: "ok"}
	p := &famPlan{Project: "demo", Name: "swift", Snap: &core.Snapshot{Project: "demo"}, From: "swift-2", To: "swift-3",
		ToSpec: core.ModelSpec{Catalog: "acme/swift-3", Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3"}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}},
		}},
		Served: []core.VendorSince{{Vendor: "fake-a", Since: now}}, Opts: RunOptions{Prober: f}}
	return e, p, f
}

func probeRun(e *dbEnv, p *famPlan) verdict { return probeGate(context.Background(), e.s, p, swift3()) }

// probeItems is project demo's open probe review items.
func probeItems(t *testing.T, e *dbEnv) []core.ReviewItem {
	t.Helper()
	items, err := e.st.ListReview(context.Background(), core.ReviewQuery{Project: "demo", Kind: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestProbeGateRegistered(t *testing.T) {
	if !slices.ContainsFunc(gates, func(g gate) bool { return g.order == 70 && g.name == "probe" }) {
		t.Error("no gate 70 named probe")
	}
	if got := probeTag(time.Date(2026, 11, 23, 23, 30, 0, 0, time.FixedZone("x", -3600))); got != "catalog-probe-2026-11-24" {
		t.Errorf("probeTag = %s, want the UTC day", got)
	}
}

func TestProbeGatePasses(t *testing.T) {
	e, p, f := probeSetup(t)
	if v := probeRun(e, p); v != passVerdict {
		t.Fatalf("verdict %+v, want pass", v)
	}
	if want := []string{"demo swift-3 fake-a"}; !slices.Equal(f.calls, want) {
		t.Errorf("prober calls %v, want %v: the first serving vendor in tier order", f.calls, want)
	}
}

// The vendor is one that serves the identity, on the new model's live route.
func TestProbeGateVendor(t *testing.T) {
	e, p, f := probeSetup(t)
	p.Served = []core.VendorSince{{Vendor: "fake-c", Since: now}}
	want := verdict{Kind: "later", Reason: "no vendor in swift-3's route serves acme/swift-3"}
	if v := probeRun(e, p); v != want {
		t.Errorf("no route vendor serves it: %+v, want %+v", v, want)
	}
	// A batch entry is not a live call: the probe goes to the next serving vendor.
	p.Served = []core.VendorSince{{Vendor: "fake-a", Since: now}, {Vendor: "fake-b", Since: now}}
	p.ToSpec.Route[0].Vendors[0].Lane = core.LaneBatch
	if v := probeRun(e, p); v != passVerdict || !slices.Equal(f.calls, []string{"demo swift-3 fake-a"}) {
		t.Errorf("fake-b on batch only: %+v, calls %v", v, f.calls)
	}
}

func TestProbeGateReusesAPass(t *testing.T) {
	e, p, f := probeSetup(t)
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-23*time.Hour), "ok"))
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 0 {
		t.Fatalf("a pass 23 hours ago: %+v, calls %v; want pass with no call", v, f.calls)
	}
	// A pass on another vendor does not count for this one.
	e2, p2, f2 := probeSetup(t)
	probeInsert(t, e2, probeRow("swift-3", "fake-b", now.Add(-time.Hour), "ok"))
	if v := probeRun(e2, p2); v != passVerdict || len(f2.calls) != 1 {
		t.Errorf("a pass on fake-b: %+v, calls %v; want one call", v, f2.calls)
	}

	e.clock.Add(2 * time.Hour) // the pass is 25 hours old, with yesterday's tag
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
		t.Errorf("a pass 25 hours ago: %+v, calls %v; want one call", v, f.calls)
	}
}

func TestProbeGateOncePerDay(t *testing.T) {
	e, p, f := probeSetup(t)
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-time.Hour), "error"))
	want := verdict{Kind: "later", Reason: "the probe on fake-a failed today (unavailable); the next probe is tomorrow (UTC)"}
	if v := probeRun(e, p); v != want || len(f.calls) != 0 {
		t.Fatalf("a failure earlier today: %+v, calls %v; want %+v and no call", v, f.calls, want)
	}
	e.clock.Add(24 * time.Hour)
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
		t.Errorf("the next day: %+v, calls %v; want one call", v, f.calls)
	}
}

func TestProbeGateDailyLimit(t *testing.T) {
	e, p, f := probeSetup(t)
	// 19 probes today on other models, two attempts each: they are 19 probes, not 38.
	var rows []core.CallRow
	for i := range 19 {
		first := probeRow(fmt.Sprintf("other-%d", i), "fake-a", now.Add(-time.Duration(i+1)*time.Minute), "error")
		second := first
		second.ID, second.Attempt, second.StartedAt = core.NewID(), 2, first.StartedAt.Add(time.Second)
		rows = append(rows, first, second)
	}
	probeInsert(t, e, rows...)
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
		t.Fatalf("19 probes today: %+v, calls %v; want one call", v, f.calls)
	}
	// The 20th probe of the day was that one: no other model is probed today.
	p.To = "swift-3b"
	want := verdict{Kind: "later", Reason: "this project's 20 probes for today are used; the next probe is tomorrow (UTC)"}
	if v := probeRun(e, p); v != want || len(f.calls) != 1 {
		t.Errorf("20 probes today: %+v, calls %v; want %+v and no call", v, f.calls, want)
	}
	if items := probeItems(t, e); len(items) != 0 {
		t.Errorf("review items %+v, want none", items)
	}
}

func TestProbeGateOpensItemAfterThreeFailures(t *testing.T) {
	e, p, f := probeSetup(t)
	f.status = "error"
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-48*time.Hour), "error"), probeRow("swift-3", "fake-a", now.Add(-24*time.Hour), "error"))
	want := verdict{Kind: "later", Reason: "the probe on fake-a failed (unavailable, HTTP 500); the move waits for the next probe"}
	if v := probeRun(e, p); v != want || len(f.calls) != 1 {
		t.Fatalf("a third failure: %+v, calls %v; want %+v", v, f.calls, want)
	}
	items := probeItems(t, e)
	if len(items) != 1 || items[0].Subject != "family:swift:acme/swift-3" || items[0].Status != "open" || items[0].Project != "demo" {
		t.Fatalf("review items %+v, want one open probe item", items)
	}
	var details map[string]string
	if err := json.Unmarshal(items[0].Details, &details); err != nil {
		t.Fatal(err)
	}
	wantDetails := map[string]string{"family": "swift", "model": "swift-3", "identity": "acme/swift-3", "vendor": "fake-a",
		"reason": "three probes in a row failed on fake-a: unavailable, HTTP 500"}
	if !reflect.DeepEqual(details, wantDetails) {
		t.Errorf("details %v, want %v", details, wantDetails)
	}

	// A fourth failure the next day leaves the one open item as it is.
	e.clock.Add(24 * time.Hour)
	if v := probeRun(e, p); v != want || len(f.calls) != 2 {
		t.Fatalf("a fourth failure: %+v, calls %v", v, f.calls)
	}
	if again := probeItems(t, e); len(again) != 1 || again[0].ID != items[0].ID || string(again[0].Details) != string(items[0].Details) {
		t.Errorf("review items after a fourth failure %+v, want the first one", again)
	}

	// A pass between the two earlier failures: two in a row, no item.
	e, p, f = probeSetup(t)
	f.status = "error"
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-48*time.Hour), "error"), probeRow("swift-3", "fake-a", now.Add(-36*time.Hour), "ok"),
		probeRow("swift-3", "fake-a", now.Add(-24*time.Hour), "error"))
	if v := probeRun(e, p); v != want || len(f.calls) != 1 {
		t.Fatalf("a failure after a pass: %+v, calls %v", v, f.calls)
	}
	if items := probeItems(t, e); len(items) != 0 {
		t.Errorf("review items %+v, want none", items)
	}
}

func TestProbeGateOff(t *testing.T) {
	e, p, f := probeSetup(t)
	off := false
	p.Snap.Settings.Catalog.Probe = &off
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 0 {
		t.Errorf("probe off: %+v, calls %v; want pass with no call", v, f.calls)
	}
	on := true
	p.Snap.Settings.Catalog.Probe = &on
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
		t.Errorf("probe on: %+v, calls %v; want one call", v, f.calls)
	}
}

func TestProbeGateNoProber(t *testing.T) {
	e, p, _ := probeSetup(t)
	p.Opts.Prober = nil
	want := verdict{Kind: "later", Reason: "no prober in this run"}
	if v := probeRun(e, p); v != want {
		t.Errorf("no prober: %+v, want %+v", v, want)
	}
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-time.Hour), "ok"))
	if v := probeRun(e, p); v != passVerdict {
		t.Errorf("no prober, a pass 1 hour ago: %+v, want pass", v)
	}
}

func TestProbeGateDryRun(t *testing.T) {
	e, p, f := probeSetup(t)
	p.DryRun = true
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 0 {
		t.Errorf("dry run: %+v, calls %v; want pass with no call", v, f.calls)
	}
}

// probeBroken is a store whose ledger read or review write fails.
type probeBroken struct {
	core.Store
	listErr, reviewErr error
}

func (b probeBroken) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	if b.listErr != nil {
		return nil, "", b.listErr
	}
	return b.Store.ListCalls(ctx, project, f)
}

func (b probeBroken) AddReview(ctx context.Context, it core.ReviewItem) (core.ReviewItem, bool, error) {
	if b.reviewErr != nil {
		return core.ReviewItem{}, false, b.reviewErr
	}
	return b.Store.AddReview(ctx, it)
}

// A store error waits for the next run with the error's text; a review store not built yet only skips the item.
func TestProbeGateStoreErrors(t *testing.T) {
	e, p, f := probeSetup(t)
	broken := func(b probeBroken) *Service {
		b.Store = e.st
		log := slog.New(slog.DiscardHandler)
		return New(Options{Store: b, Registry: e.s.registry, Client: &http.Client{}, Clock: e.clock, Log: log})
	}
	s := broken(probeBroken{listErr: errors.New("the ledger is down")})
	if v := probeGate(context.Background(), s, p, swift3()); v != (verdict{Kind: "later", Reason: "the ledger is down"}) || len(f.calls) != 0 {
		t.Errorf("ledger read fails: %+v, calls %v", v, f.calls)
	}

	f.status = "error"
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-48*time.Hour), "error"), probeRow("swift-3", "fake-a", now.Add(-24*time.Hour), "error"))
	s = broken(probeBroken{reviewErr: store.ErrNotBuilt})
	want := verdict{Kind: "later", Reason: "the probe on fake-a failed (unavailable, HTTP 500); the move waits for the next probe"}
	if v := probeGate(context.Background(), s, p, swift3()); v != want {
		t.Errorf("review store not built: %+v, want %+v", v, want)
	}
	e.clock.Add(24 * time.Hour)
	s = broken(probeBroken{reviewErr: errors.New("the review table is locked")})
	if v := probeGate(context.Background(), s, p, swift3()); v != (verdict{Kind: "later", Reason: "the review table is locked"}) {
		t.Errorf("review write fails: %+v", v)
	}
	if items := probeItems(t, e); len(items) != 0 {
		t.Errorf("review items %+v, want none", items)
	}
}

// Only the probe's own rows count: a row an app posted, or another key's gateway call named bobr.probe and tagged
// like a probe, neither passes the probe, holds it nor uses up the day's probes.
func TestProbeGateCountsOnlyItsOwnRows(t *testing.T) {
	today := func(model, status string, source string, n int) []core.CallRow {
		var rows []core.CallRow
		for i := range n {
			rows = append(rows, probeNotOurs(probeRow(model, "fake-a", now.Add(-time.Duration(i+1)*time.Minute), status), source))
		}
		return rows
	}
	for _, tc := range []struct {
		name string
		rows []core.CallRow
	}{
		{"an ingest pass 1 hour ago", []core.CallRow{probeNotOurs(probeRow("swift-3", "fake-a", now.Add(-time.Hour), "ok"), core.SourceIngest)}},
		{"another key's pass 1 hour ago", []core.CallRow{probeNotOurs(probeRow("swift-3", "fake-a", now.Add(-time.Hour), "ok"), core.SourceGateway)}},
		{"an ingest failure today", today("swift-3", "error", core.SourceIngest, 1)},
		{"another key's failure today", today("swift-3", "error", core.SourceGateway, 1)},
		{"20 ingest probes today", today("other", "error", core.SourceIngest, 20)},
		{"20 of another key's probes today", today("other", "error", core.SourceGateway, 20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, p, f := probeSetup(t)
			probeInsert(t, e, tc.rows...)
			if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
				t.Errorf("%+v, calls %v; want pass after one probe", v, f.calls)
			}
		})
	}
}

// Rows that are not the probe's own, newer than every real probe, do not hide them: the gate pages past them.
func TestProbeGatePagesPastOtherRows(t *testing.T) {
	flood := func(model string) []core.CallRow {
		var rows []core.CallRow
		for i := range 150 {
			rows = append(rows, probeNotOurs(probeRow(model, "fake-a", now.Add(-time.Duration(i+1)*time.Second), "ok"), core.SourceGateway))
		}
		return rows
	}
	e, p, f := probeSetup(t)
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-2*time.Hour), "error"))
	probeInsert(t, e, flood("swift-3")...)
	want := verdict{Kind: "later", Reason: "the probe on fake-a failed today (unavailable); the next probe is tomorrow (UTC)"}
	if v := probeRun(e, p); v != want || len(f.calls) != 0 {
		t.Errorf("a failure today under 150 other rows: %+v, calls %v; want %+v and no call", v, f.calls, want)
	}

	e, p, f = probeSetup(t)
	var ours []core.CallRow
	for i := range 20 {
		ours = append(ours, probeRow(fmt.Sprintf("other-%d", i), "fake-a", now.Add(-2*time.Hour-time.Duration(i)*time.Minute), "ok"))
	}
	probeInsert(t, e, ours...)
	probeInsert(t, e, flood("other")...)
	want = verdict{Kind: "later", Reason: "this project's 20 probes for today are used; the next probe is tomorrow (UTC)"}
	if v := probeRun(e, p); v != want || len(f.calls) != 0 {
		t.Errorf("20 probes today under 150 other rows: %+v, calls %v; want %+v and no call", v, f.calls, want)
	}
}

// A canceled probe (the run's caller hung up) is no failure of the model: it holds no probe for the day and counts
// toward no review item. It still counts toward the day's 20.
func TestProbeGateCanceled(t *testing.T) {
	e, p, f := probeSetup(t)
	canceled := probeRow("swift-3", "fake-a", now.Add(-time.Hour), "error")
	canceled.ErrorKind, canceled.HTTPStatus = core.ErrCanceled, 0
	probeInsert(t, e, canceled)
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
		t.Errorf("a probe canceled earlier today: %+v, calls %v; want pass after one probe", v, f.calls)
	}

	e, p, f = probeSetup(t)
	f.status, f.kind = "error", core.ErrCanceled
	probeInsert(t, e, probeRow("swift-3", "fake-a", now.Add(-48*time.Hour), "error"), probeRow("swift-3", "fake-a", now.Add(-24*time.Hour), "error"))
	want := verdict{Kind: "later", Reason: "the probe on fake-a failed (canceled); the move waits for the next probe"}
	if v := probeRun(e, p); v != want || len(f.calls) != 1 {
		t.Fatalf("a canceled probe after two failures: %+v, calls %v; want %+v", v, f.calls, want)
	}
	if items := probeItems(t, e); len(items) != 0 {
		t.Errorf("review items %+v, want none", items)
	}
	// The next day a real failure is the third in a row: the canceled one is not between them.
	f.kind = ""
	e.clock.Add(24 * time.Hour)
	if v := probeRun(e, p); v.Kind != "later" || len(f.calls) != 2 {
		t.Fatalf("a failure the next day: %+v, calls %v", v, f.calls)
	}
	if items := probeItems(t, e); len(items) != 1 {
		t.Errorf("review items %+v, want one", items)
	}
}

// A probe refused before any vendor was tried has no vendor on its row (an open circuit breaker, say). It holds the
// model for the day, and three in a row open a review item.
func TestProbeGateCountsRefusals(t *testing.T) {
	refused := func(at time.Time) core.CallRow {
		r := probeRow("swift-3", "", at, "refused")
		r.VendorModel, r.HTTPStatus = "", 0
		return r
	}
	e, p, f := probeSetup(t)
	probeInsert(t, e, refused(now.Add(-time.Hour)))
	want := verdict{Kind: "later", Reason: "the probe on fake-a failed today (unavailable); the next probe is tomorrow (UTC)"}
	if v := probeRun(e, p); v != want || len(f.calls) != 0 {
		t.Errorf("a refusal earlier today: %+v, calls %v; want %+v and no call", v, f.calls, want)
	}

	e, p, f = probeSetup(t)
	f.status = "error"
	probeInsert(t, e, refused(now.Add(-48*time.Hour)), refused(now.Add(-24*time.Hour)))
	if v := probeRun(e, p); v.Kind != "later" || len(f.calls) != 1 {
		t.Fatalf("a failure after two refusals: %+v, calls %v", v, f.calls)
	}
	if items := probeItems(t, e); len(items) != 1 {
		t.Errorf("review items %+v, want one", items)
	}
}

// Two planners of one project probe one at a time: the one without the project's probe lock waits for the next run.
func TestProbeGateLock(t *testing.T) {
	e, p, f := probeSetup(t)
	unlock, ok, err := e.st.TryLock(context.Background(), "catalog.probe:demo")
	if err != nil || !ok {
		t.Fatalf("take the lock: %v %v", ok, err)
	}
	want := verdict{Kind: "later", Reason: "another run is probing in this project now; the move waits for the next run"}
	if v := probeRun(e, p); v != want || len(f.calls) != 0 {
		t.Errorf("lock held: %+v, calls %v; want %+v and no call", v, f.calls, want)
	}
	unlock()
	if v := probeRun(e, p); v != passVerdict || len(f.calls) != 1 {
		t.Errorf("lock free: %+v, calls %v; want pass after one probe", v, f.calls)
	}
}
