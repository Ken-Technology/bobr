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

// TestExecutorEntryRateLimit: fake-a's sync entry names a rate limit at entry of one request a minute per tenant. A
// sync chunk on fake-a runs acme's row there, which takes the minute. The next job's row leaves fake-a out before
// routing and fake-c answers it, so fake-a gets nothing. When fake-c fails it, the row goes back to queued with only
// fake-c@sync excluded: unlike an entry the input is over, fake-a may take the row once its minute refills.
func TestExecutorEntryRateLimit(t *testing.T) {
	h := newExec(t, execRoute)
	c := fakevendor.Start(t)
	c.Key = "sk-fake-c"
	h.srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", c.URL+"/v1")
	h.srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	h.srv.MustCLI(t, "set", "rate_limit", "per-entry", "--spec", `{"split_by":["tenant"],"rpm":1,"at":"entry"}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch",
		`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","rate_limit":"per-entry"},`+
			`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]},`+
			`{"vendors":[{"vendor":"fake-c","vendor_model":"small-1"}]}]}`, "--reason", "r")

	// run starts a job with one row of acme's, runs it in a sync chunk on fake-a, and answers the row's state, the
	// excluded targets, the job's rows on fake-a and the left_out of its last ledger row.
	run := func() (state string, excluded []string, onA int, leftOut string) {
		t.Helper()
		job := h.start(t, `{"operation":"support.reply","lanes":["sync","flex"]}`, row("a", "acme", ""))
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
		onA = sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND vendor = 'fake-a'`, job.ID)
		if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT state, excluded FROM batch_rows WHERE job_id = $1`, job.ID).
			Scan(&state, &excluded); err != nil {
			t.Fatal(err)
		}
		if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT coalesce(left_out, '') FROM calls WHERE job_id = $1
			ORDER BY started_at DESC, attempt DESC LIMIT 1`, job.ID).Scan(&leftOut); err != nil {
			t.Fatal(err)
		}
		return state, excluded, onA, leftOut
	}

	const note = "left out for rate limit per-entry, full for tenant=acme (rpm 1): fake-a small-1"
	if state, _, onA, leftOut := run(); state != string(core.RowSucceeded) || onA != 1 || leftOut != "" {
		t.Fatalf("first: state %s, %d rows on fake-a, left_out %q; want fake-a's answer", state, onA, leftOut)
	}
	if state, _, onA, leftOut := run(); state != string(core.RowSucceeded) || onA != 0 || leftOut != note || len(c.Requests()) != 1 {
		t.Fatalf("second: state %s, %d rows on fake-a, left_out %q, fake-c got %d requests; want fake-c's answer",
			state, onA, leftOut, len(c.Requests()))
	}
	c.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	if state, excluded, onA, _ := run(); state != string(core.RowQueued) || onA != 0 || !slices.Equal(excluded, []string{"fake-c@sync"}) {
		t.Fatalf("fake-c failing: state %s, excluded %v, %d rows on fake-a; want queued with fake-c@sync excluded", state, excluded, onA)
	}
}

// TestWarmEntryRateLimit: fake-a's sync entry names a rate limit at entry of one request a minute for every call,
// and fake-b is excluded. Two prefixes warm in one vendor batch, at once: one warm takes the minute at fake-a, and the
// other finds it spent, at step 3a, where it leaves fake-a out as a live call does and its row names the entry in
// left_out, or at its try, which is refused before sending. Either way it sends nothing and fails limited. The
// vendor batch is submitted.
func TestWarmEntryRateLimit(t *testing.T) {
	h, b := newWarmSched(t, func(demo string) string {
		entry := "        - vendor: fake-a\n          vendor_model: s1\n          lane: sync\n"
		if strings.Count(demo, entry) != 1 {
			t.Fatalf("the demo has no sync entry of fake-a on small-1:\n%s", demo)
		}
		limit := "kind: rate_limit\nname: warm-minute\nspec:\n  rpm: 1\n  at: entry\n---\n"
		return limit + strings.Replace(demo, entry, entry+"          rate_limit: warm-minute\n", 1)
	})
	job := h.start(t, onBatch, interleave(prefixRows("a", systemA, true, 50), prefixRows("b", systemB, true, 50))...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.Vendor != "fake-a" || c.Lane != core.LaneBatch {
		t.Fatalf("chunk %+v, want fake-a@batch", c)
	}
	if recs := h.a.Batches(); len(recs) != 1 {
		t.Fatalf("%d vendor batches, want 1", len(recs))
	}
	if _, chats := warmChats(h.a.Requests()); len(chats) != 1 {
		t.Errorf("fake-a received %d chat calls, want the first warm's", len(chats))
	}
	if got := b.Requests(); len(got) != 0 {
		t.Errorf("fake-b received %d requests, want none: it is excluded", len(got))
	}
	es, ds := h.warmed(t, job.ID)
	if len(es) != 2 {
		t.Fatalf("%d warmed events, want 2", len(es))
	}
	var failed int
	for _, d := range ds {
		if d.Status == "error" {
			failed++
			if d.ErrorKind != string(core.ErrLimited) {
				t.Fatalf("warmed %+v, want limited", d)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("warmed events %+v, want one ok and one limited", ds)
	}
	var refused int
	for _, c := range h.syncCalls(t, job.ID) {
		if c.Status != "refused" {
			continue
		}
		refused++
		atStep3a := c.Vendor == "" && c.LeftOut == "left out for rate limit warm-minute, full for all calls (rpm 1): fake-a s1"
		atTry := c.Vendor == "fake-a" && c.LeftOut == "" && c.ErrorMessage == "bobr: rate limit warm-minute is full for all calls (rpm 1)"
		if c.ErrorKind != core.ErrLimited || !atStep3a && !atTry {
			t.Fatalf("warm row %+v, want limited at fake-a's entry", c)
		}
	}
	if refused != 1 {
		t.Fatalf("%d refused warm rows, want 1", refused)
	}
}
