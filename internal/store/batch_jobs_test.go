// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// batchStore is a migrated store with projects p1 and p2.
func batchStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	for _, p := range []string{"p1", "p2"} {
		if _, err := st.CreateProject(context.Background(), p, adminKey(p), "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// newJob is a draft of operation op in project p1 by key creator.
func newJob(creator, op string) core.BatchJob {
	return core.BatchJob{ID: core.NewID(), Project: "p1", Operation: op, State: core.JobDraft, Source: core.JobSourceNative,
		Spec: core.BatchJobSpec{Operation: op}, Open: true, CreatedBy: creator, CreatedByKind: "key"}
}

// rowsOf is one row per custom id, each of 10 bytes of stand-in sealed text.
func rowsOf(customIDs ...string) []core.BatchRow {
	out := make([]core.BatchRow, len(customIDs))
	for i, id := range customIDs {
		out[i] = core.BatchRow{ID: core.NewID(), CustomID: id, Bytes: 10, EstInputTokens: 2, Request: []byte(fmt.Sprintf("sealed-%-3s", id))}
	}
	return out
}

func createJob(t *testing.T, st *store.PG, job core.BatchJob, key string, rows []core.BatchRow) *core.BatchJob {
	t.Helper()
	out, existing, err := st.CreateBatchJob(context.Background(), job, key, rows, core.BatchCaps{})
	if err != nil || existing {
		t.Fatalf("create: existing %v, %v", existing, err)
	}
	return out
}

func setJobState(t *testing.T, st *store.PG, jobID string, state core.BatchJobState, open bool) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `UPDATE batch_jobs SET state = $2, open = $3 WHERE id = $1`, jobID, string(state), open); err != nil {
		t.Fatal(err)
	}
}

func jobSeqs(t *testing.T, st *store.PG, jobID string) []int64 {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT seq FROM batch_rows WHERE job_id = $1 ORDER BY seq`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func countRows(t *testing.T, st *store.PG, jobID string) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM batch_rows WHERE job_id = $1`, jobID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// One creator's repeated create with the same key gives the first job and adds none of its rows; another
// creator's same key, and no key, give new jobs.
func TestCreateBatchJobIdempotencyKey(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)

	first, existing, err := st.CreateBatchJob(ctx, newJob("app", "support.reply"), "k1", rowsOf("a", "b"), core.BatchCaps{})
	if err != nil || existing {
		t.Fatalf("first create: existing %v, %v", existing, err)
	}
	if first.State != core.JobDraft || !first.Open || first.Counts.Total != 2 || first.Counts.Queued != 2 || first.Bytes != 20 {
		t.Fatalf("first job: %+v", first)
	}
	again, existing, err := st.CreateBatchJob(ctx, newJob("app", "support.reply"), "k1", rowsOf("c", "d", "e"), core.BatchCaps{})
	if err != nil || !existing || again.ID != first.ID {
		t.Fatalf("repeat: existing %v, id %s (first %s), %v", existing, again.ID, first.ID, err)
	}
	if n := countRows(t, st, first.ID); n != 2 || again.Counts.Total != 2 {
		t.Fatalf("the repeat added rows: %d stored, total %d", n, again.Counts.Total)
	}
	byKey, err := st.GetBatchJobByKey(ctx, "p1", "key", "app", "k1")
	if err != nil || byKey.ID != first.ID {
		t.Fatalf("by key: %v %v", byKey, err)
	}
	if _, err := st.GetBatchJobByKey(ctx, "p1", "key", "other", "k1"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another creator's key: %v, want not found", err)
	}

	other, existing, err := st.CreateBatchJob(ctx, newJob("other", "support.reply"), "k1", nil, core.BatchCaps{})
	if err != nil || existing || other.ID == first.ID {
		t.Fatalf("another creator's key: existing %v, %v", existing, err)
	}
	ids := map[string]bool{first.ID: true, other.ID: true}
	for range 2 {
		j, existing, err := st.CreateBatchJob(ctx, newJob("app", "support.reply"), "", nil, core.BatchCaps{})
		if err != nil || existing || ids[j.ID] {
			t.Fatalf("no key: existing %v, %v", existing, err)
		}
		ids[j.ID] = true
	}
}

