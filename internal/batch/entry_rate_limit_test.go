// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/ratelimit"
)

// TestExecutorEntryRateLimit: fake-a's sync entry names a rate limit at entry of one request a minute per tenant. A
// sync chunk on fake-a runs acme's row there, which takes the minute. The next job's row is left out at fake-a's
// try, with no row for it, and fake-c answers it, so fake-a gets nothing. When fake-c fails it, the row goes back to
// queued with only fake-c@sync excluded: unlike an entry the input is over, fake-a may take the row once its minute
// refills.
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
// other finds it spent, at step 3a or at its try. Either way it sends nothing, is refused as a live call is, with one
// refused row that names the entry in left_out, and fails limited. The vendor batch is submitted.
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
		if c.ErrorKind != core.ErrLimited || c.Vendor != "" || c.LeftOut != "left out for rate limit warm-minute, full for all calls (rpm 1): fake-a s1" {
			t.Fatalf("warm row %+v, want limited at fake-a's entry", c)
		}
	}
	if refused != 1 {
		t.Fatalf("%d refused warm rows, want 1", refused)
	}
}

// TestExecutorEntryRateLimitHold: a row the rate limits at entry refuse, every entry full, holds the chunk's entry for
// the wait of the bucket, as any limited refusal holds it, when that bucket counts every tenant: the limit's minute,
// not the second a refusal with no wait holds it. When the bucket is one tenant's, the entry is neither held nor
// backed off: the chunk's other tenants' rows go on. A try refused after step 3a found room writes no row, so it is
// never excluded and backs off nothing.
func TestExecutorEntryRateLimitHold(t *testing.T) {
	const entry = "fake-a/small-1@sync"
	route := `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","limits":{"concurrency":4},"rate_limit":"per-entry"}]}]}`

	t.Run("every tenant", func(t *testing.T) {
		h := newExec(t, onlyARoute(""))
		h.srv.MustCLI(t, "set", "rate_limit", "per-entry", "--spec", `{"rpm":1,"at":"entry"}`, "--reason", "r")
		h.srv.MustCLI(t, "set", "model", "small-1", "--patch", route, "--reason", "r")
		job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":1}`, row("x1", "acme", ""), row("x2", "globex", ""))
		h.round(t)
		h.settle(t, job.ID)
		rows := h.rowsByID(t, job.ID)
		if rows["x1"].State != core.RowSucceeded || rows["x2"].State != core.RowQueued {
			t.Fatalf("rows %+v, want x1 answered and x2 back to queued", rows)
		}
		if !batch.ExecHeld(h.srv.Parts.Batch, entry, h.clock.Now().Add(30*time.Second)) {
			t.Fatal("the entry is not held for the limit's minute")
		}
	})

	t.Run("one tenant", func(t *testing.T) {
		h := newExec(t, onlyARoute(""), func(p *api.Parts) { p.RateLimiter = roomyLimiter{ratelimit.New(ratelimit.Options{Clock: p.Clock})} })
		h.srv.MustCLI(t, "set", "rate_limit", "per-entry", "--spec", `{"split_by":["tenant"],"rpm":1,"at":"entry"}`, "--reason", "r")
		h.srv.MustCLI(t, "set", "model", "small-1", "--patch", route, "--reason", "r")
		job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":1}`,
			row("a1", "acme", ""), row("g1", "globex", ""), row("a2", "acme", ""))
		h.round(t)
		h.settle(t, job.ID)
		rows := h.rowsByID(t, job.ID)
		if rows["a1"].State != core.RowSucceeded || rows["g1"].State != core.RowSucceeded || rows["a2"].State != core.RowQueued {
			t.Fatalf("rows %+v, want a1 and g1 answered and a2 back to queued", rows)
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND custom_id = 'a2' AND excluded = '{}'`, job.ID); n != 1 {
			t.Fatal("a2 has an excluded target")
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND status = 'refused' AND coalesce(vendor, '') = ''`, job.ID); n != 1 {
			t.Fatalf("%d refused rows with no vendor, want a2's one", n)
		}
		now := h.clock.Now()
		if batch.ExecHeld(h.srv.Parts.Batch, entry, now) {
			t.Fatal("acme's full minute holds the entry for every tenant")
		}
		if c := batch.ExecCap(h.srv.Parts.Batch, entry, 4, now); c != 2 {
			t.Fatalf("cap %d after acme's full minute, want 2", c)
		}
	})
}

