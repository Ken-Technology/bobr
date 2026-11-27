// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// SampleRequests answers the first rows of the job that still hold their request, in seq order, at most limit and
// at most maxBytes together, with their id and sealed request; it pins the project, and a bad job id answers no
// rows.
func TestSampleRequests(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	jobID := core.NewID()
	exec(`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind)
		VALUES ($1, 'p1', 'support.reply', 'running', '{"operation":"support.reply"}', 'k1', 'key')`, jobID)
	ids := map[int64]string{}
	// Inserted out of order; row 1 has no text left, row 3 succeeded and still holds its text.
	for _, seq := range []int64{4, 2, 0, 3, 1, 5} {
		ids[seq] = core.NewID()
		state, req := "queued", any(fmt.Appendf(nil, "sealed-%d", seq))
		if seq == 1 {
			req = nil
		}
		if seq == 3 {
			state = "succeeded"
		}
		exec(`INSERT INTO batch_rows (job_id, seq, id, custom_id, state, request, bytes) VALUES ($1, $2, $3, $4, $5, $6, 1000)`,
			jobID, seq, ids[seq], fmt.Sprintf("c%d", seq), state, req)
	}

	got, err := st.SampleRequests(ctx, "p1", jobID, 3, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{0, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("%d rows, want %d: %+v", len(got), len(want), got)
	}
	for i, r := range got {
		if r.Seq != want[i] || r.ID != ids[r.Seq] || r.JobID != jobID || string(r.Request) != fmt.Sprintf("sealed-%d", r.Seq) ||
			r.Result != nil || r.CustomID != "" {
			t.Errorf("row %d: %+v, want seq %d", i, r, want[i])
		}
	}
	if all, err := st.SampleRequests(ctx, "p1", jobID, 100, 1<<20); err != nil || len(all) != 5 {
		t.Fatalf("every row with text: %d rows, %v; want 5", len(all), err)
	}
	// 1,000 bytes a row: 2,999 bytes hold the first two rows with text, 3,000 the first three.
	for maxBytes, want := range map[int64][]int64{2999: {0, 2}, 3000: {0, 2, 3}, 999: nil} {
		rows, err := st.SampleRequests(ctx, "p1", jobID, 100, maxBytes)
		var seqs []int64
		for _, r := range rows {
			seqs = append(seqs, r.Seq)
		}
		if err != nil || !slices.Equal(seqs, want) {
			t.Errorf("at most %d bytes: rows %v, %v; want %v", maxBytes, seqs, err, want)
		}
	}

	for name, call := range map[string]func() ([]core.BatchRow, error){
		"another project": func() ([]core.BatchRow, error) { return st.SampleRequests(ctx, "p2", jobID, 100, 1<<20) },
		"a bad job id":    func() ([]core.BatchRow, error) { return st.SampleRequests(ctx, "p1", "not-a-uuid", 100, 1<<20) },
		"an unknown job":  func() ([]core.BatchRow, error) { return st.SampleRequests(ctx, "p1", core.NewID(), 100, 1<<20) },
		"limit 0":         func() ([]core.BatchRow, error) { return st.SampleRequests(ctx, "p1", jobID, 0, 1<<20) },
	} {
		if rows, err := call(); err != nil || len(rows) != 0 {
			t.Errorf("%s: %d rows, %v; want none", name, len(rows), err)
		}
	}
}
