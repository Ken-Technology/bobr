// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// New builds the anthropic batch adapter that adapter_anthropic.go registers.
func TestAnthropicAdapterRegistered(t *testing.T) {
	// The part stays registered after this test, as RegisterPart has no undo here; it keeps only the first Env
	// it sees, so the servers later tests build are unchanged.
	var env atomic.Pointer[batch.Env]
	batch.RegisterPart(func(e *batch.Env, _ *api.BatchParts) error { env.CompareAndSwap(nil, e); return nil })
	if _, err := batch.New(deps()); err != nil {
		t.Fatal(err)
	}
	a := env.Load().Adapter("anthropic")
	if _, ok := a.(*anthropic.Batch); !ok || a.Name() != "anthropic" || a.Defaults().API != "anthropic" {
		t.Fatalf("Adapter(anthropic) = %#v", a)
	}
}

// anthropicRoute is small-1's route with fake-b, an Anthropic-shaped vendor, on sync and on batch at half the
// sync price (input 0.5, output 1).
const anthropicRoute = `{"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"},` +
	`{"vendor":"fake-b","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]}]}`

// A job whose model's only batch entry is an Anthropic-shaped fake vendor completes through the scheduler: the
// fake received one message batch with bobr's custom ids and nothing of the caller's, every row succeeded, the
// batch was deleted, and the ledger has one batch-lane row per row on that vendor.
func TestJobOnAnthropicBatch(t *testing.T) {
	h := newSched(t, `{}`)
	fb := fakevendor.Start(t)
	fb.Key = "sk-fake-b"
	// expected_minutes: the planner sends rows to a vendor batch only when its turnaround fits the deadline (newSched).
	h.srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"base_url":"`+fb.URL+`","batch":{"expected_minutes":1}}`, "--reason", "r")
	h.srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", anthropicRoute, "--reason", "r")
	h.srv.MustCLI(t, "op", "add", "support.summarize", "--group", "support", "--model", "small-1", "--max-tokens", "512")

	var rows []string
	for i := range 5 {
		rows = append(rows, rowText(fmt.Sprintf("caller-id-%d", i), "tenant-x7", "entity-y7", fmt.Sprintf("row text %d", i)))
	}
	job := h.start(t, `{"operation":"support.summarize","within":"24h"}`, rows...)
	for range 30 {
		h.round(t)
		if h.getJob(t, job.ID).State == core.JobCompleted {
			break
		}
		h.clock.add(31 * time.Second) // past the job's next tick and the chunk's next poll
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 5 || j.CostUSD <= 0 {
		t.Fatalf("job %+v", j)
	}
	if n := h.rowsIn(t, job.ID, core.RowSucceeded); n != 5 {
		t.Fatalf("%d rows succeeded, want 5", n)
	}

	recs := fb.Batches()
	if len(recs) != 1 {
		t.Fatalf("fake-b received %d message batches, want 1: %+v", len(recs), recs)
	}
	rec := recs[0]
	ids := slices.Sorted(slices.Values(rec.CustomIDs))
	if rec.Format != "anthropic" || !strings.HasPrefix(rec.ID, "msgbatch_") || !slices.Equal(ids, []string{"r0-1", "r1-1", "r2-1", "r3-1", "r4-1"}) ||
		!slices.Equal(rec.DeletedFiles, []string{rec.ID}) {
		t.Fatalf("the message batch %+v", rec)
	}
	for i, body := range rec.Bodies {
		for _, caller := range []string{"caller-id", "tenant-x7", "entity-y7"} {
			if strings.Contains(string(body), caller) {
				t.Errorf("row %d's params hold the caller's %s: %s", i, caller, body)
			}
		}
		if !strings.Contains(string(body), `"model":"small-1"`) || !strings.Contains(string(body), "row text") {
			t.Errorf("row %d's params %s", i, body)
		}
	}

	ledger := h.ledger(t, job.ID)
	if len(ledger) != 5 {
		t.Fatalf("ledger rows of %d calls, want 5", len(ledger))
	}
	for id, calls := range ledger {
		if len(calls) != 1 {
			t.Fatalf("call %s: %d ledger rows", id, len(calls))
		}
		r := calls[0]
		if r.Lane != core.LaneBatch || r.Vendor != "fake-b" || r.Attempt != 1 || r.Status != "ok" || r.CostUSD <= 0 ||
			r.Operation != "support.summarize" || r.JobID != job.ID {
			t.Errorf("ledger row %+v", r)
		}
	}
}
