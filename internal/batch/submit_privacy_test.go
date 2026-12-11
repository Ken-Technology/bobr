// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// zdrClaim makes a vendor claim ZDR on the account, so a row that needs it resolves to that vendor.
const zdrClaim = `{"privacy":{"zdr":"account","evidence":"assumed for this test, not proven"}}`

// lostSubmit plans rows onto fake-a's batch for a job of spec whose first submit got no answer and made no vendor
// batch, with fake-b, on sync only, claiming ZDR. between runs before recovery sends the chunk again.
func lostSubmit(t *testing.T, spec string, rows []string, between func(h *sched, job core.BatchJob)) (*sched, core.BatchJob) {
	t.Helper()
	h := newSched(t, `{}`)
	h.srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", zdrClaim, "--reason", "r")
	h.mem.submitErr = &core.VendorError{Kind: core.ErrServer, Message: "connection failed"}
	job := h.start(t, spec, rows...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkSubmitting || c.Lane != core.LaneBatch || h.rowsIn(t, job.ID, core.RowRunning) != 2 {
		t.Fatalf("after a create with no answer: chunk %+v, %d rows running", c, h.rowsIn(t, job.ID, core.RowRunning))
	}
	between(h, job)
	h.mem.submitErr = nil
	h.clock.add(6 * time.Minute) // past submitGrace
	h.round(t)
	return h, job
}

// sentTexts are the texts of every row sent in a vendor batch, joined by "|".
func sentTexts(h *sched) string {
	var texts []string
	for _, b := range h.mem.submitted() {
		for _, it := range b.Items {
			texts = append(texts, textOf(it.Request))
		}
	}
	return strings.Join(texts, "|")
}

// wantRefused checks that the vendor batches carried sent and nothing else, and that each row of refused failed
// with kind privacy: the job allows batch only. The attempt that kept it off the batch sent nothing, so its ledger
// row is refused, never an error, and does not say its privacy was met.
func wantRefused(t *testing.T, h *sched, job core.BatchJob, sent string, refused ...string) {
	t.Helper()
	if got := sentTexts(h); got != sent {
		t.Fatalf("vendor batches carried %q, want %q", got, sent)
	}
	h.srv.Settle(t) // the ledger rows are written
	for _, id := range refused {
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND custom_id = $2 AND state = 'failed' AND error_kind = 'privacy'`,
			job.ID, id); n != 1 {
			t.Fatalf("row %s did not fail with kind privacy: %+v", id, h.rowsByID(t, job.ID)[id])
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls c JOIN batch_rows r ON r.id = c.call_id AND r.job_id::text = c.job_id
			WHERE r.job_id = $1 AND r.custom_id = $2 AND c.lane = 'batch' AND c.error_kind = 'privacy'
			AND (c.status <> 'refused' OR c.privacy_met)`, job.ID, id); n != 0 {
			t.Fatalf("row %s: %d ledger rows of kind privacy that are not refused, or say privacy was met", id, n)
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls c JOIN batch_rows r ON r.id = c.call_id AND r.job_id::text = c.job_id
			WHERE r.job_id = $1 AND r.custom_id = $2 AND c.status = 'refused' AND c.error_kind = 'privacy'`, job.ID, id); n < 1 {
			t.Fatalf("row %s has no refused ledger row of kind privacy", id)
		}
	}
}

// A vendor batch never carries a row whose own privacy keeps it off batch, also when its chunk was planned
// without it: an older process, which never reads a row's privacy, planned a ZDR row onto the batch on a database
// from before migration 1022 (whose check now refuses that plan), and the chunk is sent again after a submit that
// got no answer. A security rule.
func TestSubmitRefusesRowPrivacy(t *testing.T) {
	h, job := lostSubmit(t, batchOnlySpec, chatRows("a", "b"), func(h *sched, job core.BatchJob) {
		sqlExec(t, h.srv, `ALTER TABLE batch_rows DROP CONSTRAINT batch_rows_privacy_sync_only`)
		sqlExec(t, h.srv, `UPDATE batch_rows SET privacy = 'zdr' WHERE job_id = $1 AND custom_id = 'a'`, job.ID)
	})
	wantRefused(t, h, job, "text of b", "a")
}

// A privacy override added after a chunk was planned keeps its rows out of the vendor batch when the chunk is
// sent again. A security rule.
func TestSubmitRefusesOverridePrivacy(t *testing.T) {
	h, job := lostSubmit(t, batchOnlySpec, []string{row("a", "t1", ""), row("b", "t1", "")}, func(h *sched, _ core.BatchJob) {
		h.srv.MustCLI(t, "override", "add", "t1-zdr", "--tenant", "t1", "--privacy", "zdr")
	})
	wantRefused(t, h, job, "", "a", "b")
}

// Rows refused off batch at submit go back to queued when the job allows sync, and are tried there on the vendor
// that meets their privacy (fake-b, which no fake vendor answers here).
func TestSubmitRefusedPrivacyRunsOnSync(t *testing.T) {
	spec := `{"operation":"support.reply","lanes":["batch","sync"]}`
	h, job := lostSubmit(t, spec, []string{row("a", "t1", ""), row("b", "t1", "")}, func(h *sched, _ core.BatchJob) {
		h.srv.MustCLI(t, "override", "add", "t1-zdr", "--tenant", "t1", "--privacy", "zdr")
	})
	if n := h.rowsIn(t, job.ID, core.RowQueued); n != 2 {
		t.Fatalf("%d rows back in queued, want 2: %+v", n, h.rowsByID(t, job.ID))
	}
	h.nextTick()
	h.round(t)
	h.settle(t, job.ID)
	for id, r := range h.rowsByID(t, job.ID) {
		if len(r.Attempts) < 2 || r.Attempts[0].Lane != core.LaneBatch || r.Attempts[0].ErrorKind != core.ErrPrivacy ||
			r.Attempts[1].Lane != core.LaneSync || r.Attempts[1].Vendor != "fake-b" {
			t.Fatalf("row %s %+v", id, r)
		}
	}
	if got := sentTexts(h); got != "" {
		t.Fatalf("vendor batches carried %q", got)
	}
}
