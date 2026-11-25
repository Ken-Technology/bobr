// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestExportHealthStore(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Now().UTC().Truncate(time.Second)
	count := func() int {
		t.Helper()
		var n int
		if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM export_health`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// line prints a row with its times as offsets from now, a zero time as "-".
	line := func(h core.ExportHealth) string {
		at := func(t time.Time) string {
			if t.IsZero() {
				return "-"
			}
			return t.Sub(now).String()
		}
		return fmt.Sprintf("%s/%s/%s ok %s err %s %q %d/%d/%d at %s", h.Project, h.Exporter, h.Instance, at(h.LastSuccessAt),
			at(h.LastErrorAt), h.LastError, h.Sent, h.Dropped, h.Failed, at(h.UpdatedAt))
	}

	if err := st.PutExportHealth(ctx, nil); err != nil || count() != 0 {
		t.Fatalf("an empty put: %v, %d rows", err, count())
	}
	b := core.ExportHealth{Project: "p1", Exporter: "local", Instance: "inst-b", LastSuccessAt: now.Add(-2 * time.Minute),
		LastErrorAt: now.Add(-time.Minute), LastError: "the exporter answered 503", Sent: 10, Failed: 2, UpdatedAt: now.Add(-time.Minute)}
	a := core.ExportHealth{Project: "p1", Exporter: "local", Instance: "inst-a", Sent: 5, Dropped: 1, UpdatedAt: now.Add(-time.Minute)}
	if err := st.PutExportHealth(ctx, []core.ExportHealth{b, a}); err != nil || count() != 2 {
		t.Fatalf("first put: %v, %d rows", err, count())
	}

	// The second put updates both rows in place: new counts, and no error time any more on inst-b.
	b2 := core.ExportHealth{Project: "p1", Exporter: "local", Instance: "inst-b", LastSuccessAt: now, Sent: 30, UpdatedAt: now}
	a2 := a
	a2.Sent, a2.UpdatedAt = 7, now
	others := []core.ExportHealth{
		{Project: "p1", Exporter: "early", Instance: "inst-z", UpdatedAt: now},                      // first by exporter
		{Project: "p2", Exporter: "local", Instance: "inst-a", Sent: 99, UpdatedAt: now},            // another project
		{Project: "p1", Exporter: "stale", Instance: "inst-a", UpdatedAt: now.Add(-25 * time.Hour)}, // a process gone a day
	}
	if err := st.PutExportHealth(ctx, append([]core.ExportHealth{b2, a2}, others...)); err != nil || count() != 5 {
		t.Fatalf("second put: %v, %d rows", err, count())
	}

	got, err := st.ExportHealth(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, h := range got {
		lines = append(lines, line(h))
	}
	want := []string{line(others[0]), line(a2), line(b2)}
	if !slices.Equal(lines, want) {
		t.Errorf("ExportHealth(p1):\n%q\nwant\n%q", lines, want)
	}

	none, err := st.ExportHealth(ctx, "nobody")
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("ExportHealth of a project with none: %#v, %v; want an empty slice", none, err)
	}
}
