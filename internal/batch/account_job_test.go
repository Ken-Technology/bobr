// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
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

// newDemoSched is a sched on the batch demo's registry (examples/batch/demo.yaml), applied as an admin applies
// it, with fake-a and fake-b pointed at two fake vendors and the real openai batch adapter: fake-a runs each
// vendor batch as OpenAI's Batch API does. edit, when set, changes the demo's text before it is applied.
func newDemoSched(t *testing.T, edit func(string) string) *sched {
	t.Helper()
	h := &sched{clock: &shiftClock{}}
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
	h.a, h.b = fakevendor.Start(t), fakevendor.Start(t)
	demo, err := os.ReadFile("../../examples/batch/demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.NewReplacer("http://fake-a:9901/v1", h.a.URL+"/v1", "http://fake-b:9902", h.b.URL).Replace(string(demo))
	if edit != nil {
		text = edit(text)
	}
	path := filepath.Join(t.TempDir(), "demo.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.MustCLI(t, "apply", path, "--reason", "batch demo")
	return h
}

// demoRows are the first n rows of examples/batch/rows-100.jsonl.
func demoRows(t *testing.T, n int) []string {
	t.Helper()
	b, err := os.ReadFile("../../examples/batch/rows-100.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < n {
		t.Fatalf("rows-100.jsonl has %d rows, want %d", len(lines), n)
	}
	return lines[:n]
}

// onBatch is a job of support.summarize on the batch lane only.
const onBatch = `{"operation":"support.summarize","lanes":["batch"]}`

// runToEnd runs rounds, the clock moved past the job's next tick and its vendor batch's next poll each time,
// until the job is completed or canceled.
func (h *sched) runToEnd(t *testing.T, jobID string) {
	t.Helper()
	for range 30 {
		h.round(t)
		if j := h.getJob(t, jobID); j.State == core.JobCompleted || j.State == core.JobCanceled {
			return
		}
		h.clock.add(31 * time.Second)
	}
	t.Fatalf("job %+v did not end", h.getJob(t, jobID))
}

// shown is the job as `bobr batch show <id> --json` prints it.
func (h *sched) shown(t *testing.T, jobID string) core.BatchJob {
	t.Helper()
	out := h.srv.MustCLI(t, "batch", "show", jobID, "--json")
	var j core.BatchJob
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("batch show: %v\n%s", err, out)
	}
	return j
}

// shownLanes is the by_lane object of `bobr batch show <id> --json`, each lane's keys as printed.
func shownLanes(t *testing.T, h *sched, jobID string) map[string]map[string]any {
	t.Helper()
	out := h.srv.MustCLI(t, "batch", "show", jobID, "--json")
	var j struct {
		ByLane map[string]map[string]any `json:"by_lane"`
	}
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("batch show: %v\n%s", err, out)
	}
	return j.ByLane
}

// r9 is usd rounded to 9 decimals, as ledger costs are.
func r9(usd float64) float64 { return math.Round(usd*1e9) / 1e9 }

// figures checks one set of figures, the job's or a lane's: savings_usd is sync_equivalent_usd - cost_usd, after
// rounding to 9 decimals.
func figures(t *testing.T, what string, cost, sync, savings float64) {
	t.Helper()
	if r9(savings) != r9(sync-cost) {
		t.Errorf("%s: savings %v, want sync equivalent %v - cost %v", what, savings, sync, cost)
	}
}

// Acceptance step 19: a job of 100 rows run on fake-a@batch at half the sync price saves half of its sync
// equivalent: bobr batch show reports savings_usd equal to sync_equivalent_usd - cost_usd and to half of
// sync_equivalent_usd, in total and on the batch lane, which is not unpriced. A money rule.
func TestJobSavingsOnBatchLane(t *testing.T) {
	h := newDemoSched(t, nil)
	job := h.start(t, onBatch, demoRows(t, 100)...)
	h.runToEnd(t, job.ID)
	j := h.shown(t, job.ID)
	if j.State != core.JobCompleted || j.Counts.Succeeded != 100 {
		t.Fatalf("job %+v", j)
	}
	if recs := h.a.Batches(); len(recs) == 0 || recs[0].Rows == 0 {
		t.Fatalf("fake-a ran no vendor batch: %+v", recs)
	}
	lane, ok := j.ByLane[core.LaneBatch]
	if !ok || len(j.ByLane) != 1 || lane.Rows != 100 || lane.Attempts != 100 || lane.UnpricedLane {
		t.Fatalf("by lane %+v", j.ByLane)
	}
	for _, f := range []struct {
		what                string
		cost, sync, savings float64
	}{{"job", j.CostUSD, j.SyncEquivalentUSD, j.SavingsUSD}, {"batch lane", lane.CostUSD, lane.SyncEquivalentUSD, lane.SavingsUSD}} {
		if f.cost <= 0 || r9(f.sync) != r9(2*f.cost) || r9(f.savings) != r9(f.sync/2) {
			t.Errorf("%s: cost %v, sync equivalent %v, savings %v; want sync twice the cost and savings half of it",
				f.what, f.cost, f.sync, f.savings)
		}
		figures(t, f.what, f.cost, f.sync, f.savings)
	}
	if j.SupersededUSD != 0 || j.CostUSD != lane.CostUSD || j.SyncEquivalentUSD != lane.SyncEquivalentUSD {
		t.Errorf("job %+v, batch lane %+v", j, lane)
	}
	// The lane's JSON has its savings and no unpriced_lane.
	if raw := shownLanes(t, h, job.ID)[core.LaneBatch]; raw["savings_usd"] == nil || raw["unpriced_lane"] != nil {
		t.Errorf("batch show --json: the batch lane %v", raw)
	}
}

