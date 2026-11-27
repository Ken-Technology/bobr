// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// hookJobs is a Jobs part that calls afterGet after each Get it passes on and beforeStart before each Start, with
// the call's number from 1.
type hookJobs struct {
	core.Jobs
	mu          sync.Mutex
	gets        int
	starts      int
	afterGet    func(n int)
	beforeStart func(n int)
}

func (h *hookJobs) Get(ctx context.Context, p core.Principal, id string) (*core.BatchJob, error) {
	job, err := h.Jobs.Get(ctx, p, id)
	h.mu.Lock()
	h.gets++
	n := h.gets
	h.mu.Unlock()
	if h.afterGet != nil {
		h.afterGet(n)
	}
	return job, err
}

func (h *hookJobs) Start(ctx context.Context, p core.Principal, id string) (*core.BatchJob, error) {
	h.mu.Lock()
	h.starts++
	n := h.starts
	h.mu.Unlock()
	if h.beforeStart != nil {
		h.beforeStart(n)
	}
	return h.Jobs.Start(ctx, p, id)
}

// raceCreate is one create of the race tests: its window and what it answered.
type raceCreate struct {
	window string
	batch  *core.OpenAIBatch
	err    error
}

// raceSetup uploads one chat file as a call key and answers the file id, the key and the job's id.
func raceSetup(t *testing.T, srv *servertest.Server) (string, core.Principal, string) {
	t.Helper()
	p := core.Principal{Project: srv.Project, Name: "app-1", Kind: "key", Role: core.RoleCall}
	f, err := srv.Parts.Batch.Files.UploadFile(context.Background(), p, core.FileUpload{Purpose: "batch", Filename: "rows.jsonl",
		Operation: "support.reply", Body: strings.NewReader(`{"custom_id":"req-1","method":"POST","url":"/v1/chat/completions",` +
			`"body":{"model":"gpt-x","messages":[{"role":"user","content":"hi"}]}}` + "\n")})
	if err != nil {
		t.Fatal(err)
	}
	row, err := srv.Store.GetBatchFile(context.Background(), srv.Project, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	return f.ID, p, row.JobID
}

func (c *raceCreate) run(files core.BatchFiles, p core.Principal, fileID string) {
	c.batch, c.err = files.CreateBatch(context.Background(), p,
		core.OpenAIBatchCreate{InputFileID: fileID, Endpoint: "/v1/chat/completions", CompletionWindow: c.window}, "")
}

// wait waits for ch to close, for at most 10 seconds: a create that took another path fails the test, not hangs it.
func wait(t *testing.T, what string, ch <-chan struct{}) {
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Errorf("waited 10s for %s", what)
	}
}

// wantRace checks that won answered the batch with its own window, that lost answered the file already has its
// batch, and that the job runs won's window.
func wantRace(t *testing.T, srv *servertest.Server, fileID, jobID string, won, lost *raceCreate) {
	t.Helper()
	if won.err != nil || won.batch == nil || won.batch.ID != jobID || won.batch.CompletionWindow != won.window {
		t.Errorf("the create for %s: %+v %v, want batch %s with completion_window %s", won.window, won.batch, won.err, jobID, won.window)
	}
	if want := "file " + fileID + " already has batch " + jobID; !errors.Is(lost.err, core.ErrConflict) || lost.err.Error() != want {
		t.Errorf("the create for %s: %+v %v, want the conflict %q", lost.window, lost.batch, lost.err, want)
	}
	job, err := srv.Store.GetBatchJob(context.Background(), srv.Project, jobID)
	if err != nil || job.State != core.JobRunning || job.Spec.Within != won.window {
		t.Errorf("the job: %+v %v, want running for %s", job, err, won.window)
	}
}

// Two creates on one file read the draft, then each writes its window: the second write finds the draft changed, so
// the first create starts the job with its own window, and the second answers that the file has its batch.
func TestCreateBatchRaceBothRead(t *testing.T) {
	srv := jobsServer(t)
	fileID, p, jobID := raceSetup(t, srv)
	a, b := &raceCreate{window: "2h"}, &raceCreate{window: "3h"}
	bRead, aAtStart, aStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	bWrote, bFinished := make(chan struct{}), make(chan struct{})
	var bWroteOnce sync.Once
	hj := &hookJobs{Jobs: srv.Parts.Batch.Jobs}
	files := batch.FilesOver(srv.Parts.Batch, hj)
	hj.afterGet = func(n int) {
		switch n {
		case 1: // a has read the draft: b reads it too before a writes
			go func() {
				defer close(bFinished)
				b.run(files, p, fileID)
				bWroteOnce.Do(func() { close(bWrote) })
			}()
			wait(t, "b's read", bRead)
		case 2: // b writes once a has written
			close(bRead)
			wait(t, "a's write", aAtStart)
		}
	}
	hj.beforeStart = func(n int) {
		switch n {
		case 1: // a starts once b has written, or answered
			close(aAtStart)
			wait(t, "b's write", bWrote)
		case 2: // a start by b, which wrote over a's window, goes after a's
			bWroteOnce.Do(func() { close(bWrote) })
			wait(t, "a's start", aStarted)
		}
	}
	a.run(files, p, fileID)
	close(aStarted)
	wait(t, "b's answer", bFinished)
	wantRace(t, srv, fileID, jobID, a, b)
}

// A create writes, a second reads what it wrote, writes its own and starts the job first: the first create's start
// finds the job running and answers that the file already has its batch.
func TestCreateBatchRaceStartedFirst(t *testing.T) {
	srv := jobsServer(t)
	fileID, p, jobID := raceSetup(t, srv)
	a, b := &raceCreate{window: "2h"}, &raceCreate{window: "3h"}
	hj := &hookJobs{Jobs: srv.Parts.Batch.Jobs}
	files := batch.FilesOver(srv.Parts.Batch, hj)
	hj.beforeStart = func(n int) {
		if n == 1 { // a has written: b runs whole before a's start
			b.run(files, p, fileID)
		}
	}
	a.run(files, p, fileID)
	wantRace(t, srv, fileID, jobID, b, a)
}
