// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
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

// embedDemo is a sched over the batch demo's registry (examples/batch/demo.yaml) with the batch adapters the
// slice registers: fake-a (OpenAI-shaped) is h.a and fake-b (Anthropic-shaped) the vendor answered, each a fake
// vendor here. h.mem is nil. The batch.scheduler job runs only when the test runs a round; the executor's calls
// are drained before the server and the fakes stop.
func embedDemo(t *testing.T) (*sched, *fakevendor.Vendor) {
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
	h.a = fakevendor.Start(t)
	b := fakevendor.Start(t)
	demo, err := os.ReadFile("../../examples/batch/demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	demo = []byte(strings.NewReplacer("http://fake-a:9901", h.a.URL, "http://fake-b:9902", b.URL).Replace(string(demo)))
	file := filepath.Join(t.TempDir(), "demo.yaml")
	if err := os.WriteFile(file, demo, 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.MustCLI(t, "apply", file, "--reason", "batch demo")
	// The demo's fakes take any key; these demand theirs, so the test proves each vendor's own key is sent.
	for name, v := range map[string]*fakevendor.Vendor{"fake-a": h.a, "fake-b": b} {
		v.Key = "sk-" + name
		h.srv.MustCLI(t, "vendor", "key", "set", name, "--value", v.Key)
		h.srv.MustCLI(t, "set", "vendor", name, "--patch", `{"key_ref":"`+name+`"}`, "--reason", "r")
	}
	t.Cleanup(func() { // registered last, so it runs first: the calls in flight end before the fakes stop
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		h.job.Drain(ctx)
	})
	return h, b
}

// embedJobRows are the rows of examples/batch/embed-50.jsonl, and the count of inputs of each by custom id.
func embedJobRows(t *testing.T) ([]string, map[string]int) {
	t.Helper()
	data, err := os.ReadFile("../../examples/batch/embed-50.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	inputs := map[string]int{}
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var r core.BatchRowIn
		if err := json.Unmarshal(line, &r); err != nil || r.Embed == nil || r.Request != nil {
			t.Fatalf("%s is not an embedding row: %v", line, err)
		}
		rows = append(rows, string(line))
		inputs[r.CustomID] = len(r.Embed.Input)
	}
	return rows, inputs
}

// embedRunToEnd runs rounds, each past the job's next tick and its chunks' next polls, until the job has ended.
// The executor runs sync rows in its own goroutines and a round never waits for them, so after each round it
// waits until the job's sync and flex chunks have ended.
func embedRunToEnd(t *testing.T, h *sched, jobID string) *core.BatchJob {
	t.Helper()
	for range 20 {
		h.round(t)
		h.settle(t, jobID)
		if j := h.getJob(t, jobID); j.State == core.JobCompleted || j.State == core.JobCanceled {
			return j
		}
		h.nextTick()
		for _, c := range h.chunks(t, jobID) {
			if c.NextPollAt != nil {
				h.clock.at(c.NextPollAt.Add(time.Second))
			}
		}
	}
	t.Fatalf("job %s did not end: %+v", jobID, h.getJob(t, jobID))
	return nil
}

// Acceptance step 16: the 50 embedding rows of docs.embed, due in 24 hours, run on fake-a's batch API as one
// vendor batch of /v1/embeddings lines. Each result holds one vector of the fake's dimension per input, and each
// row has one ledger row of type embedding on lane batch.
func TestEmbedJobOnBatchLane(t *testing.T) {
	h, b := embedDemo(t)
	rows, inputs := embedJobRows(t)
	job := h.start(t, `{"operation":"docs.embed","within":"24h"}`, rows...)
	end := embedRunToEnd(t, h, job.ID)
	if end.State != core.JobCompleted || end.Counts.Total != 50 || end.Counts.Succeeded != 50 {
		t.Fatalf("job %s, counts %+v", end.State, end.Counts)
	}

	s, body := call(t, h.srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results", "")
	var page core.BatchResultPage
	if err := json.Unmarshal(body, &page); s != http.StatusOK || err != nil || len(page.Results) != 50 {
		t.Fatalf("results %d: %.300s", s, body)
	}
	for _, r := range page.Results {
		if r.State != core.RowSucceeded || r.Lane != core.LaneBatch || r.Response != nil || r.Embedding == nil ||
			len(r.Embedding.Vectors) != inputs[r.CustomID] || inputs[r.CustomID] == 0 {
			t.Fatalf("result %s: %+v", r.CustomID, r)
		}
		for i, vec := range r.Embedding.Vectors {
			if len(vec) != 4 || vec[0] != float32(i+1)/2 {
				t.Fatalf("result %s: vector %d = %v", r.CustomID, i, vec)
			}
		}
	}

	sent := h.a.Batches()
	if len(sent) != 1 || sent[0].Rows != 50 || sent[0].Endpoint != "/v1/embeddings" || len(sent[0].URLs) != 50 {
		t.Fatalf("fake-a received %+v", sent)
	}
	for i, url := range sent[0].URLs {
		if url != "/v1/embeddings" {
			t.Fatalf("line %d has url %s", i, url)
		}
	}
	if n := len(b.Batches()); n != 0 {
		t.Fatalf("fake-b received %d batches", n)
	}

	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1`, job.ID); n != 50 {
		t.Fatalf("%d ledger rows, want 50", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND type = 'embedding' AND lane = 'batch'
		AND vendor = 'fake-a' AND status = 'ok' AND operation = 'docs.embed'`, job.ID); n != 50 {
		t.Fatalf("%d ledger rows of type embedding on fake-a@batch, want 50", n)
	}
}

// embedChatOnly stands in for the Anthropic batch adapter: its encoder table holds chat only, since the Anthropic
// batch API has no embeddings. Any call other than these three panics: the test proves none is made.
type embedChatOnly struct{ core.BatchAdapter }

func (embedChatOnly) Name() string { return "anthropic" }
func (embedChatOnly) Defaults() core.VendorBatch {
	return core.VendorBatch{API: "anthropic", MaxRows: 100_000, MaxBytes: 256 << 20, WindowHours: 24}
}
func (embedChatOnly) Types() []core.OperationType { return []core.OperationType{core.TypeChat} }

// The same job where emb-1's batch entry speaks the Anthropic batch API, which has no embeddings. The registry
// refuses an embedding model a vendor whose adapter is anthropic (fake-b); fake-a, its batch block naming the
// Anthropic API, keeps its batch entry, which the plan does not offer for embedding rows. The rows run on fake-a's
// sync lane through the executor and succeed, and no vendor receives a batch.
func TestEmbedRowsGetNoAnthropicBatch(t *testing.T) {
	t.Cleanup(batch.SwapAdapter("anthropic", embedChatOnly{}))
	h, b := embedDemo(t)
	_, errOut, code := h.srv.CLI(t, "set", "model", "emb-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"e1"},`+
		`{"vendor":"fake-b","vendor_model":"e1","lane":"batch","price":{"input":0.05}}]}]}`, "--reason", "r")
	if code == 0 || !strings.Contains(errOut, "vendor fake-b (adapter anthropic) does not serve embedding") {
		t.Fatalf("emb-1 on fake-b's batch: exit %d, %s", code, errOut)
	}
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"api":"anthropic"}}`, "--reason", "r")
	rows, _ := embedJobRows(t)
	job := h.start(t, `{"operation":"docs.embed","within":"24h"}`, rows...)
	end := embedRunToEnd(t, h, job.ID)
	if end.State != core.JobCompleted || end.Counts.Total != 50 || end.Counts.Succeeded != 50 {
		t.Fatalf("job %s, counts %+v", end.State, end.Counts)
	}
	for _, c := range h.chunks(t, job.ID) {
		if c.Lane != core.LaneSync || c.Vendor != "fake-a" {
			t.Fatalf("chunk on %s@%s: %+v", c.Vendor, c.Lane, c)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND lane = 'sync' AND state = 'succeeded'`,
		job.ID); n != 50 {
		t.Fatalf("%d rows succeeded on the sync lane, want 50", n)
	}
	if na, nb := len(h.a.Batches()), len(b.Batches()); na != 0 || nb != 0 {
		t.Fatalf("fake-a received %d batches and fake-b %d", na, nb)
	}
}