// A batch entry with no price of its own bills at the model's price: the job's sync equivalent is its cost, it
// saves nothing, and its batch lane says unpriced_lane. Both batch entries lose their price, as the planner would
// otherwise send the rows to the one still priced. A money rule: savings are never invented.
func TestJobSavingsUnpricedLane(t *testing.T) {
	h := newDemoSched(t, func(demo string) string {
		for _, vm := range []string{"s1", "small-one"} {
			priced := "          vendor_model: " + vm + "\n          lane: batch\n          price:\n            input: 0.50\n            output: 2.00\n"
			if !strings.Contains(demo, priced) {
				t.Fatalf("the demo has no priced batch entry of %s:\n%s", vm, demo)
			}
			demo = strings.Replace(demo, priced, "          vendor_model: "+vm+"\n          lane: batch\n", 1)
		}
		return demo
	})
	job := h.start(t, onBatch, demoRows(t, 20)...)
	h.runToEnd(t, job.ID)
	j := h.shown(t, job.ID)
	lane := j.ByLane[core.LaneBatch]
	if j.State != core.JobCompleted || j.Counts.Succeeded != 20 || lane.Rows != 20 || !lane.UnpricedLane {
		t.Fatalf("job %+v", j)
	}
	if j.CostUSD <= 0 || j.SyncEquivalentUSD != j.CostUSD || j.SavingsUSD != 0 || lane.SyncEquivalentUSD != lane.CostUSD ||
		lane.SavingsUSD != 0 {
		t.Errorf("cost %v, sync equivalent %v, savings %v; lane %+v: want no savings", j.CostUSD, j.SyncEquivalentUSD, j.SavingsUSD, lane)
	}
	if lanes := shownLanes(t, h, job.ID); lanes[core.LaneBatch]["unpriced_lane"] != true {
		t.Errorf("batch show --json: by_lane %v", lanes)
	}
}

// Attempts that billed nothing add 0 to the cost and to the sync equivalent. Every vendor batch create answers
// 500: each row fails on fake-a's batch, fails over to fake-b's, fails there and has no target left, so the job ends
// with 40 attempts and no money. Vendor batches whose last 4 rows expire, on both vendors, bill only the 6 answered:
// the job saves half of their sync price. Either way savings_usd is sync_equivalent_usd - cost_usd. A money rule.
func TestJobSavingsCountsFailedAttemptsAsZero(t *testing.T) {
	h := newDemoSched(t, nil)
	h.a.ScriptBatch(fakevendor.BatchScript{Fail: "create_500"})
	h.b.ScriptBatch(fakevendor.BatchScript{Fail: "create_500"})
	job := h.start(t, onBatch, demoRows(t, 20)...)
	h.runToEnd(t, job.ID)
	j := h.shown(t, job.ID)
	lane := j.ByLane[core.LaneBatch]
	if j.State != core.JobCompleted || j.Counts.Failed != 20 || lane.Attempts != 40 {
		t.Fatalf("job %+v", j)
	}
	if j.CostUSD != 0 || j.SyncEquivalentUSD != 0 || j.SavingsUSD != 0 || lane.CostUSD != 0 || lane.SyncEquivalentUSD != 0 {
		t.Errorf("job %+v: failed attempts must add 0", j)
	}
	figures(t, "failed job", j.CostUSD, j.SyncEquivalentUSD, j.SavingsUSD)

	h.a.ScriptBatch(fakevendor.BatchScript{Expire: 4})
	h.b.ScriptBatch(fakevendor.BatchScript{Expire: 4})
	rows := demoRows(t, 30)[20:]
	job = h.start(t, onBatch, rows...)
	h.runToEnd(t, job.ID)
	j = h.shown(t, job.ID)
	lane = j.ByLane[core.LaneBatch]
	if j.State != core.JobCompleted || j.Counts.Succeeded != 6 || j.Counts.Failed != 4 || lane.Attempts != 14 {
		t.Fatalf("job %+v", j)
	}
	answered := 0.0
	for _, r := range h.results(t, job.ID) {
		if r.State == core.RowSucceeded {
			answered += r.CostUSD
		} else if r.CostUSD != 0 || len(r.Attempts) != 2 || r.Attempts[0].CostUSD != 0 || r.Attempts[1].CostUSD != 0 {
			t.Errorf("expired row %+v billed", r)
		}
	}
	if answered <= 0 || r9(j.CostUSD) != r9(answered) || r9(j.SyncEquivalentUSD) != r9(2*answered) {
		t.Errorf("cost %v, sync equivalent %v; want %v and twice it", j.CostUSD, j.SyncEquivalentUSD, answered)
	}
	figures(t, "partly expired job", j.CostUSD, j.SyncEquivalentUSD, j.SavingsUSD)
	figures(t, "partly expired batch lane", lane.CostUSD, lane.SyncEquivalentUSD, lane.SavingsUSD)
}
