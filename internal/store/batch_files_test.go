// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// fileOf is an input file of project p1 by key creator naming jobID.
func fileOf(creator, jobID string) core.BatchFileRow {
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	return core.BatchFileRow{ID: "file-" + core.NewID(), Project: "p1", CreatedBy: creator, CreatedByKind: "key", Purpose: "batch",
		Filename: "rows.jsonl", Bytes: 1234, JobID: jobID, CreatedAt: at, ExpiresAt: at.AddDate(0, 0, 30)}
}

func putFile(t *testing.T, st *store.PG, f core.BatchFileRow) {
	t.Helper()
	if err := st.PutBatchFile(context.Background(), f); err != nil {
		t.Fatal(err)
	}
}

func countWhere(t *testing.T, st *store.PG, query string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// A stored file reads back field for field by its id and by its job; another project holds neither.
func TestPutBatchFile(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a"))
	f := fileOf("ci", job.ID)
	putFile(t, st, f)

	got, err := st.GetBatchFile(ctx, "p1", f.ID)
	if err != nil || *got != f {
		t.Fatalf("GetBatchFile: %+v %v, want %+v", got, err, f)
	}
	got, err = st.BatchFileByJob(ctx, "p1", job.ID)
	if err != nil || *got != f {
		t.Fatalf("BatchFileByJob: %+v %v, want %+v", got, err, f)
	}
	if _, err := st.GetBatchFile(ctx, "p2", f.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetBatchFile of p2: %v", err)
	}
	if _, err := st.BatchFileByJob(ctx, "p2", job.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("BatchFileByJob of p2: %v", err)
	}
	if err := st.PutBatchFile(ctx, f); !errors.Is(err, core.ErrExists) {
		t.Fatalf("a second put: %v", err)
	}
}

// Deleting a draft takes its rows, events and file with it; a running job answers ErrConflict and keeps them all;
// an unknown job is ErrNotFound.
func TestDeleteDraftJob(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	draft := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a", "b", "c"))
	if err := st.AddBatchEvent(ctx, core.BatchEvent{JobID: draft.ID, Kind: "created"}); err != nil {
		t.Fatal(err)
	}
	f := fileOf("ci", draft.ID)
	putFile(t, st, f)

	running := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a", "b"))
	setJobState(t, st, running.ID, core.JobRunning, false)
	g := fileOf("ci", running.ID)
	putFile(t, st, g)

	if err := st.DeleteDraftJob(ctx, "p2", draft.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("delete under p2: %v", err)
	}
	if err := st.DeleteDraftJob(ctx, "p1", draft.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetBatchJob(ctx, "p1", draft.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the draft after the delete: %v", err)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM batch_rows WHERE job_id = $1`:   0,
		`SELECT count(*) FROM batch_events WHERE job_id = $1`: 0,
		`SELECT count(*) FROM batch_files WHERE job_id = $1`:  0,
	} {
		if n := countWhere(t, st, q, draft.ID); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
	if _, err := st.GetBatchFile(ctx, "p1", f.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the draft's file after the delete: %v", err)
	}

	if err := st.DeleteDraftJob(ctx, "p1", running.ID); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("delete of a running job: %v", err)
	}
	if n := countRows(t, st, running.ID); n != 2 {
		t.Fatalf("the running job keeps %d rows, want 2", n)
	}
	if _, err := st.GetBatchFile(ctx, "p1", g.ID); err != nil {
		t.Fatalf("the running job's file: %v", err)
	}
	if err := st.DeleteDraftJob(ctx, "p1", core.NewID()); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("delete of an unknown job: %v", err)
	}
	if err := st.DeleteDraftJob(ctx, "p1", "not-a-uuid"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("delete of a malformed id: %v", err)
	}
}

// An update writes a draft's operation, spec, deadline and sensitivity, and marks its rows sensitive; an update from a
// stale read, or of a running job, answers ErrConflict and changes nothing.
func TestUpdateDraftJob(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	draft := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a", "b", "c"))
	deadline := time.Now().UTC().Add(6 * time.Hour).Truncate(time.Microsecond)
	upd := *draft
	upd.Operation, upd.Spec, upd.DeadlineAt, upd.Sensitive = "support.other", core.BatchJobSpec{Operation: "support.other", Within: "6h"}, &deadline, true
	if err := st.UpdateDraftJob(ctx, "p1", *draft, upd); err != nil {
		t.Fatal(err)
	}
	wantFirst := func(what string) *core.BatchJob {
		t.Helper()
		got, err := st.GetBatchJob(ctx, "p1", draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Operation != "support.other" || got.Spec.Operation != "support.other" || got.Spec.Within != "6h" || !got.Sensitive ||
			got.DeadlineAt == nil || !got.DeadlineAt.Equal(deadline) || got.State != core.JobDraft {
			t.Fatalf("%s: the draft %+v", what, got)
		}
		return got
	}
	first := wantFirst("the updated draft")
	if n := countWhere(t, st, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive`, draft.ID); n != 3 {
		t.Fatalf("%d sensitive rows, want 3", n)
	}

	// Two creates read the draft, and the first wrote: the second's write, from what it read, changes nothing,
	// whether the operation moved or only the deadline did.
	sameOp := *draft
	sameOp.Operation = "support.other"
	for _, read := range []core.BatchJob{*draft, sameOp} {
		late := *draft
		late.Operation, late.Spec, late.Sensitive = read.Operation, core.BatchJobSpec{Operation: read.Operation, Within: "2h"}, false
		if err := st.UpdateDraftJob(ctx, "p1", read, late); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("an update read as %s with no deadline: %v", read.Operation, err)
		}
		wantFirst("after a stale update")
	}
	// Read again, it goes through.
	upd = *first
	upd.Spec.Within = "7h"
	if err := st.UpdateDraftJob(ctx, "p1", *first, upd); err != nil {
		t.Fatalf("an update from a fresh read: %v", err)
	}

	running := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a"))
	setJobState(t, st, running.ID, core.JobRunning, false)
	upd = *running
	upd.Operation, upd.Sensitive = "support.other", true
	if err := st.UpdateDraftJob(ctx, "p1", *running, upd); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("update of a running job: %v", err)
	}
	got, err := st.GetBatchJob(ctx, "p1", running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Operation != "support.reply" || got.Sensitive {
		t.Fatalf("the running job changed: %+v", got)
	}
	if n := countWhere(t, st, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive`, running.ID); n != 0 {
		t.Fatalf("%d rows of the running job turned sensitive", n)
	}
	upd.ID = core.NewID()
	if err := st.UpdateDraftJob(ctx, "p1", *running, upd); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("update of an unknown job: %v", err)
	}
}

// The list holds the project's started OpenAI jobs, newest first; the creator filter, after and limit narrow it.
// Each job comes with its newest file and, when completed, whether a row of it expired.
func TestListOpenAIJobs(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	mk := func(project, creator, source string, state core.BatchJobState) string {
		j := newJob(creator, "support.reply")
		j.Project, j.Source = project, source
		out := createJob(t, st, j, "", rowsOf("a"))
		if state != core.JobDraft {
			setJobState(t, st, out.ID, state, false)
		}
		return out.ID
	}
	mk("p1", "ci", core.JobSourceNative, core.JobRunning)
	mk("p1", "ci", core.JobSourceOpenAI, core.JobDraft)
	older := mk("p1", "ci", core.JobSourceOpenAI, core.JobRunning)
	newer := mk("p1", "other", core.JobSourceOpenAI, core.JobRunning)
	mk("p2", "ci", core.JobSourceOpenAI, core.JobRunning)

	ids := func(jobs []core.OpenAIJob, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, j := range jobs {
			if j.Job.Source != core.JobSourceOpenAI || j.Job.Project != "p1" {
				t.Errorf("listed %+v", j)
			}
			out = append(out, j.Job.ID)
		}
		return out
	}
	same := func(what string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", what, got, want)
			return
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: %v, want %v", what, got, want)
				return
			}
		}
	}
	same("all", ids(st.ListOpenAIJobs(ctx, "p1", "", "", "", 10)), newer, older)
	same("by ci", ids(st.ListOpenAIJobs(ctx, "p1", "ci", "key", "", 10)), older)
	same("after the first", ids(st.ListOpenAIJobs(ctx, "p1", "", "", newer, 10)), older)
	same("limit 1", ids(st.ListOpenAIJobs(ctx, "p1", "", "", "", 1)), newer)
	if _, err := st.ListOpenAIJobs(ctx, "p1", "", "", "batch_x", 10); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a malformed after: %v", err)
	}

	// The input file is the newest naming the job, as BatchFileByJob answers; expired holds only for a completed
	// job with a row failed expired.
	first, second := fileOf("ci", older), fileOf("ci", older)
	second.CreatedAt = first.CreatedAt.Add(time.Minute)
	putFile(t, st, first)
	putFile(t, st, second)
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_rows SET state = 'failed', error_kind = 'expired' WHERE job_id IN ($1, $2)`,
		older, newer); err != nil {
		t.Fatal(err)
	}
	setJobState(t, st, older, core.JobCompleted, false) // newer stays running: its expired row does not count yet
	all, err := st.ListOpenAIJobs(ctx, "p1", "", "", "", 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("list: %+v %v", all, err)
	}
	if all[0].Job.ID != newer || all[0].InputFileID != "" || all[0].Expired ||
		all[1].Job.ID != older || all[1].InputFileID != second.ID || !all[1].Expired {
		t.Fatalf("listed %s %q %v and %s %q %v, want %s \"\" false and %s %q true", all[0].Job.ID, all[0].InputFileID,
			all[0].Expired, all[1].Job.ID, all[1].InputFileID, all[1].Expired, newer, older, second.ID)
	}
}

// A file row deletes once; the second delete is ErrNotFound.
func TestDeleteBatchFile(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a"))
	f := fileOf("ci", job.ID)
	putFile(t, st, f)
	if err := st.DeleteBatchFile(ctx, "p2", f.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("delete under p2: %v", err)
	}
	if err := st.DeleteBatchFile(ctx, "p1", f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetBatchFile(ctx, "p1", f.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the file after the delete: %v", err)
	}
	if err := st.DeleteBatchFile(ctx, "p1", f.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a second delete: %v", err)
	}
	if n := countRows(t, st, job.ID); n != 1 {
		t.Fatalf("the job keeps %d rows, want 1", n)
	}
}

// A row failed with kind expired is found; rows failed with another kind are not, nor a job of another project.
func TestJobHasExpiredRows(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	fail := func(jobID string, kind core.ErrorKind) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, `UPDATE batch_rows SET state = 'failed', error_kind = $2 WHERE job_id = $1 AND seq = 0`,
			jobID, string(kind)); err != nil {
			t.Fatal(err)
		}
	}
	expired := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a", "b"))
	fail(expired.ID, core.ErrExpired)
	budget := createJob(t, st, newJob("ci", "support.reply"), "", rowsOf("a", "b"))
	fail(budget.ID, core.ErrBudget)

	for _, c := range []struct {
		project, job string
		want         bool
	}{{"p1", expired.ID, true}, {"p1", budget.ID, false}, {"p2", expired.ID, false}, {"p1", "nope", false}} {
		got, err := st.JobHasExpiredRows(ctx, c.project, c.job)
		if err != nil || got != c.want {
			t.Errorf("%s %s: %v %v, want %v", c.project, c.job, got, err, c.want)
		}
	}
}