// An add skips custom ids already in the job and repeats in the request (the first wins), and numbers the rest
// with no gap after the job's rows.
func TestAddBatchRowsSkipsAndNumbers(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "", rowsOf("a", "b"))

	in := rowsOf("b", "c", "c", "d")
	in[1].Bytes, in[2].Bytes = 7, 99 // the first c wins
	added, skipped, err := st.AddBatchRows(ctx, "p1", job.ID, in, core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{})
	if err != nil || added != 2 || skipped != 2 {
		t.Fatalf("add: added %d skipped %d, %v; want 2 and 2", added, skipped, err)
	}
	if got := jobSeqs(t, st, job.ID); !slices.Equal(got, []int64{0, 1, 2, 3}) {
		t.Fatalf("seqs %v, want 0 to 3", got)
	}
	var c string
	if err := st.Pool().QueryRow(ctx, `SELECT custom_id FROM batch_rows WHERE job_id = $1 AND bytes = 7`, job.ID).Scan(&c); err != nil || c != "c" {
		t.Fatalf("the first c did not win: %q %v", c, err)
	}
	got, err := st.GetBatchJob(ctx, "p1", job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Counts.Total != 4 || got.Counts.Queued != 4 || got.Bytes != 10+10+7+10 {
		t.Fatalf("job counts %+v bytes %d", got.Counts, got.Bytes)
	}
}

// Only a draft or a running open job takes rows.
// A row's privacy is stored and read back; a row without one reads "".
func TestBatchRowPrivacyStored(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "", nil)
	rows := rowsOf("a", "b")
	rows[0].Privacy = "zdr, region=eu"
	if _, _, err := st.AddBatchRows(ctx, "p1", job.ID, rows, core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{}); err != nil {
		t.Fatal(err)
	}
	got, err := st.QueuedRows(ctx, job.ID, 10)
	if err != nil || len(got) != 2 || got[0].Privacy != "zdr, region=eu" || got[1].Privacy != "" {
		t.Fatalf("rows %+v, %v", got, err)
	}
}

func TestAddBatchRowsStateRule(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	for _, c := range []struct {
		state core.BatchJobState
		open  bool
		msg   string
	}{
		{core.JobRunning, false, "it is closed"},
		{core.JobCanceling, true, "it is canceling"},
		{core.JobCompleted, false, "it is completed"},
	} {
		job := createJob(t, st, newJob("app", "support.reply"), "", nil)
		setJobState(t, st, job.ID, c.state, c.open)
		_, _, err := st.AddBatchRows(ctx, "p1", job.ID, rowsOf("a"), core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{})
		want := "batch job " + job.ID + " takes no more rows: " + c.msg
		if !errors.Is(err, core.ErrConflict) || err.Error() != want {
			t.Errorf("%s open %v: %v, want conflict %q", c.state, c.open, err, want)
		}
		if n := countRows(t, st, job.ID); n != 0 {
			t.Errorf("%s: %d rows stored", c.state, n)
		}
	}
	job := createJob(t, st, newJob("app", "support.reply"), "", nil)
	setJobState(t, st, job.ID, core.JobRunning, true)
	if added, _, err := st.AddBatchRows(ctx, "p1", job.ID, rowsOf("a"), core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{}); err != nil || added != 1 {
		t.Fatalf("a running open job: added %d, %v", added, err)
	}
}

