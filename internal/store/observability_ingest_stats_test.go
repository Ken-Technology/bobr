// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/testdb"
)

// The ingest funnel adds counts per project, UTC day and outcome, and reads one day back.
func TestIngestStats(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	// 23:30 at UTC-2 is 01:30 UTC the next day: the counts go to the UTC day.
	late := time.Date(2026, 3, 4, 23, 30, 0, 0, time.FixedZone("x", -2*3600))
	day := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)

	got, err := st.IngestStats(ctx, "p1", day)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no rows: %v %v, want an empty map", got, err)
	}
	if err := st.AddIngestStats(ctx, "p1", late, map[string]int64{}); err != nil {
		t.Fatalf("empty map: %v", err)
	}
	if err := st.AddIngestStats(ctx, "p1", late, map[string]int64{"accepted": 2, "skipped_not_model": 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddIngestStats(ctx, "p1", day, map[string]int64{"accepted": 3, "duplicate": 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddIngestStats(ctx, "p2", day, map[string]int64{"accepted": 7}); err != nil {
		t.Fatal(err)
	}
	got, err = st.IngestStats(ctx, "p1", day)
	if want := map[string]int64{"accepted": 5, "skipped_not_model": 1, "duplicate": 1}; err != nil || !maps.Equal(got, want) {
		t.Fatalf("p1: %v %v, want %v", got, err, want)
	}
	if got, err := st.IngestStats(ctx, "p1", day.AddDate(0, 0, -1)); err != nil || len(got) != 0 {
		t.Fatalf("p1 the day before: %v %v, want nothing", got, err)
	}
}
