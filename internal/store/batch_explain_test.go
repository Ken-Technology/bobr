// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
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
	// An unknown custom_id of a job whose results are kept is not found, not expired, in explain's words.
	if _, _, expired, err = st.BatchRowRef(ctx, "p1", jobID, "zzz"); !errors.Is(err, core.ErrNotFound) || expired ||
		err.Error() != "row zzz is not in job "+jobID {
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

// FirstBatchEvents and FirstChunks read a job's oldest events and chunks up to the limit, in the order
// ListBatchEvents and ListChunks answer them, every one at limit 0, and none of another project's job.
func TestFirstEventsAndChunks(t *testing.T) {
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
		VALUES ($1, 'p1', 'support.reply', 'completed', '{"operation":"support.reply"}', 'k1', 'key')`, jobID)
	kinds := []string{"created", "started", "planned", "submitted", "completed"}
	for _, k := range kinds {
		if err := st.AddBatchEvent(ctx, core.BatchEvent{JobID: jobID, Kind: k}); err != nil {
			t.Fatal(err)
		}
	}
	var chunkIDs []string
	for i := range 4 {
		id := core.NewID()
		chunkIDs = append(chunkIDs, id)
		exec(`INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state, created_at)
			VALUES ($1, $2, 'p1', 'sync', 'small-1', 'fake-a', 'small-1', 'ended', now() - make_interval(hours => $3))`, id, jobID, 4-i)
	}
	eventKinds := func(es []core.BatchEvent) []string {
		out := make([]string, len(es))
		for i, e := range es {
			out[i] = e.Kind
		}
		return out
	}
	chunkIDsOf := func(cs []core.BatchChunk) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.ID
		}
		return out
	}

	if es, err := st.FirstBatchEvents(ctx, "p1", jobID, 3); err != nil || !slices.Equal(eventKinds(es), kinds[:3]) {
		t.Fatalf("3 events: %v %v, want %v", eventKinds(es), err, kinds[:3])
	}
	if es, err := st.FirstBatchEvents(ctx, "p1", jobID, 0); err != nil || !slices.Equal(eventKinds(es), kinds) {
		t.Fatalf("every event: %v %v", eventKinds(es), err)
	}
	if cs, err := st.FirstChunks(ctx, "p1", jobID, 2); err != nil || !slices.Equal(chunkIDsOf(cs), chunkIDs[:2]) {
		t.Fatalf("2 chunks: %v %v, want the oldest %v", chunkIDsOf(cs), err, chunkIDs[:2])
	}
	all, err := st.ListChunks(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if cs, err := st.FirstChunks(ctx, "p1", jobID, 0); err != nil || !slices.Equal(chunkIDsOf(cs), chunkIDsOf(all)) || !slices.Equal(chunkIDsOf(cs), chunkIDs) {
		t.Fatalf("every chunk: %v %v, want %v as ListChunks", chunkIDsOf(cs), err, chunkIDs)
	}

	// Another project's job, and an id that is no UUID, have none.
	if es, err := st.FirstBatchEvents(ctx, "p2", jobID, 3); err != nil || len(es) != 0 {
		t.Fatalf("another project's events: %d %v", len(es), err)
	}
	if cs, err := st.FirstChunks(ctx, "p2", jobID, 3); err != nil || len(cs) != 0 {
		t.Fatalf("another project's chunks: %d %v", len(cs), err)
	}
	if cs, err := st.FirstChunks(ctx, "p1", "not-a-uuid", 3); err != nil || len(cs) != 0 {
		t.Fatalf("a bad job id: %d %v", len(cs), err)
	}
}
