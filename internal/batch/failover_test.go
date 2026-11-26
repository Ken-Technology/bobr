// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// failoverRoute is small-1's route on two OpenAI-shaped fake vendors: tier 0 vendor-a on sync and on batch, tier 1
// vendor-b on sync and on batch, each batch entry at half the sync price.
const failoverRoute = `{"route":[{"vendors":[{"vendor":"vendor-a","vendor_model":"small-1"},` +
	`{"vendor":"vendor-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"vendor-b","vendor_model":"small-1"},` +
	`{"vendor":"vendor-b","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]}]}`

// failoverSpec is a job of support.reply within 24 hours on the batch and sync lanes.
const failoverSpec = `{"operation":"support.reply","within":"24h","lanes":["batch","sync"]}`

// newFailover is a server whose scheduler rounds the test runs itself, with two fake vendors that both speak
// OpenAI's batch API through bobr's own adapter: vendor-a and vendor-b, each with a batch block of expected and
// cancel minutes 1, and small-1 routed on them by failoverRoute.
func newFailover(t *testing.T) (h *sched, a, b *fakevendor.Vendor) {
	t.Helper()
	h = &sched{clock: &shiftClock{}}
	h.srv = servertest.Start(t, func(p *api.Parts) {
		p.Clock = h.clock
		p.Bind = append(p.Bind, func(a *api.API) { h.api = a })
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == batch.JobName {
				h.job = j
				return true
			}
			return false
		})
	})
	if h.job.Run == nil || h.api == nil {
		t.Fatal("the server has no batch.scheduler job")
	}
	a, b = fakevendor.Start(t), fakevendor.Start(t)
	for name, v := range map[string]*fakevendor.Vendor{"vendor-a": a, "vendor-b": b} {
		h.srv.MustCLI(t, "vendor", "add", name, "--adapter", "openai", "--base-url", v.URL+"/v1")
		h.srv.MustCLI(t, "vendor", "key", "set", name, "--value", "sk-"+name)
		v.Key = "sk-" + name
		h.srv.MustCLI(t, "set", "vendor", name, "--patch", `{"batch":{"expected_minutes":1,"cancel_minutes":1}}`, "--reason", "r")
	}
	h.srv.MustCLI(t, "model", "add", "small-1", "--tier", "vendor-a", "--tier", "vendor-b", "--price-input", "1", "--price-output", "2")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", failoverRoute, "--reason", "r")
	h.srv.MustCLI(t, "group", "add", "support")
	h.srv.MustCLI(t, "op", "add", "support.reply", "--group", "support", "--model", "small-1", "--max-tokens", "512")
	return h, a, b
}

// runFailover starts a 100-row job and runs rounds until it ends, at most 6, each past the vendor batches' next poll.
func runFailover(t *testing.T, h *sched) core.BatchJob {
	t.Helper()
	job := h.start(t, failoverSpec, hundredRows()...)
	for range 6 {
		h.round(t)
		if j := h.getJob(t, job.ID); j.State == core.JobCompleted {
			return *j
		}
		h.clock.add(31 * time.Second) // past the next poll, 30 seconds after a submit or a change
	}
	t.Fatalf("the job did not end: %+v", h.getJob(t, job.ID))
	return core.BatchJob{}
}

