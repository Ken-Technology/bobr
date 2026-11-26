// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// BatchRowRef finds a row of a job by its custom_id, pins the project, and tells a row that was never in
// the job from one whose job's results expired.
func TestBatchRowRef(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	jobID, rowID, otherRow := core.NewID(), core.NewID(), core.NewID()
	exec(`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind)
		VALUES ($1, 'p1', 'support.reply', 'completed', '{"operation":"support.reply"}', 'k1', 'key')`, jobID)
	exec(`INSERT INTO batch_rows (job_id, seq, id, custom_id, state) VALUES ($1, 0, $2, 'a/b c', 'succeeded'), ($1, 1, $3, 'd', 'failed')`,
		jobID, rowID, otherRow)

	id, state, expired, err := st.BatchRowRef(ctx, "p1", jobID, "a/b c")
	if err != nil || id != rowID || state != "succeeded" || expired {
		t.Fatalf("found: %q %q %v %v, want %q succeeded", id, state, expired, err, rowID)
	}
	if id, state, _, err = st.BatchRowRef(ctx, "p1", jobID, "d"); err != nil || id != otherRow || state != "failed" {
		t.Fatalf("the second row: %q %q %v", id, state, err)
	}

	// Another project's job is not found, and nothing says its results expired.
	if _, _, expired, err = st.BatchRowRef(ctx, "p2", jobID, "a/b c"); !errors.Is(err, core.ErrNotFound) || expired {
		t.Fatalf("another project: expired %v, %v; want not found", expired, err)
	}
	// An id that is no UUID is not found, not a database error.
	if _, _, _, err = st.BatchRowRef(ctx, "p1", "not-a-uuid", "a/b c"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a bad job id: %v, want not found", err)
	}
	// An unknown custom_id of a job whose results are kept is not found, not expired.
	if _, _, expired, err = st.BatchRowRef(ctx, "p1", jobID, "zzz"); !errors.Is(err, core.ErrNotFound) || expired {
		t.Fatalf("unknown custom_id: expired %v, %v; want not found, not expired", expired, err)
	}

	// Results that expire later: a missing row is still not expired.
	exec(`UPDATE batch_jobs SET results_expire_at = now() + interval '1 day' WHERE id = $1`, jobID)
	if _, _, expired, err = st.BatchRowRef(ctx, "p1", jobID, "zzz"); !errors.Is(err, core.ErrNotFound) || expired {
		t.Fatalf("results not expired yet: expired %v, %v", expired, err)
	}

	// The job's results expired and its rows were deleted: not found, expired.
	exec(`DELETE FROM batch_rows WHERE job_id = $1`, jobID)
	exec(`UPDATE batch_jobs SET results_expire_at = now() - interval '1 hour' WHERE id = $1`, jobID)
	if _, _, expired, err = st.BatchRowRef(ctx, "p1", jobID, "a/b c"); !errors.Is(err, core.ErrNotFound) || !expired {
		t.Fatalf("expired: expired %v, %v; want not found and expired", expired, err)
	}
	// Still another project's job: not expired, since it is not found at all.
	if _, _, expired, err = st.BatchRowRef(ctx, "p2", jobID, "a/b c"); !errors.Is(err, core.ErrNotFound) || expired {
		t.Fatalf("another project after expiry: expired %v, %v", expired, err)
	}
}