// An add past the job's row or byte cap stores nothing.
func TestAddBatchRowsCaps(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "", rowsOf("a", "b"))
	_, _, err := st.AddBatchRows(ctx, "p1", job.ID, rowsOf("c", "d"), 3, core.BatchMaxJobBytes, core.BatchCaps{})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "a job holds at most 3 rows and 2147483648 bytes of request text; this add would make 4 rows and 40 bytes" {
		t.Fatalf("row cap: %v", err)
	}
	_, _, err = st.AddBatchRows(ctx, "p1", job.ID, rowsOf("c", "d", "e", "f", "g", "h", "i", "j", "k"), core.BatchMaxJobRows, 100, core.BatchCaps{})
	if !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("byte cap: %v", err)
	}
	got, err := st.GetBatchJob(ctx, "p1", job.ID)
	if err != nil || countRows(t, st, job.ID) != 2 || got.Counts.Total != 2 || got.Bytes != 20 {
		t.Fatalf("a refused add stored rows: %+v %v", got, err)
	}
	// Exactly at the caps is allowed.
	if added, _, err := st.AddBatchRows(ctx, "p1", job.ID, rowsOf("c"), 3, 30, core.BatchCaps{}); err != nil || added != 1 {
		t.Fatalf("an add to the cap: %d %v", added, err)
	}
}

