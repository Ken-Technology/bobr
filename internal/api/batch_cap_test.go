// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// capServer is a server whose scheduler rounds the test runs itself: the slice on two fake vendors, fake-a with
// a batch block expected within the hour, and small-1 with a batch entry on fake-a at half its sync price.
type capServer struct {
	srv *servertest.Server
	a   *fakevendor.Vendor
	job api.Job
	api *api.API
}

// capRoute is small-1's route: tier 0 fake-a on sync and on batch (input 0.5, output 1, half the sync price),
// tier 1 fake-b.
const capRoute = `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`

// newCapServer applies tweaks after its own.
func newCapServer(t *testing.T, tweaks ...func(*api.Parts)) *capServer {
	t.Helper()
	h := &capServer{}
	h.srv = servertest.Start(t, append([]func(*api.Parts){func(p *api.Parts) {
		p.Bind = append(p.Bind, func(a *api.API) { h.api = a })
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == batch.JobName {
				h.job = j
				return true
			}
			return false
		})
	}}, tweaks...)...)
	if h.job.Run == nil || h.api == nil {
		t.Fatal("the server has no batch.scheduler job")
	}
	h.a = fakevendor.Start(t)
	h.srv.RegisterSlice(t, h.a, fakevendor.Start(t))
	// A vendor batch expected within the hour, so the planner puts a job due within 24 hours on it.
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"expected_minutes":60}}`, "--reason", "cap test")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", capRoute, "--reason", "cap test")
	return h
}

// round runs one scheduler round, as the server's runner would.
func (h *capServer) round(t *testing.T) {
	t.Helper()
	if err := h.job.Run(context.Background(), h.api); err != nil {
		t.Fatalf("round: %v", err)
	}
}

// capRows is n chat rows of support.reply, one JSON object each.
func capRows(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf(`{"custom_id":"row-%d","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Reply to note %d."}]}]}}`, i, i)
	}
	return out
}

// createCapJob creates a draft of 100 rows due within 24 hours with the cap maxUSD, and answers its id.
func (h *capServer) createCapJob(t *testing.T, maxUSD string) string {
	t.Helper()
	return h.createJobOf(t, 100, maxUSD)
}

// createJobOf creates a draft of n rows due within 24 hours with the cap maxUSD, and answers its id.
func (h *capServer) createJobOf(t *testing.T, n int, maxUSD string) string {
	t.Helper()
	body := `{"spec":{"operation":"support.reply","within":"24h","max_cost_usd":` + maxUSD + `},"rows":[` +
		strings.Join(capRows(n), ",") + `]}`
	resp, b := h.srv.Do(t, "POST", "/v1/batch/jobs", body)
	var job core.BatchJob
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(b, &job) != nil || job.ID == "" {
		t.Fatalf("create: %d %s", resp.StatusCode, b)
	}
	return job.ID
}

// getJob reads the job through the API.
func (h *capServer) getJob(t *testing.T, id string) core.BatchJob {
	t.Helper()
	resp, b := h.srv.Do(t, "GET", "/v1/batch/jobs/"+id, "")
	var job core.BatchJob
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &job) != nil {
		t.Fatalf("get job %s: %d %s", id, resp.StatusCode, b)
	}
	return job
}

// plannedAt reads the estimate out of a start refusal's message.
var plannedAt = regexp.MustCompile(`is planned at ([0-9.]+) USD`)

// A start over the job's max_cost_usd is refused 409 budget_exceeded, kind budget, with the plan's estimate in the
// message; the job stays a draft and no vendor batch is sent.
func TestStartOverCapIsRefused(t *testing.T) {
	h := newCapServer(t)
	id := h.createCapJob(t, "0.000001")

	resp, b := h.srv.Do(t, "POST", "/v1/batch/jobs/"+id+"/start", "")
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Kind    string `json:"kind"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatalf("start: %d %s: %v", resp.StatusCode, b, err)
	}
	if resp.StatusCode != http.StatusConflict || e.Error.Code != "budget_exceeded" || e.Error.Kind != "budget" {
		t.Fatalf("start: %d %s, want 409 budget_exceeded with kind budget", resp.StatusCode, b)
	}
	m := plannedAt.FindStringSubmatch(e.Error.Message)
	if m == nil || !strings.HasPrefix(e.Error.Message, "job "+id+" ") ||
		!strings.HasSuffix(e.Error.Message, ", over its max_cost_usd of 0.000001 USD") {
		t.Fatalf("message %q, want the job, its estimate and max_cost_usd of 0.000001 USD", e.Error.Message)
	}
	if est, err := strconv.ParseFloat(m[1], 64); err != nil || est <= 0.000001 {
		t.Errorf("estimate %q, want a number above the cap", m[1])
	}

	if job := h.getJob(t, id); job.State != core.JobDraft || job.StartedAt != nil || job.DeadlineAt != nil {
		t.Errorf("job after the refusal: state %s, started %v, deadline %v; want a draft", job.State, job.StartedAt, job.DeadlineAt)
	}
	h.round(t)
	if sent := h.a.Batches(); len(sent) != 0 {
		t.Errorf("fake-a received %d vendor batches, want none", len(sent))
	}
}