// A job on two fake vendors fails over end to end. A vendor batch on vendor-a that expires 30 rows: the job ends with
// 100 rows succeeded; its ledger holds 100 attempt-1 rows on vendor-a (70 ok, 30 expired at cost 0) and 30 attempt-2
// rows on vendor-b on lane batch, fell back; vendor-b got one vendor batch of those 30 rows, custom ids ending -2;
// and a rows_failed_over event names 30 rows from vendor-a@batch, before a planned event on vendor-b@batch. Then a
// vendor batch create on vendor-a that answers 500: 100 rows server_error at cost 0, 100 attempt-2 rows on
// vendor-b, and a vendor_failed event.
func TestFailoverEndToEnd(t *testing.T) {
	h, a, b := newFailover(t)

	// Expired rows move to another vendor.
	a.ScriptBatch(fakevendor.BatchScript{Expire: 30})
	job := runFailover(t, h)
	if job.Counts != (core.RowCounts{Total: 100, Succeeded: 100}) {
		t.Fatalf("job counts %+v", job.Counts)
	}
	counts := map[string]int{}
	for _, r := range h.ledgerRows(t, job.ID) {
		switch {
		case r.Attempt == 1 && r.Vendor == "vendor-a" && r.Lane == core.LaneBatch && r.Status == "ok" && r.CostUSD > 0 && !r.FellBack:
			counts["a ok"]++
		case r.Attempt == 1 && r.Vendor == "vendor-a" && r.Status == "error" && r.ErrorKind == core.ErrExpired && r.CostUSD == 0:
			counts["a expired"]++
		case r.Attempt == 2 && r.Vendor == "vendor-b" && r.Lane == core.LaneBatch && r.Status == "ok" && r.FellBack && r.CostUSD > 0:
			counts["b ok"]++
		default:
			t.Errorf("ledger row %+v", r)
		}
	}
	if want := map[string]int{"a ok": 70, "a expired": 30, "b ok": 30}; fmt.Sprint(counts) != fmt.Sprint(want) {
		t.Fatalf("ledger rows %v, want %v", counts, want)
	}
	sent := b.Batches()
	if len(sent) != 1 || sent[0].Rows != 30 {
		t.Fatalf("vendor-b's vendor batches %+v", sent)
	}
	for _, id := range sent[0].CustomIDs {
		if !strings.HasSuffix(id, "-2") {
			t.Errorf("vendor-b got custom id %s", id)
		}
	}
	events := h.events(t, job.ID)
	over := slices.IndexFunc(events, func(e core.BatchEvent) bool { return e.Kind == "rows_failed_over" })
	if over < 0 || events[over].Rows != 30 || !jsonEqual(events[over].Detail, `{"from":"vendor-a@batch","kind":"expired","rows":30}`) {
		t.Fatalf("no rows_failed_over event of 30 rows from vendor-a@batch: %+v", events)
	}
	next := slices.IndexFunc(events[over:], func(e core.BatchEvent) bool { return e.Kind == "planned" })
	var planned struct {
		Chunks []struct {
			Target string `json:"target"`
			Rows   int    `json:"rows"`
		} `json:"chunks"`
	}
	if next < 0 || json.Unmarshal(events[over+next].Detail, &planned) != nil || len(planned.Chunks) != 1 ||
		planned.Chunks[0].Target != "vendor-b@batch" || planned.Chunks[0].Rows != 30 {
		t.Fatalf("no planned event on vendor-b@batch after the failover: %+v", events[over:])
	}

	// A vendor batch fails as a whole.
	a.ScriptBatch(fakevendor.BatchScript{Fail: "create_500"})
	job = runFailover(t, h)
	if job.Counts != (core.RowCounts{Total: 100, Succeeded: 100}) {
		t.Fatalf("job counts %+v", job.Counts)
	}
	counts = map[string]int{}
	for _, r := range h.ledgerRows(t, job.ID) {
		switch {
		case r.Attempt == 1 && r.Vendor == "vendor-a" && r.Status == "error" && r.ErrorKind == core.ErrServer && r.CostUSD == 0:
			counts["a server_error"]++
		case r.Attempt == 2 && r.Vendor == "vendor-b" && r.Lane == core.LaneBatch && r.Status == "ok" && r.FellBack:
			counts["b ok"]++
		default:
			t.Errorf("ledger row %+v", r)
		}
	}
	if want := map[string]int{"a server_error": 100, "b ok": 100}; fmt.Sprint(counts) != fmt.Sprint(want) {
		t.Fatalf("ledger rows %v, want %v", counts, want)
	}
	failed := h.eventsOfKind(t, job.ID, "vendor_failed")
	var detail struct {
		Target  string         `json:"target"`
		Kind    core.ErrorKind `json:"kind"`
		Message string         `json:"message"`
		Rows    int            `json:"rows"`
	}
	if len(failed) != 1 || failed[0].Rows != 100 || json.Unmarshal(failed[0].Detail, &detail) != nil || detail.Target != "vendor-a@batch" ||
		detail.Kind != core.ErrServer || detail.Message == "" || detail.Rows != 100 {
		t.Fatalf("vendor_failed events %+v", failed)
	}
	if sent := b.Batches(); len(sent) != 2 || sent[1].Rows != 100 {
		t.Fatalf("vendor-b's vendor batches %+v", sent)
	}
}