// roomyLimiter is a rate limiter whose entry buckets always say they have room at step 3a, so each try finds out at
// TakeTry, as a call does when another call took the last request between its step 3a and its try.
type roomyLimiter struct{ *ratelimit.Limiter }

func (roomyLimiter) Room(core.EntryBucket) time.Duration { return 0 }

// TestExecutorEntryRateLimitTenantBacklog: fake-a's sync entry names a rate limit at entry of one request a minute per
// tenant, and acme has 20 rows, a backlog of 20 minutes, beside globex's 2. Acme's rows start with 90 refusals each, as
// rows late in a backlog of more than 17 minutes would have had, 10 short of the 100 that fail a row. The rounds come
// every 11 seconds, as the scheduler's do. After acme's minute is spent, acme's rows wait at fake-a for the bucket to
// refill without a call, one row a minute, instead of each being refused every round until it fails; globex's rows go
// on meanwhile. Every row is answered, and only the few rows already in flight when the minute ran out were refused.
func TestExecutorEntryRateLimitTenantBacklog(t *testing.T) {
	h := newExec(t, onlyARoute(""), func(p *api.Parts) { p.RateLimiter = ratelimit.New(ratelimit.Options{Clock: p.Clock}) })
	h.srv.MustCLI(t, "set", "rate_limit", "per-entry", "--spec", `{"split_by":["tenant"],"rpm":1,"at":"entry"}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch",
		`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","rate_limit":"per-entry"}]}]}`, "--reason", "r")
	var rows []string
	for i := range 20 {
		rows = append(rows, row(fmt.Sprintf("a%02d", i), "acme", ""))
	}
	rows = append(rows, row("g1", "globex", ""), row("g2", "globex", ""))
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":4}`, rows...)
	sqlExec(t, h.srv, `UPDATE batch_rows SET attempts = 90, attempt_log = (SELECT jsonb_agg(jsonb_build_object('attempt', i, 'lane', 'sync',
		'status', 'refused', 'error_kind', 'limited')) FROM generate_series(1, 90) AS i) WHERE job_id = $1 AND tenant = 'acme'`, job.ID)

	open := func() int {
		return sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state NOT IN ('succeeded', 'failed')`, job.ID)
	}
	for round := 0; open() > 0; round++ {
		if round == 200 {
			t.Fatalf("%d rows still open after 200 rounds", open())
		}
		h.round(t)
		time.Sleep(20 * time.Millisecond)
		h.nextTick()
	}
	h.settle(t, job.ID)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state <> 'succeeded'`, job.ID); n != 0 {
		t.Fatalf("%d rows not answered", n)
	}
	if n := sqlInt(t, h.srv, `SELECT coalesce(max(attempts), 0) FROM batch_rows WHERE job_id = $1`, job.ID); n > 93 {
		t.Fatalf("a row was refused %d times", n-90)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND status = 'refused'`, job.ID); n > 12 {
		t.Fatalf("%d refused rows: the rows waiting for acme's bucket were refused while they waited", n)
	}
}

// TestExecutorEntryRateLimitNoTenantBucket: under no_tenant: count, the rows with no tenant share the bucket
// tenant=, and so one spell at the entry: once one of them was refused, the next waits without a call, while
// globex's row, with a bucket of its own, goes on. It goes when the shared bucket refills.
func TestExecutorEntryRateLimitNoTenantBucket(t *testing.T) {
	h := newExec(t, onlyARoute(""), func(p *api.Parts) { p.RateLimiter = ratelimit.New(ratelimit.Options{Clock: p.Clock}) })
	h.srv.MustCLI(t, "set", "rate_limit", "per-entry", "--spec", `{"split_by":["tenant"],"rpm":1,"no_tenant":"count","at":"entry"}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch",
		`{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","rate_limit":"per-entry"}]}]}`, "--reason", "r")
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":1}`,
		row("n1", "", ""), row("n2", "", ""), row("n3", "", ""), row("g1", "globex", ""))
	h.round(t)
	state := func(id string) string {
		var s string
		if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT state FROM batch_rows WHERE job_id = $1 AND custom_id = $2`, job.ID, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// The chunk may run g1 before or after n2: wait for both outcomes, n2's refusal sending it back to queued.
	for deadline := time.Now().Add(10 * time.Second); state("g1") != string(core.RowSucceeded) || state("n2") != string(core.RowQueued); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("globex's row was held by the rows with no tenant: n1 %s, n2 %s, n3 %s, g1 %s", state("n1"), state("n2"), state("n3"), state("g1"))
		}
	}
	h.srv.Settle(t)
	if s1, s2, s3 := state("n1"), state("n2"), state("n3"); s1 != string(core.RowSucceeded) || s2 != string(core.RowQueued) || s3 != string(core.RowRunning) {
		t.Fatalf("n1 %s, n2 %s, n3 %s; want n1 answered, n2 back to queued and n3 waiting", s1, s2, s3)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls c JOIN batch_rows r ON r.id = c.call_id AND r.job_id::text = c.job_id WHERE r.job_id = $1 AND r.custom_id = 'n3'`, job.ID); n != 0 {
		t.Fatalf("n3 has %d rows: it was called while its bucket was full", n)
	}
	h.clock.add(61 * time.Second)
	h.settle(t, job.ID)
	if s := state("n3"); s != string(core.RowSucceeded) {
		t.Fatalf("n3 %s after the shared bucket refilled, want answered", s)
	}
}

