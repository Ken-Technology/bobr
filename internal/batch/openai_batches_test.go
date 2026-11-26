// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// completion_window takes 24h and any whole <n>m or <n>h from 5 minutes to 168 hours.
func TestParseWindow(t *testing.T) {
	for _, c := range []struct {
		in   string
		want time.Duration // 0 for a refusal
	}{
		{"24h", 24 * time.Hour},
		{"90m", 90 * time.Minute},
		{"4m", 0},
		{"169h", 0},
		{"1d", 0},
	} {
		got, err := parseWindow(c.in)
		switch {
		case c.want == 0 && (!errors.Is(err, core.ErrInvalid) || err.Error() != msgWindow):
			t.Errorf("%s: %v %v, want the refusal %q", c.in, got, err, msgWindow)
		case c.want != 0 && (err != nil || got != c.want):
			t.Errorf("%s: %v %v, want %v", c.in, got, err, c.want)
		}
	}
}

// A job's window is its deadline minus its start rounded to the minute, in hours when whole; 24h without one.
func TestWindowOf(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := start.Add(d); return &t }
	for _, c := range []struct {
		name string
		job  core.BatchJob
		want string
	}{
		{"24 hours less 3 ms", core.BatchJob{CreatedAt: start.Add(-time.Hour), StartedAt: at(0), DeadlineAt: at(24*time.Hour - 3*time.Millisecond)}, "24h"},
		{"90 minutes", core.BatchJob{CreatedAt: start.Add(-time.Hour), StartedAt: at(0), DeadlineAt: at(90 * time.Minute)}, "90m"},
		{"no deadline", core.BatchJob{CreatedAt: start}, "24h"},
	} {
		if got := windowOf(c.job); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Each job state maps to its OpenAI status; whether a row expired is asked only of a completed job.
func TestOpenAIStatus(t *testing.T) {
	for _, c := range []struct {
		name    string
		job     core.BatchJob
		expired bool
		want    string
	}{
		{"a draft", core.BatchJob{State: core.JobDraft, Counts: core.RowCounts{Total: 3, Queued: 3}}, false, "validating"},
		{"running with 2 queued", core.BatchJob{State: core.JobRunning, Counts: core.RowCounts{Total: 5, Queued: 2, Succeeded: 3}}, false, "in_progress"},
		{"running with every row terminal", core.BatchJob{State: core.JobRunning,
			Counts: core.RowCounts{Total: 5, Succeeded: 3, Failed: 1, Canceled: 1}}, false, "finalizing"},
		{"completed with an expired row", core.BatchJob{State: core.JobCompleted, Counts: core.RowCounts{Total: 3, Succeeded: 2, Failed: 1}}, true, "expired"},
		{"canceled", core.BatchJob{State: core.JobCanceled, Counts: core.RowCounts{Total: 3, Canceled: 3}}, false, "cancelled"},
	} {
		asked := false
		got, err := openAIStatus(c.job, func() (bool, error) { asked = true; return c.expired, nil })
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
		if asked != (c.job.State == core.JobCompleted) {
			t.Errorf("%s: expired asked %v", c.name, asked)
		}
	}
}

// The example's input file holds 100 chat lines task 14's decoder takes, custom ids ticket-001 to ticket-100.
func TestExampleRowsFile(t *testing.T) {
	f, err := os.Open("../../examples/batch/rows-100.openai.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	n := 0
	seen := map[string]bool{}
	for sc.Scan() {
		n++
		row, err := decodeLine(n, sc.Bytes(), "support.summarize", core.TypeChat)
		if err != nil {
			t.Fatalf("line %d: %v", n, err)
		}
		if want := fmt.Sprintf("ticket-%03d", n); row.CustomID != want || seen[row.CustomID] {
			t.Errorf("line %d: custom_id %q, want %q once", n, row.CustomID, want)
		}
		seen[row.CustomID] = true
		if row.Request == nil || len(row.Request.Messages) != 1 {
			t.Errorf("line %d: request %+v", n, row.Request)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 100 || len(seen) != 100 {
		t.Fatalf("%d lines and %d custom ids, want 100 and 100", n, len(seen))
	}
}
