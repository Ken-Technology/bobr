// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// spoolNow is the fixed Now of the rule tests.
var spoolNow = time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

// openJob is a running open job with min_chunk_rows minRows and max_wait_s waitS.
func openJob(minRows, waitS int) core.BatchJob {
	return core.BatchJob{ID: "job-1", Operation: "demo.summarize", State: core.JobRunning, Open: true,
		Spec: core.BatchJobSpec{Operation: "demo.summarize", Open: true, MinChunkRows: minRows, MaxWaitS: waitS}}
}

// queuedRows is n queued rows: the one in the middle queued age before spoolNow, the others later, so the
// oldest is not the first.
func queuedRows(n int, age time.Duration) []core.BatchRow {
	rows := make([]core.BatchRow, n)
	for i := range rows {
		rows[i] = core.BatchRow{Seq: int64(i), State: core.RowQueued, UpdatedAt: spoolNow.Add(-age / 2)}
	}
	if n > 0 {
		rows[n/2].UpdatedAt = spoolNow.Add(-age)
	}
	return rows
}

// waits is what spooler{}.Wait answers for job and rows at spoolNow.
func waits(job core.BatchJob, rows []core.BatchRow) bool {
	return spooler{}.Wait(&Tick{Now: spoolNow}, &job, rows)
}

// An open job's few young rows wait; each of these alone cuts them at once: the job is not open, it has no
// queued row, it has min_chunk_rows of them, the oldest has waited max_wait_s (the bound is exclusive), or the
// moment the plan needs them sent has come.
func TestSpoolerWaits(t *testing.T) {
	closed := openJob(50, 20)
	closed.Open = false // closed: the spec says open, the job takes no more rows
	never := openJob(0, 0)
	never.Open, never.Spec.Open = false, false
	cases := []struct {
		name   string
		job    core.BatchJob
		rows   int
		age    time.Duration
		sendBy time.Time // zero: none given, so the case also runs through spooler{}.Wait
		want   bool
	}{
		{"open, few rows, young", openJob(50, 20), 10, 5 * time.Second, time.Time{}, true},
		{"closed", closed, 10, 5 * time.Second, time.Time{}, false},
		{"never open", never, 10, 5 * time.Second, time.Time{}, false},
		{"no rows", openJob(50, 20), 0, 0, time.Time{}, false},
		{"min_chunk_rows reached", openJob(50, 20), 50, 5 * time.Second, time.Time{}, false},
		// A round reads at most rowsPerRound rows, so a min_chunk_rows above it is reached at rowsPerRound.
		{"min_chunk_rows above a round's rows", openJob(rowsPerRound+10_000, 20), rowsPerRound, 5 * time.Second, time.Time{}, false},
		{"oldest waited max_wait_s", openJob(50, 20), 10, 20 * time.Second, time.Time{}, false},
		{"oldest just under max_wait_s", openJob(50, 20), 10, 20*time.Second - time.Millisecond, time.Time{}, true},
		{"send-by 1 s ago", openJob(50, 20), 10, 5 * time.Second, spoolNow.Add(-time.Second), false},
		{"send-by now", openJob(50, 20), 10, 5 * time.Second, spoolNow, false},
		{"send-by 1 s ahead", openJob(50, 20), 10, 5 * time.Second, spoolNow.Add(time.Second), true},
	}
	for _, c := range cases {
		in := SpoolInput{Job: c.job, Rows: c.rows, Oldest: spoolNow.Add(-c.age), SendBy: c.sendBy, Now: spoolNow}
		if got := spoolWait(in); got != c.want {
			t.Errorf("%s: spoolWait %v, want %v", c.name, got, c.want)
		}
		if c.sendBy.IsZero() {
			if got := waits(c.job, queuedRows(c.rows, c.age)); got != c.want {
				t.Errorf("%s: Wait %v, want %v", c.name, got, c.want)
			}
		}
	}
}

// A spec that sets 0 means 1,000 rows and 300 seconds.
func TestSpoolerDefaults(t *testing.T) {
	job := openJob(0, 0)
	for _, c := range []struct {
		rows int
		age  time.Duration
		want bool
	}{
		{999, 0, true},
		{1000, 0, false},
		{1, 299 * time.Second, true},
		{1, 300 * time.Second, false},
	} {
		if got := waits(job, queuedRows(c.rows, c.age)); got != c.want {
			t.Errorf("%d rows, oldest %s ago: Wait %v, want %v", c.rows, c.age, got, c.want)
		}
	}
}

// With no send-by given, the rows go out by the job's deadline minus the plan's margin, max(30 s, 5% of the time
// left); a job with no deadline has no such bound.
func TestSpoolerDeadlineBound(t *testing.T) {
	at := func(ahead time.Duration) core.BatchJob {
		job := openJob(50, 0)
		d := spoolNow.Add(ahead)
		job.DeadlineAt = &d
		return job
	}
	for _, c := range []struct {
		ahead time.Duration
		want  bool
	}{
		{10 * time.Minute, true}, // margin 30 s
		{31 * time.Second, true},
		{30 * time.Second, false}, // the moment has come
		{29 * time.Second, false},
		{-time.Minute, false}, // past the deadline
	} {
		if got := waits(at(c.ahead), queuedRows(10, 5*time.Second)); got != c.want {
			t.Errorf("deadline %s ahead: Wait %v, want %v", c.ahead, got, c.want)
		}
	}

	far := at(2 * time.Hour)
	if got, want := sendBy(SpoolInput{Job: far, Now: spoolNow}), far.DeadlineAt.Add(-6*time.Minute); !got.Equal(want) {
		t.Errorf("deadline 2 hours ahead: send-by %s, want %s (5%% of 120 minutes before it)", got, want)
	}
	if got := sendBy(SpoolInput{Job: at(10 * time.Minute), Now: spoolNow}); !got.Equal(spoolNow.Add(10*time.Minute - 30*time.Second)) {
		t.Errorf("deadline 10 minutes ahead: send-by %s, want 30 s before it", got)
	}
	given := spoolNow.Add(time.Minute)
	if got := sendBy(SpoolInput{Job: far, SendBy: given, Now: spoolNow}); !got.Equal(given) {
		t.Errorf("a given send-by: %s, want %s", got, given)
	}
	if got := sendBy(SpoolInput{Job: openJob(50, 0), Now: spoolNow}); !got.IsZero() {
		t.Errorf("no deadline: send-by %s, want none", got)
	}
	if !waits(openJob(50, 0), queuedRows(10, 5*time.Second)) {
		t.Error("no deadline: the rows do not wait")
	}
}

// The steps the scheduler is built with hold the spooler in place of the default, which never waits.
func TestSpoolerRegistered(t *testing.T) {
	job := openJob(50, 20)
	if s, ok := defaultSteps().Spooler.(noSpool); !ok || s.Wait(&Tick{Now: spoolNow}, &job, queuedRows(10, 0)) {
		t.Fatalf("the default Spooler is %T, want noSpool, which never waits", defaultSteps().Spooler)
	}
	if s := buildSteps(Deps{}).Spooler; s != Spooler(spooler{}) {
		t.Fatalf("the scheduler's Spooler is %T, want spooler", s)
	}
}