// Two adds at once on one job never share a sequence number: the job's row lock orders them.
func TestAddBatchRowsConcurrent(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "", nil)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for w := range 2 {
		ids := make([]string, 50)
		for i := range ids {
			ids[i] = fmt.Sprintf("w%d-%d", w, i)
		}
		wg.Go(func() {
			_, _, errs[w] = st.AddBatchRows(ctx, "p1", job.ID, rowsOf(ids...), core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{})
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	seqs := jobSeqs(t, st, job.ID)
	if len(seqs) != 100 || seqs[0] != 0 || seqs[99] != 99 {
		t.Fatalf("seqs: %d rows, %v", len(seqs), seqs)
	}
	got, err := st.GetBatchJob(ctx, "p1", job.ID)
	if err != nil || got.Counts.Total != 100 || got.Counts.Queued != 100 {
		t.Fatalf("counts %+v %v", got.Counts, err)
	}
}

// Two moves from one state at once: exactly one wins, and the job holds the winner's state.
func TestMoveBatchJobCompareAndSet(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	for range 5 {
		job := createJob(t, st, newJob("app", "support.reply"), "", nil)
		var wg sync.WaitGroup
		results := make([]*core.BatchJob, 2)
		errs := make([]error, 2)
		for i, to := range []core.BatchJobState{core.JobRunning, core.JobCanceled} {
			wg.Go(func() { results[i], errs[i] = st.MoveBatchJob(ctx, "p1", job.ID, core.JobDraft, to, core.JobMove{}) })
		}
		wg.Wait()
		won := -1
		for i, err := range errs {
			switch {
			case err == nil:
				if won >= 0 {
					t.Fatal("both moves won")
				}
				won = i
			case !errors.Is(err, core.ErrConflict):
				t.Fatalf("the losing move: %v, want conflict", err)
			}
		}
		if won < 0 {
			t.Fatalf("no move won: %v", errs)
		}
		lost := errs[1-won]
		want := fmt.Sprintf("batch job %s is %s, not draft", job.ID, results[won].State)
		if lost.Error() != want {
			t.Fatalf("the losing move says %q, want %q", lost, want)
		}
		got, err := st.GetBatchJob(ctx, "p1", job.ID)
		if err != nil || got.State != results[won].State {
			t.Fatalf("the job is %v, the winner moved it to %s (%v)", got.State, results[won].State, err)
		}
	}
}

// A move to canceling or canceled ends the job's open unless the move sets it; other moves leave it.
func TestMoveBatchJobCancelEndsOpen(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	draft := createJob(t, st, newJob("app", "support.reply"), "", nil)
	if got, err := st.MoveBatchJob(ctx, "p1", draft.ID, core.JobDraft, core.JobCanceled, core.JobMove{}); err != nil || got.Open {
		t.Fatalf("draft to canceled: %+v %v", got, err)
	}
	running := createJob(t, st, newJob("app", "support.reply"), "", nil)
	setJobState(t, st, running.ID, core.JobRunning, true)
	if got, err := st.MoveBatchJob(ctx, "p1", running.ID, core.JobRunning, core.JobRunning, core.JobMove{}); err != nil || !got.Open {
		t.Fatalf("running to running: %+v %v", got, err)
	}
	if got, err := st.MoveBatchJob(ctx, "p1", running.ID, core.JobRunning, core.JobCanceling, core.JobMove{}); err != nil || got.Open {
		t.Fatalf("running to canceling: %+v %v", got, err)
	}
	open := true
	kept := createJob(t, st, newJob("app", "support.reply"), "", nil)
	if got, err := st.MoveBatchJob(ctx, "p1", kept.ID, core.JobDraft, core.JobCanceled, core.JobMove{Open: &open}); err != nil || !got.Open {
		t.Fatalf("a cancel move that sets open: %+v %v", got, err)
	}
}

// A move with CancelRows and DropText cancels every queued row and deletes every request in the same move.
func TestMoveBatchJobCancelRowsAndDropText(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "", rowsOf("a", "b", "c"))
	now := time.Now().UTC().Truncate(time.Millisecond)
	reason := "batch_refused"
	moved, err := st.MoveBatchJob(ctx, "p1", job.ID, core.JobDraft, core.JobCanceled,
		core.JobMove{CancelRows: true, DropText: true, CancelReason: &reason, EndedAt: &now, ResultsExpireAt: &now})
	if err != nil {
		t.Fatal(err)
	}
	if moved.State != core.JobCanceled || moved.Counts.Canceled != 3 || moved.Counts.Queued != 0 || moved.Counts.Total != 3 ||
		moved.Bytes != 0 || moved.CancelReason != reason || moved.EndedAt == nil || !moved.EndedAt.Equal(now) {
		t.Fatalf("moved job %+v", moved)
	}
	var canceled, withText int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = 'canceled' AND error_kind = 'canceled'
			AND error_message = 'the job was canceled'), count(*) FILTER (WHERE request IS NOT NULL)
		FROM batch_rows WHERE job_id = $1`, job.ID).Scan(&canceled, &withText); err != nil {
		t.Fatal(err)
	}
	if canceled != 3 || withText != 0 {
		t.Fatalf("rows canceled %d, with text %d", canceled, withText)
	}
}

// setSucceeded marks a job's rows succeeded with a stand-in sealed result each.
func setSucceeded(t *testing.T, st *store.PG, jobID string) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `UPDATE batch_rows SET state = 'succeeded', result = convert_to('answer-' || custom_id, 'UTF8')
		WHERE job_id = $1`, jobID); err != nil {
		t.Fatal(err)
	}
}

// A sensitive row's text is served once: the read that answers it deletes its request and result, and the
// next read answers it with no text. A queued sensitive row's text is never deleted by a read. A security rule.
func TestBatchResultsSensitiveOnce(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	rows := rowsOf("s1", "s2", "plain")
	rows[0].Sensitive, rows[1].Sensitive = true, true
	job := createJob(t, st, newJob("app", "support.reply"), "", rows)
	setSucceeded(t, st, job.ID)

	first, _, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{}, nil)
	if err != nil || len(first) != 3 {
		t.Fatalf("first read: %d rows, %v", len(first), err)
	}
	for _, r := range first {
		if !bytes.Equal(r.Result, []byte("answer-"+r.CustomID)) || r.Request == nil {
			t.Errorf("first read of %s: result %q, request %q", r.CustomID, r.Result, r.Request)
		}
	}
	var withText int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive
		AND (request IS NOT NULL OR result IS NOT NULL)`, job.ID).Scan(&withText); err != nil || withText != 0 {
		t.Fatalf("after the first read %d sensitive rows hold text (%v)", withText, err)
	}
	var plainReq, plainRes []byte
	if err := st.Pool().QueryRow(ctx, `SELECT request, result FROM batch_rows WHERE job_id = $1 AND custom_id = 'plain'`, job.ID).
		Scan(&plainReq, &plainRes); err != nil || plainReq == nil || plainRes == nil {
		t.Fatalf("the other row lost its text: %v", err)
	}

	second, _, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{}, nil)
	if err != nil || len(second) != 3 {
		t.Fatalf("second read: %d rows, %v", len(second), err)
	}
	for _, r := range second {
		switch {
		case r.Sensitive && (r.Result != nil || r.Request != nil):
			t.Errorf("second read of %s still answers text", r.CustomID)
		case !r.Sensitive && r.Result == nil:
			t.Errorf("second read of %s lost its result", r.CustomID)
		}
	}

	// A queued sensitive row read with State queued keeps its text.
	q := rowsOf("q1")
	q[0].Sensitive = true
	job2 := createJob(t, st, newJob("app", "support.reply"), "", q)
	got, _, err := st.BatchResults(ctx, "p1", job2.ID, core.ResultFilter{State: core.RowQueued}, nil)
	if err != nil || len(got) != 1 || got[0].Request == nil {
		t.Fatalf("queued read: %+v %v", got, err)
	}
	var req []byte
	if err := st.Pool().QueryRow(ctx, `SELECT request FROM batch_rows WHERE job_id = $1`, job2.ID).Scan(&req); err != nil || req == nil {
		t.Fatalf("a queued read deleted the text: %v", err)
	}
}

