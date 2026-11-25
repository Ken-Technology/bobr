// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// capabilityRow is a production call row of family swift in project demo with the input tokens given.
func capabilityRow(input int64, at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "swift-2", Vendor: "fake-a", VendorModel: "swift-2", Status: "ok",
		Usage: core.Usage{InputTokens: input, OutputTokens: 10}, CostSource: core.CostPriceTable, Trusted: true,
		Source: core.SourceGateway, Family: "swift"}
}

func TestInputTokenP99(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return since.Add(time.Duration(i) * time.Minute) }
	p99 := func(project, family string) int64 {
		t.Helper()
		got, err := st.InputTokenP99(ctx, project, family, since)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := p99("demo", "swift"); got != 0 {
		t.Fatalf("no rows: %d, want 0", got)
	}

	var rows []core.CallRow
	for i := 1; i <= 100; i++ {
		rows = append(rows, capabilityRow(int64(i), at(i)))
	}
	// Rows that must not count, each with far more input than any production row.
	other := func(change func(r *core.CallRow)) core.CallRow {
		r := capabilityRow(1_000_000, at(200))
		change(&r)
		return r
	}
	rows = append(rows,
		other(func(r *core.CallRow) { r.Family = "quill" }),
		other(func(r *core.CallRow) { r.Run = "eval-1" }),
		other(func(r *core.CallRow) { r.Status, r.ErrorKind = "error", core.ErrServer }),
		other(func(r *core.CallRow) { r.Source = core.SourceIngest }),
		other(func(r *core.CallRow) { r.Trusted = false }),
		other(func(r *core.CallRow) { r.StartedAt = since.Add(-time.Second) }),
		other(func(r *core.CallRow) { r.Project = "other" }),
	)
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if got := p99("demo", "swift"); got != 99 {
		t.Fatalf("input 1 to 100: %d, want 99", got)
	}
	if got := p99("other", "swift"); got != 1_000_000 {
		t.Errorf("project other: %d, want its one row's 1000000", got)
	}

	// Cached input counts: the row of 99 input tokens with 400 cache reads, 300 cache writes and 300 long cache
	// writes holds 1,099, and a row of 100 with 1,000 cache reads 1,100. The 99th of the 100 is 1,099, which
	// only counting all three cache columns reaches.
	if _, err := st.Pool().Exec(ctx, `UPDATE calls SET cache_read_tokens = 400, cache_write_tokens = 300, cache_write_long_tokens = 300
		WHERE project = 'demo' AND family = 'swift' AND input_tokens = 99`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE calls SET cache_read_tokens = 1000
		WHERE project = 'demo' AND family = 'swift' AND input_tokens = 100`); err != nil {
		t.Fatal(err)
	}
	if got := p99("demo", "swift"); got != 1099 {
		t.Errorf("with cached input: %d, want 1099", got)
	}
	if got := p99("demo", "nothing"); got != 0 {
		t.Errorf("a family with no rows: %d, want 0", got)
	}
}
