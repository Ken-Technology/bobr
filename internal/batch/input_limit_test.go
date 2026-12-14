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

// TestExecutorInputLimitSkipLast: a sync chunk on fake-c, which the route hint puts first, answers 500, and then the
// engine skips fake-a's sync entry for the input's size. The row follows fake-c's rule, the default next_vendor, not
// the skipped entry's stop: it goes back to queued with both sync targets excluded, for fake-a's flex entry, which
// takes the input. In a job with no flex lane it fails with fake-c's error, not the skip's text. A call that only
// skipped moves on the same way, whatever the last skipped entry's rule says.
func TestExecutorInputLimitSkipLast(t *testing.T) {
	h := newExec(t, execRoute)
	c := fakevendor.Start(t)
	c.Key = "sk-fake-c"
	h.srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", c.URL+"/v1")
	h.srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	c.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch",
		`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":1,"on":{"server_error":"stop"}},`+
			`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]},`+
			`{"vendors":[{"vendor":"fake-c","vendor_model":"small-1"}]}]}`, "--reason", "r")

	// run starts a job on lanes with one row, runs it in a sync chunk on fake-c, and answers the row's state, error
	// kind, error message and excluded targets.
	run := func(lanes string) (state, kind, msg string, excluded []string) {
		t.Helper()
		job := h.start(t, `{"operation":"support.reply","lanes":`+lanes+`}`, row("a", "", ""))
		rows, err := h.srv.Store.QueuedRows(context.Background(), job.ID, 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("queued rows: %v %d", err, len(rows))
		}
		ch := core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: h.srv.Project, Lane: core.LaneSync, Model: "small-1",
			Vendor: "fake-c", VendorModel: "small-1"}
		if out, err := h.srv.Store.CreateChunk(context.Background(), ch, []int64{rows[0].Seq}); err != nil || out == nil || out.Rows != 1 {
			t.Fatalf("sync chunk: %v %+v", err, out)
		}
		h.round(t)
		h.settle(t, job.ID)
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND vendor = 'fake-a' AND status = 'refused'
			AND error_kind = 'context_length'`, job.ID); n != 1 {
			t.Fatalf("lanes %s: %d skips of fake-a, want 1: the call did not end on fake-a's skip", lanes, n)
		}
		if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT state, coalesce(error_kind, ''), coalesce(error_message, ''), excluded
			FROM batch_rows WHERE job_id = $1`, job.ID).Scan(&state, &kind, &msg, &excluded); err != nil {
			t.Fatal(err)
		}
		return state, kind, msg, excluded
	}

	if state, _, _, excluded := run(`["sync","flex"]`); state != string(core.RowQueued) || !slices.Equal(excluded, []string{"fake-c@sync", "fake-a@sync"}) {
		t.Fatalf("sync and flex: state %s, excluded %v; want queued for fake-a@flex", state, excluded)
	}
	if state, kind, msg, _ := run(`["sync"]`); state != string(core.RowFailed) || kind != string(core.ErrServer) || strings.Contains(msg, "skipped") ||
		!strings.Contains(msg, "500") {
		t.Fatalf("sync only: state %s, kind %q, message %q; want failed with fake-c's 500", state, kind, msg)
	}

	// fake-c is skipped too, and fake-a's rule for context_length, the last skip's, says stop: a skip moves on whatever
	// the rule, so the row goes back to queued for fake-a@flex all the same.
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch",
		`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":1,"on":{"context_length":"stop"}},`+
			`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]},`+
			`{"vendors":[{"vendor":"fake-c","vendor_model":"small-1","max_input_tokens":1}]}]}`, "--reason", "r")
	if state, _, _, excluded := run(`["sync","flex"]`); state != string(core.RowQueued) || !slices.Equal(excluded, []string{"fake-c@sync", "fake-a@sync"}) {
		t.Fatalf("every sync entry skipped: state %s, excluded %v; want queued for fake-a@flex", state, excluded)
	}
}