// TestExecutorTenantSpellTouchesHeldRows: acme's rows wait at fake-a for its spell's turn, an hour away. While they
// wait in their chunk, the executor stamps them every few minutes, so a row last stamped 20 minutes ago is fresh again
// and the recoverer would not take it for a row a dead process left. A held row that left the chunk meanwhile, put
// back in the queue as the recoverer does, is dropped at the next stamp and never sent; the other row runs at its turn.
func TestExecutorTenantSpellTouchesHeldRows(t *testing.T) {
	const entry = "fake-a/small-1@sync"
	h := newExec(t, onlyARoute(""))
	batch.ExecHoldTenant(h.srv.Parts.Batch, entry, "acme", h.clock.Now().Add(time.Hour), time.Minute)
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":1}`, row("t1", "acme", ""), row("t2", "acme", ""))
	h.round(t)
	waitFor := func(what, query string, want int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); sqlInt(t, h.srv, query, job.ID) != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d, want %d", what, sqlInt(t, h.srv, query, job.ID), want)
			}
		}
	}
	waitFor("rows running", `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'running'`, 2)
	sqlExec(t, h.srv, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1`, job.ID)
	h.clock.add(batch.ExecHeldTouch + time.Second)
	waitFor("rows stamped", `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'running' AND updated_at > now() - interval '1 minute'`, 2)

	sqlExec(t, h.srv, `UPDATE batch_rows SET state = 'queued', chunk_id = NULL WHERE job_id = $1 AND custom_id = 't1'`, job.ID)
	h.clock.add(batch.ExecHeldTouch + time.Second)
	time.Sleep(200 * time.Millisecond) // a few of the run's polls: t1 is dropped at this stamp
	h.clock.add(time.Hour)
	h.settle(t, job.ID)
	rows := h.rowsByID(t, job.ID)
	if rows["t1"].State != core.RowQueued || len(rows["t1"].Attempts) != 0 || rows["t2"].State != core.RowSucceeded {
		t.Fatalf("t1 %+v, t2 %+v; want t1 queued with no attempt and t2 answered", rows["t1"], rows["t2"])
	}
	if n := len(chats(h.a)); n != 1 {
		t.Fatalf("%d chat requests, want t2's one", n)
	}
}

// TestExecutorTenantSpellTouchesHeldRowsWhileASlotWaits: in one chunk, acme's row waits at fake-a for its spell's turn,
// an hour away, while globex's rows start one a minute, behind the entry's limits.rpm. When the stamp interval passes
// while globex's last row waits for its slot, acme's row is stamped then, not only once globex's rows have all started.
func TestExecutorTenantSpellTouchesHeldRowsWhileASlotWaits(t *testing.T) {
	const entry = "fake-a/small-1@sync"
	h := newExec(t, onlyARoute(`{"rpm":2}`))
	batch.ExecHoldTenant(h.srv.Parts.Batch, entry, "acme", h.clock.Now().Add(time.Hour), time.Minute)
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"]}`,
		row("a1", "acme", ""), row("g1", "globex", ""), row("g2", "globex", ""), row("g3", "globex", ""))
	rows, err := h.srv.Store.QueuedRows(context.Background(), job.ID, 10)
	if err != nil || len(rows) != 4 {
		t.Fatalf("queued rows: %v %d", err, len(rows))
	}
	seqs := make([]int64, len(rows))
	for i, r := range rows {
		seqs[i] = r.Seq
	}
	ch := core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: h.srv.Project, Lane: core.LaneSync, Model: "small-1",
		Vendor: "fake-a", VendorModel: "small-1"}
	if out, err := h.srv.Store.CreateChunk(context.Background(), ch, seqs); err != nil || out == nil || out.Rows != 4 {
		t.Fatalf("sync chunk: %v %+v", err, out)
	}
	h.round(t)
	waitChats(t, h.a, 1) // g1 took the entry's one start a minute
	sqlExec(t, h.srv, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1 AND custom_id = 'a1'`, job.ID)
	h.clock.add(batch.ExecHeldTouch + time.Second)
	waitChats(t, h.a, 2) // g2 started, and g3 waits for the next minute
	const stamped = `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND custom_id = 'a1' AND state = 'running' AND updated_at > now() - interval '1 minute'`
	for deadline := time.Now().Add(10 * time.Second); sqlInt(t, h.srv, stamped, job.ID) != 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("acme's held row was not stamped while globex's row waited for a slot")
		}
	}
	if n := len(chats(h.a)); n != 2 {
		t.Fatalf("%d chat requests, want g1's and g2's: g3 waits for its slot", n)
	}
	// The gate counts the entry's limits.rpm on the real clock: with the limit off the route, it lets g3 and a1 go,
	// and the chunk, which keeps the limit it started with, still starts them a minute apart.
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", onlyARoute(""), "--reason", "r")
	h.clock.add(time.Hour)
	waitChats(t, h.a, 3)
	h.clock.add(61 * time.Second) // past g3's start: a1 takes the next one
	h.settle(t, job.ID)
	for id, r := range h.rowsByID(t, job.ID) {
		if r.State != core.RowSucceeded {
			t.Fatalf("%s %+v, want every row answered", id, r)
		}
	}
}

// leftStore answers ExecRowRunning false, once, for the row whose seq is left-1, as for a row that left its chunk
// just before its call.
type leftStore struct {
	core.Store
	left atomic.Int64
}

func (s *leftStore) ExecRowRunning(ctx context.Context, jobID string, seq int64, chunkID string) (bool, error) {
	if s.left.CompareAndSwap(seq+1, 0) {
		return false, nil
	}
	return s.Store.ExecRowRunning(ctx, jobID, seq, chunkID)
}

// TestExecutorTenantSpellGivesBackAnUnusedTurn: acme's spell at fake-a gives one row a minute, and its turn has come.
// a1 takes it, but has left its chunk when it reads its state, so it makes no call: it gives the turn back, and a2
// runs at once, with the clock not moved, instead of a minute later.
func TestExecutorTenantSpellGivesBackAnUnusedTurn(t *testing.T) {
	const entry = "fake-a/small-1@sync"
	st := &leftStore{}
	h := newExec(t, onlyARoute(""), func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	batch.ExecHoldTenant(h.srv.Parts.Batch, entry, "acme", h.clock.Now(), time.Minute)
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":1}`, row("a1", "acme", ""), row("a2", "acme", ""))
	st.left.Store(int64(sqlInt(t, h.srv, `SELECT seq FROM batch_rows WHERE job_id = $1 AND custom_id = 'a1'`, job.ID)) + 1)
	h.round(t)
	for deadline := time.Now().Add(10 * time.Second); h.rowsByID(t, job.ID)["a2"].State != core.RowSucceeded; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("a2 %s: a1's unused turn was not given back", h.rowsByID(t, job.ID)["a2"].State)
		}
	}
	if n := len(chats(h.a)); n != 1 {
		t.Fatalf("%d chat requests, want a2's one", n)
	}
	h.clock.add(time.Minute)
	h.settle(t, job.ID)
}
