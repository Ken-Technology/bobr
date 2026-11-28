// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// driftSince is the start of the window the drift store tests read.
var driftSince = time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)

// driftRow is a production row of project demo on fake-a and swift-3 version 2: 12 input and 5 output tokens, and
// a reported cost of 0.0001776, at since plus hours.
func driftRow(hours int) core.CallRow {
	id := core.NewID()
	cost := 0.0001776
	return core.CallRow{
		ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: driftSince.Add(time.Duration(hours) * time.Hour),
		Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "swift-3",
		ModelVersion: 2, Vendor: "fake-a", VendorModel: "swift-3-v", Status: "ok",
		Usage:      core.Usage{InputTokens: 12, OutputTokens: 5, VendorCostUSD: &cost},
		CostSource: core.CostVendorReported, CostUSD: cost, Trusted: true, Source: core.SourceGateway, Payer: core.PayerOperator,
	}
}

func driftNear(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func TestDriftSumsSumsProductionRowsWithReportedCost(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	var rows []core.CallRow
	for i := range 10 {
		rows = append(rows, driftRow(i+1))
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.DriftSums(ctx, "demo", driftSince)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("sums %+v, want one", got)
	}
	reported := got[0].VendorCostUSD
	got[0].VendorCostUSD = 0
	want := core.UsageSum{Vendor: "fake-a", Model: "swift-3", ModelVersion: 2, Payer: core.PayerOperator, Calls: 10,
		InputTokens: 120, OutputTokens: 50, First: driftSince.Add(time.Hour)}
	if !reflect.DeepEqual(got[0], want) || !driftNear(reported, 0.001776) {
		t.Fatalf("sum %+v reported %v,\nwant %+v reported 0.001776", got[0], reported, want)
	}
}

func TestDriftSumsLeavesOutOtherRows(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	rows := []core.CallRow{driftRow(1), driftRow(2)}
	v1 := driftRow(3)
	v1.ModelVersion = 1
	rows = append(rows, v1)
	for _, change := range []func(r *core.CallRow){
		func(r *core.CallRow) { r.Usage.VendorCostUSD = nil; r.CostSource = core.CostPriceTable },
		func(r *core.CallRow) { r.Status = "error" },
		func(r *core.CallRow) { r.Trusted = false },
		func(r *core.CallRow) { r.Source = "ingest" },
		func(r *core.CallRow) { r.Run = "tag-1" },
		func(r *core.CallRow) { r.Payer, r.TenantKeyID = core.PayerTenant, "tk-1" },
		func(r *core.CallRow) { r.Project = "other" },
		func(r *core.CallRow) { r.StartedAt = driftSince.Add(-time.Minute) },
		func(r *core.CallRow) { r.Lane = core.LaneBatch }, // a batch or flex lane has its own price
		func(r *core.CallRow) { r.Lane = core.LaneFlex },
		func(r *core.CallRow) { bad := -0.5; r.Usage.VendorCostUSD = &bad }, // the pricer ignores it too
	} {
		r := driftRow(4)
		change(&r)
		rows = append(rows, r)
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.DriftSums(ctx, "demo", driftSince)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sums %+v, want two: one per version", got)
	}
	for i, want := range []struct {
		version, calls, input int64
		reported              float64
		first                 time.Time
	}{
		{1, 1, 12, 0.0001776, driftSince.Add(3 * time.Hour)},
		{2, 2, 24, 0.0003552, driftSince.Add(time.Hour)},
	} {
		s := got[i]
		if s.Vendor != "fake-a" || s.Model != "swift-3" || s.ModelVersion != want.version || s.Calls != want.calls ||
			s.InputTokens != want.input || !driftNear(s.VendorCostUSD, want.reported) || !s.First.Equal(want.first) ||
			s.Operation != "" || s.Payer != core.PayerOperator {
			t.Errorf("sum %d: %+v, want version %d with %d calls, %d input, %v reported, first %v", i, s, want.version,
				want.calls, want.input, want.reported, want.first)
		}
	}
}

// A call served through a bridge bills its chat tokens; its units (OCR pages) are only the record, so DriftSums
// counts its tokens and never its units.
func TestDriftSumsLeaveOutBridgedUnits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	plain := driftRow(1)
	plain.Usage.Units = 2
	bridged := driftRow(2)
	bridged.Usage.Units, bridged.Usage.Facts = 5, map[string]string{core.FactBridge: "ocr/v1"}
	onlyBridged := driftRow(3)
	onlyBridged.Model, onlyBridged.Usage.Units, onlyBridged.Usage.Facts = "swift-4", 3, map[string]string{core.FactBridge: "ocr/v1"}
	if _, err := st.InsertCalls(ctx, []core.CallRow{plain, bridged, onlyBridged}); err != nil {
		t.Fatal(err)
	}
	got, err := st.DriftSums(ctx, "demo", driftSince)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sums %+v, want two: one per model", got)
	}
	for i, want := range []struct {
		model        string
		calls, input int64
		units        float64
	}{{"swift-3", 2, 24, 2}, {"swift-4", 1, 12, 0}} {
		if s := got[i]; s.Model != want.model || s.Calls != want.calls || s.InputTokens != want.input || s.Units != want.units {
			t.Errorf("sum %d: %+v, want model %s with %d calls, %d input and %v units", i, s, want.model, want.calls,
				want.input, want.units)
		}
	}
}
