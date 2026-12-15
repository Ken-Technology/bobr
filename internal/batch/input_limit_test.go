// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestExecutorInputLimit: a sync chunk is planned on fake-a, whose sync entry's max_input_tokens is under the row's
// input, so the row's call leaves fake-a out and is never sent there. fake-c answers 500, and the row goes back to
// queued with fake-c@sync and fake-a@sync excluded, for fake-a's flex entry, which takes the input; in a job with no
// flex lane it fails with fake-c's error. When the input is over every sync entry, the call sends nothing and answers
// context_length, and the row moves on the same way, or fails with context_length.
func TestExecutorInputLimit(t *testing.T) {
	h := newExec(t, execRoute)
	c := fakevendor.Start(t)
	c.Key = "sk-fake-c"
	h.srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", c.URL+"/v1")
	h.srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	c.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	setRoute := func(limitC string) {
		t.Helper()
		h.srv.MustCLI(t, "set", "model", "small-1", "--patch",
			`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":1},`+
				`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]},`+
				`{"vendors":[{"vendor":"fake-c","vendor_model":"small-1"`+limitC+`}]}]}`, "--reason", "r")
	}

	// run starts a job on lanes with one row, runs it in a sync chunk on fake-a, and answers the row's state, error
	// kind, error message and excluded targets.
	run := func(lanes string) (state, kind, msg string, excluded []string) {
		t.Helper()
		job := h.start(t, `{"operation":"support.reply","lanes":`+lanes+`}`, row("a", "", ""))
		rows, err := h.srv.Store.QueuedRows(context.Background(), job.ID, 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("queued rows: %v %d", err, len(rows))
		}
		ch := core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: h.srv.Project, Lane: core.LaneSync, Model: "small-1",
			Vendor: "fake-a", VendorModel: "small-1"}
		if out, err := h.srv.Store.CreateChunk(context.Background(), ch, []int64{rows[0].Seq}); err != nil || out == nil || out.Rows != 1 {
			t.Fatalf("sync chunk: %v %+v", err, out)
		}
		h.round(t)
		h.settle(t, job.ID)
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND vendor = 'fake-a'`, job.ID); n != 0 {
			t.Fatalf("lanes %s: fake-a has %d rows of the job, want none: its entry takes less than the row", lanes, n)
		}
		if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT state, coalesce(error_kind, ''), coalesce(error_message, ''), excluded
			FROM batch_rows WHERE job_id = $1`, job.ID).Scan(&state, &kind, &msg, &excluded); err != nil {
			t.Fatal(err)
		}
		return state, kind, msg, excluded
	}

	setRoute("")
	if state, _, _, excluded := run(`["sync","flex"]`); state != string(core.RowQueued) || !slices.Equal(excluded, []string{"fake-c@sync", "fake-a@sync"}) {
		t.Fatalf("sync and flex: state %s, excluded %v; want queued for fake-a@flex", state, excluded)
	}
	if state, kind, msg, _ := run(`["sync"]`); state != string(core.RowFailed) || kind != string(core.ErrServer) || !strings.Contains(msg, "500") {
		t.Fatalf("sync only: state %s, kind %q, message %q; want failed with fake-c's 500", state, kind, msg)
	}

	setRoute(`,"max_input_tokens":1`)
	sent := len(c.Requests())
	if state, _, _, excluded := run(`["sync","flex"]`); state != string(core.RowQueued) || !slices.Equal(excluded, []string{"fake-a@sync", "fake-c@sync"}) {
		t.Fatalf("every sync entry left out: state %s, excluded %v; want queued for fake-a@flex", state, excluded)
	}
	if state, kind, _, _ := run(`["sync"]`); state != string(core.RowFailed) || kind != string(core.ErrContextLength) {
		t.Fatalf("every sync entry left out, sync only: state %s, kind %q; want failed with context_length", state, kind)
	}
	if n := len(c.Requests()); n != sent {
		t.Fatalf("fake-c got %d requests with its entry left out", n-sent)
	}
}