// bobr batch submit of a job over its --max-cost exits 5 and names budget_exceeded.
func TestSubmitOverCapExits5(t *testing.T) {
	h := newCapServer(t)
	path := filepath.Join(t.TempDir(), "rows.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(capRows(100), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := h.srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--within", "24h", "--max-cost", "0.000001")
	if code != cli.ExitAPI || !strings.Contains(errOut, "budget_exceeded") || !strings.Contains(errOut, "max_cost_usd of 0.000001 USD") {
		t.Errorf("submit over the cap: exit %d, stdout %q, stderr %q; want 5 and budget_exceeded", code, out, errOut)
	}
}

// The same job with a cap its plan stays under starts, and its rows reach a vendor batch on fake-a.
func TestStartUnderCapRuns(t *testing.T) {
	h := newCapServer(t)
	id := h.createCapJob(t, "100")

	resp, b := h.srv.Do(t, "POST", "/v1/batch/jobs/"+id+"/start", "")
	var job core.BatchJob
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &job) != nil || job.State != core.JobRunning {
		t.Fatalf("start: %d %s, want 200 and the job running", resp.StatusCode, b)
	}
	h.round(t)
	if sent := h.a.Batches(); len(sent) != 1 || sent[0].Rows != 100 {
		t.Errorf("fake-a received %+v, want one vendor batch of 100 rows", sent)
	}
}

// refusedAt starts the job, wants 409 budget_exceeded, and answers the estimate its message names.
func (h *capServer) refusedAt(t *testing.T, id string) float64 {
	t.Helper()
	resp, b := h.srv.Do(t, "POST", "/v1/batch/jobs/"+id+"/start", "")
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if resp.StatusCode != http.StatusConflict || json.Unmarshal(b, &e) != nil || e.Error.Code != "budget_exceeded" {
		t.Fatalf("start of %s: %d %s, want 409 budget_exceeded", id, resp.StatusCode, b)
	}
	m := plannedAt.FindStringSubmatch(e.Error.Message)
	if m == nil {
		t.Fatalf("message %q names no estimate", e.Error.Message)
	}
	est, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Fatalf("estimate %q: %v", m[1], err)
	}
	return est
}

// A vendor batch slot taken now frees later, so the estimate holds every row: with fake-a's one slot held by
// another job's vendor batch, a start over the cap is still refused.
func TestStartOverCapWithFullSlots(t *testing.T) {
	h := newCapServer(t)
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"max_active":1}}`, "--reason", "cap test")
	first := h.createCapJob(t, "0")
	if resp, b := h.srv.Do(t, "POST", "/v1/batch/jobs/"+first+"/start", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("start of the uncapped job: %d %s", resp.StatusCode, b)
	}
	h.round(t)
	if sent := h.a.Batches(); len(sent) != 1 {
		t.Fatalf("fake-a received %d vendor batches, want the uncapped job's one in its only slot", len(sent))
	}

	id := h.createCapJob(t, "0.000001")
	if est := h.refusedAt(t, id); est <= 0.000001 {
		t.Errorf("estimate %v, want the whole job's, above the cap", est)
	}
	if job := h.getJob(t, id); job.State != core.JobDraft {
		t.Errorf("job after the refusal: state %s, want a draft", job.State)
	}
}

// sampleStore reads at most sampleRows queued rows at a time: it stands in for a job with more queued rows than
// the scheduler reads in one round (50,000).
type sampleStore struct{ core.Store }

const sampleRows = 40

func (s sampleStore) QueuedRows(ctx context.Context, jobID string, limit int) ([]core.BatchRow, error) {
	return s.Store.QueuedRows(ctx, jobID, min(limit, sampleRows))
}

// The estimate holds every queued row, not only the rows one read holds: 100 rows read 40 at a time are priced at
// 100/40 of the first 40, which a job of those 40 rows alone is planned at.
func TestStartEstimateHoldsEveryRow(t *testing.T) {
	h := newCapServer(t, func(p *api.Parts) { p.Store = sampleStore{p.Store} })
	sample := h.refusedAt(t, h.createJobOf(t, sampleRows, "0.000001"))
	whole := h.refusedAt(t, h.createJobOf(t, 100, "0.000001"))
	if want := sample * 100 / sampleRows; math.Abs(whole-want) > 1e-12 {
		t.Errorf("100 rows planned at %v USD, want %v (%v for the first %d, times 100/%d)", whole, want, sample, sampleRows, sampleRows)
	}
}