// A read whose open fails deletes no sensitive text and frees no bytes; the read that answers the rows takes the
// bytes of each request it deletes off the job, once, and a row whose request was dropped before counts nothing.
// A security and money rule.
func TestBatchResultsOpenAndBytes(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	rows := rowsOf("s1", "s2", "s3", "plain")
	rows[0].Sensitive, rows[1].Sensitive, rows[2].Sensitive = true, true, true
	job := createJob(t, st, newJob("app", "support.reply"), "", rows)
	setSucceeded(t, st, job.ID)
	// s3's request was dropped earlier, its bytes with it, as a row move with DropText does.
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_rows SET request = NULL WHERE job_id = $1 AND custom_id = 's3'`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_jobs SET bytes = bytes - 10 WHERE id = $1`, job.ID); err != nil {
		t.Fatal(err)
	}
	bytesOf := func() int64 {
		t.Helper()
		got, err := st.GetBatchJob(ctx, "p1", job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Bytes
	}

	bad := errors.New("does not open")
	var opened []string
	_, _, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{}, func(r core.BatchRow) error {
		opened = append(opened, r.CustomID)
		if r.CustomID == "s2" {
			return bad
		}
		return nil
	})
	if !errors.Is(err, bad) || !slices.Equal(opened, []string{"s1", "s2"}) {
		t.Fatalf("a read whose open fails: opened %v, %v", opened, err)
	}
	var withText int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND result IS NOT NULL`, job.ID).
		Scan(&withText); err != nil || withText != 4 {
		t.Fatalf("the failed read deleted text: %d of 4 rows keep a result (%v)", withText, err)
	}
	if b := bytesOf(); b != 30 {
		t.Fatalf("the failed read changed the job's bytes to %d, want 30", b)
	}

	if _, _, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{}, func(core.BatchRow) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if b := bytesOf(); b != 10 {
		t.Fatalf("after the read the job holds %d bytes, want 10: plain's request only", b)
	}
	if _, stored, err := st.BatchUsage(ctx, "p1"); err != nil || stored != 10 {
		t.Fatalf("usage after the read: %d bytes, %v; want 10", stored, err)
	}
	if _, _, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{}, nil); err != nil || bytesOf() != 10 {
		t.Fatalf("a second read changed the bytes to %d (%v), want 10", bytesOf(), err)
	}
}

// Creates and adds at once never pass the project's caps together: the project's batch lock orders the checks
// and the writes. A repeat of a key is answered at the cap, and an add counts only the rows it keeps. A money rule.
func TestBatchCapsAtOnce(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	race := func(n int, do func(i int) error) []error {
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Go(func() { errs[i] = do(i) })
		}
		wg.Wait()
		return errs
	}
	won := func(errs []error) int {
		t.Helper()
		n := 0
		for _, err := range errs {
			switch {
			case err == nil:
				n++
			case !errors.Is(err, core.ErrConflict):
				t.Fatalf("a refused write: %v, want conflict", err)
			}
		}
		return n
	}

	jobs := core.BatchCaps{MaxRunningJobs: 1}
	errs := race(10, func(i int) error {
		_, _, err := st.CreateBatchJob(ctx, newJob(fmt.Sprintf("k%d", i), "support.reply"), "", nil, jobs)
		return err
	})
	if n := won(errs); n != 1 {
		t.Fatalf("%d of 10 creates at once passed max_running_jobs 1", n)
	}
	for _, err := range errs {
		if err != nil && err.Error() != "project p1 has 1 batch jobs in draft or running, the most batch.max_running_jobs allows" {
			t.Fatalf("the refusal: %v", err)
		}
	}
	keyed, existing, err := st.CreateBatchJob(ctx, newJob("app", "support.reply"), "k1", nil, core.BatchCaps{})
	if err != nil || existing {
		t.Fatal(err)
	}
	again, existing, err := st.CreateBatchJob(ctx, newJob("app", "support.reply"), "k1", nil, jobs)
	if err != nil || !existing || again.ID != keyed.ID {
		t.Fatalf("a repeat at the cap: %+v existing %v, %v", again, existing, err)
	}

	// p2 stores at most 30 bytes: three rows of 10.
	stored := core.BatchCaps{MaxStoredBytes: 30}
	p2 := func(creator string) core.BatchJob {
		j := newJob(creator, "support.reply")
		j.Project = "p2"
		return j
	}
	errs = race(5, func(i int) error {
		_, _, err := st.CreateBatchJob(ctx, p2(fmt.Sprintf("k%d", i)), "", rowsOf("a", "b"), stored)
		return err
	})
	if n := won(errs); n != 1 {
		t.Fatalf("%d of 5 creates of 20 bytes at once passed max_stored_bytes 30", n)
	}
	target, _, err := st.CreateBatchJob(ctx, p2("adds"), "", nil, stored)
	if err != nil {
		t.Fatal(err)
	}
	errs = race(5, func(i int) error {
		_, _, err := st.AddBatchRows(ctx, "p2", target.ID, rowsOf(fmt.Sprintf("r%d", i)), core.BatchMaxJobRows, core.BatchMaxJobBytes, stored)
		return err
	})
	if n := won(errs); n != 1 {
		t.Fatalf("%d of 5 adds of 10 bytes at once passed max_stored_bytes 30 with 20 stored", n)
	}
	// At the cap, a repeat is skipped, not refused; a new row is refused with the project's stored bytes.
	var winner string
	if err := st.Pool().QueryRow(ctx, `SELECT custom_id FROM batch_rows WHERE job_id = $1`, target.ID).Scan(&winner); err != nil {
		t.Fatal(err)
	}
	added, skipped, err := st.AddBatchRows(ctx, "p2", target.ID, rowsOf(winner, winner), core.BatchMaxJobRows, core.BatchMaxJobBytes, stored)
	if err != nil || added != 0 || skipped != 2 {
		t.Fatalf("a repeat at the cap: added %d, skipped %d, %v; want 0, 2 and no error", added, skipped, err)
	}
	_, _, err = st.AddBatchRows(ctx, "p2", target.ID, rowsOf("new"), core.BatchMaxJobRows, core.BatchMaxJobBytes, stored)
	if !errors.Is(err, core.ErrConflict) || err.Error() != "project p2 stores 30 bytes of batch row text; these rows would pass batch.max_stored_bytes (30)" {
		t.Fatalf("an add past the cap: %v", err)
	}
	if _, b, err := st.BatchUsage(ctx, "p2"); err != nil || b != 30 {
		t.Fatalf("p2 stores %d bytes (%v), want 30", b, err)
	}
}

// Results come in pages by sequence number with a cursor; without a state only terminal rows come.
func TestBatchResultsPages(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "", nil)
	ids := make([]string, 2500)
	for i := range ids {
		ids[i] = fmt.Sprintf("r%04d", i)
	}
	if _, _, err := st.AddBatchRows(ctx, "p1", job.ID, rowsOf(ids...), core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{}); err != nil {
		t.Fatal(err)
	}
	// 100 rows spread through the job stay queued; the other 2,400 succeed.
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_rows SET state = 'succeeded' WHERE job_id = $1 AND seq % 25 <> 7`, job.ID); err != nil {
		t.Fatal(err)
	}
	var sizes []int
	after, last := "", int64(-1)
	for {
		page, next, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{After: after}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page {
			if r.Seq <= last || r.State != core.RowSucceeded || r.AttemptLog == nil {
				t.Fatalf("row %d (%s) after %d", r.Seq, r.State, last)
			}
			last = r.Seq
		}
		sizes = append(sizes, len(page))
		if next == "" {
			break
		}
		after = next
	}
	if !slices.Equal(sizes, []int{1000, 1000, 400}) {
		t.Fatalf("pages %v, want 1000, 1000, 400", sizes)
	}
	queued, next, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{State: core.RowQueued}, nil)
	if err != nil || len(queued) != 100 || next != "" {
		t.Fatalf("queued: %d rows, next %q, %v", len(queued), next, err)
	}
	for _, bad := range []string{"x", "-1", "1.5"} {
		if _, _, err := st.BatchResults(ctx, "p1", job.ID, core.ResultFilter{After: bad}, nil); !errors.Is(err, core.ErrInvalid) ||
			err.Error() != "after must be a cursor from next_cursor" {
			t.Errorf("after %q: %v", bad, err)
		}
	}
}

