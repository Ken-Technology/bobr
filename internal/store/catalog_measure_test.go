// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestDueMeasuresPicksDueMoves(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	due := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	add := func(project, family, status string, at time.Time, measured json.RawMessage) core.Move {
		t.Helper()
		var measuredAt *time.Time
		if measured != nil {
			measuredAt = &at
		}
		m, err := st.AddMove(ctx, core.Move{Project: project, Family: family, ChangeID: 1, FromModel: "swift-2", ToModel: "swift-3",
			ToCatalog: "acme/swift-3", Trigger: "catalog", Status: status, Measured: measured, MeasuredAt: measuredAt, CreatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first := add("demo", "swift", "moved", due, nil)
	add("demo", "late", "moved", due.Add(time.Second), nil)
	add("demo", "back", "reverted", due.Add(-time.Hour), nil)
	add("demo", "done", "moved", due.Add(-time.Hour), json.RawMessage(`{"delta_monthly_usd":0.18}`))
	second := add("other", "swift", "moved", due.Add(-24*time.Hour), nil)
	third := add("demo", "quill", "moved", due.Add(-48*time.Hour), nil)

	got, err := st.DueMeasures(ctx, due, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != first.ID || got[1].ID != second.ID || got[2].ID != third.ID {
		t.Fatalf("DueMeasures = %+v, want moves %d, %d and %d by id", got, first.ID, second.ID, third.ID)
	}
	if m := got[1]; m.Project != "other" || m.Family != "swift" || m.FromModel != "swift-2" || m.ToModel != "swift-3" ||
		m.Status != "moved" || m.Measured != nil || m.MeasuredAt != nil || !m.CreatedAt.Equal(due.Add(-24*time.Hour)) {
		t.Errorf("read back %+v", m)
	}

	if got, err := st.DueMeasures(ctx, due, 2); err != nil || len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
		t.Errorf("DueMeasures with limit 2 = %+v %v, want the first two by id", got, err)
	}
	if got, err := st.DueMeasures(ctx, due.Add(-72*time.Hour), 100); err != nil || got == nil || len(got) != 0 {
		t.Errorf("DueMeasures before every move = %#v %v, want []", got, err)
	}
	for _, limit := range []int{0, 101, -1} {
		if _, err := st.DueMeasures(ctx, due, limit); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("DueMeasures with limit %d: %v, want invalid", limit, err)
		}
	}
}

// TestMeasureSumsCostUSD: UsageSums carries the summed cost_usd of each sum's rows, which the measure reads.
func TestMeasureSumsCostUSD(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var rows []core.CallRow
	for i, usd := range []float64{0.001, 0.0013, 0.0007} {
		r := usageRow("a", "fake-a", since.Add(time.Duration(i+1)*time.Hour), 12, 5)
		r.CostUSD = usd
		rows = append(rows, r)
	}
	other := usageRow("a", "fake-b", since.Add(time.Hour), 12, 5)
	other.CostUSD = 0.25
	rows = append(rows, other)
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "swift-2", Family: "swift", Since: since})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Vendor != "fake-a" || got[0].Calls != 3 || math.Abs(got[0].CostUSD-0.003) > 1e-12 ||
		got[1].Vendor != "fake-b" || got[1].CostUSD != 0.25 {
		t.Fatalf("UsageSums = %+v, want cost 0.003 on fake-a and 0.25 on fake-b", got)
	}
}