// The job list filters by state, operation and creator, newest first, with a cursor.
func TestListBatchJobsFilters(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	a1 := createJob(t, st, newJob("a", "support.reply"), "", nil)
	b1 := createJob(t, st, newJob("b", "support.reply"), "", nil)
	a2 := createJob(t, st, newJob("a", "support.other"), "", nil)
	setJobState(t, st, b1.ID, core.JobRunning, true)

	ids := func(jobs []core.BatchJob) []string {
		out := []string{}
		for _, j := range jobs {
			out = append(out, j.ID)
		}
		return out
	}
	for name, c := range map[string]struct {
		f    core.JobFilter
		want []string
	}{
		"all":       {core.JobFilter{}, []string{a2.ID, b1.ID, a1.ID}},
		"state":     {core.JobFilter{State: core.JobDraft}, []string{a2.ID, a1.ID}},
		"operation": {core.JobFilter{Operation: "support.reply"}, []string{b1.ID, a1.ID}},
		"creator":   {core.JobFilter{CreatedBy: "a", CreatedByKind: "key"}, []string{a2.ID, a1.ID}},
		"kind":      {core.JobFilter{CreatedBy: "a", CreatedByKind: "user"}, []string{}},
	} {
		got, next, err := st.ListBatchJobs(ctx, "p1", c.f)
		if err != nil || !slices.Equal(ids(got), c.want) || next != "" {
			t.Errorf("%s: %v next %q %v, want %v", name, ids(got), next, err, c.want)
		}
	}
	var seen []string
	cursor := ""
	for {
		got, next, err := st.ListBatchJobs(ctx, "p1", core.JobFilter{Limit: 1, Cursor: cursor})
		if err != nil || len(got) > 1 {
			t.Fatalf("page: %v %v", ids(got), err)
		}
		seen = append(seen, ids(got)...)
		if next == "" {
			break
		}
		cursor = next
	}
	if !slices.Equal(seen, []string{a2.ID, b1.ID, a1.ID}) {
		t.Fatalf("pages of 1: %v", seen)
	}
	if _, _, err := st.ListBatchJobs(ctx, "p1", core.JobFilter{Cursor: "nope"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a bad cursor: %v", err)
	}
}

// Usage counts drafts and running jobs, and the bytes of every job.
func TestBatchUsage(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	createJob(t, st, newJob("a", "support.reply"), "", rowsOf("a"))
	running := createJob(t, st, newJob("a", "support.reply"), "", rowsOf("a", "b"))
	done := createJob(t, st, newJob("a", "support.reply"), "", rowsOf("a", "b", "c"))
	setJobState(t, st, running.ID, core.JobRunning, true)
	setJobState(t, st, done.ID, core.JobCompleted, false)
	active, stored, err := st.BatchUsage(ctx, "p1")
	if err != nil || active != 2 || stored != 60 {
		t.Fatalf("usage: active %d, stored %d, %v; want 2 and 60", active, stored, err)
	}
	if active, stored, err := st.BatchUsage(ctx, "p2"); err != nil || active != 0 || stored != 0 {
		t.Fatalf("p2 usage: %d %d %v", active, stored, err)
	}
}

// A job of p1 is not there for p2: read, moved, added to, listed, its results and its events. A money and
// security rule: one tenant never reads or changes another's job.
func TestBatchJobStorePinsProject(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := createJob(t, st, newJob("app", "support.reply"), "k1", rowsOf("a"))
	setSucceeded(t, st, job.ID)
	detail, _ := json.Marshal(map[string]int{"rows": 1})
	if err := st.AddBatchEvent(ctx, core.BatchEvent{JobID: job.ID, Kind: "created", Detail: detail}); err != nil {
		t.Fatal(err)
	}

	if _, err := st.GetBatchJob(ctx, "p2", job.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if _, err := st.GetBatchJobByKey(ctx, "p2", "key", "app", "k1"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("get by key: %v", err)
	}
	if _, err := st.MoveBatchJob(ctx, "p2", job.ID, core.JobDraft, core.JobCanceled, core.JobMove{CancelRows: true, DropText: true}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("move: %v", err)
	}
	if _, _, err := st.AddBatchRows(ctx, "p2", job.ID, rowsOf("b"), core.BatchMaxJobRows, core.BatchMaxJobBytes, core.BatchCaps{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("add: %v", err)
	}
	if _, _, err := st.BatchResults(ctx, "p2", job.ID, core.ResultFilter{}, nil); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("results: %v", err)
	}
	if jobs, _, err := st.ListBatchJobs(ctx, "p2", core.JobFilter{}); err != nil || len(jobs) != 0 {
		t.Errorf("list: %d jobs, %v", len(jobs), err)
	}
	if events, err := st.ListBatchEvents(ctx, "p2", job.ID); err != nil || len(events) != 0 {
		t.Errorf("events: %d, %v", len(events), err)
	}
	if _, err := st.GetBatchJob(ctx, "p1", "not-a-uuid"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a path id that is not a UUID: %v, want not found", err)
	}

	// p1 still sees all of it, untouched.
	got, err := st.GetBatchJob(ctx, "p1", job.ID)
	if err != nil || got.State != core.JobDraft || got.Counts.Total != 1 {
		t.Fatalf("p1's job changed: %+v %v", got, err)
	}
	events, err := st.ListBatchEvents(ctx, "p1", job.ID)
	if err != nil || len(events) != 1 || events[0].Kind != "created" || string(events[0].Detail) != `{"rows": 1}` {
		t.Fatalf("p1's events: %+v %v", events, err)
	}
}
