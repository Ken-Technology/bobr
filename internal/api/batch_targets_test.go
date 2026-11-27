// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// targetsRoute is the batch demo's small-1 route: tier 0 fake-a on sync, flex and batch; tier 1 fake-b on sync and
// batch; flex and batch at half the sync price.
const targetsRoute = `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"s1","lane":"sync"},` +
	`{"vendor":"fake-a","vendor_model":"s1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":2}},` +
	`{"vendor":"fake-a","vendor_model":"s1","lane":"batch","price":{"input":0.5,"output":2}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-one","lane":"sync"},` +
	`{"vendor":"fake-b","vendor_model":"small-one","lane":"batch","price":{"input":0.5,"output":2}}]}]}`

// targetsServer is a server with the demo's vendors and small-1 route, and what a dozen vendor batches on
// fake-a@batch left: 12 ended in the last hour (8 never cancelled, 10 to 45 seconds each; 4 cancelled), one still
// running, and 100 batch-lane ledger rows, 30 of them expired. fake-b@batch has run nothing.
func targetsServer(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"expected_minutes":1,"cancel_minutes":1}}`, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"batch":{"api":"anthropic","expected_minutes":1,"cancel_minutes":1}}`, "--reason", "r")
	srv.MustCLI(t, "set", "model", "small-1", "--patch", targetsRoute, "--reason", "r")

	ctx := context.Background()
	job, _, err := srv.Store.CreateBatchJob(ctx, core.BatchJob{ID: core.NewID(), Project: srv.Project, Operation: "support.reply",
		State: core.JobDraft, Source: core.JobSourceNative, Spec: core.BatchJobSpec{Operation: "support.reply"}, Open: true,
		CreatedBy: "fixture", CreatedByKind: "key"}, "", nil, core.BatchCaps{})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().UTC().Add(-time.Hour)
	chunk := func(state core.ChunkState, submitted time.Time, canceled *time.Time) {
		t.Helper()
		if _, err := srv.Store.Pool().Exec(ctx, `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model,
			state, submitted_at, cancel_requested_at, ended_at) VALUES ($1, $2, $3, 'batch', 'small-1', 'fake-a', 's1', $4, $5, $6, $7)`,
			core.NewID(), job.ID, srv.Project, string(state), submitted, canceled, end); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 8 {
		chunk(core.ChunkEnded, end.Add(-time.Duration(10+5*i)*time.Second), nil)
	}
	cancel := end.Add(-20 * time.Second)
	for range 4 {
		chunk(core.ChunkEnded, end.Add(-time.Hour), &cancel)
	}
	chunk(core.ChunkRunning, end, nil)

	var rows []core.CallRow
	for i := range 100 {
		id := core.NewID()
		r := core.CallRow{ID: id, CallID: id, Attempt: 1, Project: srv.Project, StartedAt: end, Operation: "support.reply",
			Group: "support", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "s1", Status: "ok",
			CostSource: core.CostNone, CacheStatus: core.CacheOff, Trusted: true, Source: "gateway", Lane: core.LaneBatch, JobID: job.ID}
		if i < 30 {
			r.Status, r.ErrorKind = "error", core.ErrExpired
		}
		rows = append(rows, r)
	}
	if n, err := srv.Store.InsertCalls(ctx, rows); err != nil || n != 100 {
		t.Fatalf("InsertCalls: %d, %v", n, err)
	}
	return srv
}

// targetsAnswer decodes a BatchTargetList and finds each target by vendor@lane.
func targetsAnswer(t *testing.T, body []byte) map[string]core.TargetView {
	t.Helper()
	var ans struct {
		Targets []core.TargetView `json:"targets"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	out := map[string]core.TargetView{}
	for _, v := range ans.Targets {
		out[v.Target.String()] = v
	}
	return out
}

// GET /admin/v1/batch/targets?model=small-1 shows the five entries of small-1: fake-a@batch measured from its 12
// ended batches and its ledger rows, fake-b@batch on its priors, and the sync and flex entries with no in-flight
// count or max_active. A call key is refused and an unknown model is not found.
func TestBatchTargetsRoute(t *testing.T) {
	srv := targetsServer(t)
	read := "Bearer " + tenancyKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/admin/v1/batch/targets?model=small-1", "", "Authorization", read)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("targets: %d %s", resp.StatusCode, body)
	}
	got := targetsAnswer(t, body)
	if len(got) != 5 {
		t.Fatalf("targets = %s, want the five entries of small-1", body)
	}
	a := got["fake-a@batch"]
	if s := a.Stats; s.Source != "measured" || s.Samples != 12 || s.RowFailRate != 0.3 || s.TurnaroundP95S <= 0 || s.TurnaroundP95S >= 60 ||
		s.CancelS != 20 {
		t.Errorf("fake-a@batch stats = %+v, want measured over 12 samples, failure rate 0.3, p95 under 60 s, cancel 20 s", s)
	}
	if a.Model != "small-1" || a.Tier != 0 || a.Target.VendorModel != "s1" || a.InFlight != 1 || a.MaxActive != 20 {
		t.Errorf("fake-a@batch = %+v, want small-1 tier 0 s1 with 1 in flight of 20", a)
	}
	if b := got["fake-b@batch"]; b.Stats.Source != "prior" || b.Stats.Samples != 0 || b.Stats.TurnaroundP95S != 60 ||
		b.Tier != 1 || b.InFlight != 0 || b.MaxActive != 20 {
		t.Errorf("fake-b@batch = %+v, want tier 1 on its priors (1 minute), 0 in flight of 20", b)
	}
	for _, k := range []string{"fake-a@sync", "fake-a@flex", "fake-b@sync"} {
		v := got[k]
		if v.MaxActive != 0 || v.InFlight != 0 || v.Stats.Source != "prior" || v.Stats.LatencyP50MS == 0 || v.Stats.TurnaroundS != 0 {
			t.Errorf("%s = %+v, want max_active 0 and latency priors only", k, v)
		}
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/batch/targets?vendor=fake-b", "", "Authorization", read)
	if got := targetsAnswer(t, body); resp.StatusCode != http.StatusOK || len(got) != 2 || got["fake-b@batch"].Model != "small-1" {
		t.Errorf("vendor fake-b: %d %s, want its two entries", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/batch/targets?vendor=fake-x", "", "Authorization", read)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"targets":[]}` {
		t.Errorf("no target: %d %s, want an empty list", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/batch/targets", "", "Authorization", "Bearer "+tenancyKey(t, srv, "app", core.RoleCall))
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/batch/targets?model=big-9", "", "Authorization", read)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
}

// bobr batch targets --json prints the route's answer; without it, a table naming each target and its source.
// It is the MCP tool batch_targets.
func TestBatchTargetsCommand(t *testing.T) {
	srv := targetsServer(t)
	_, body := srv.Do(t, "GET", "/admin/v1/batch/targets?model=small-1", "")
	var route, printed any
	if err := json.Unmarshal(body, &route); err != nil {
		t.Fatal(err)
	}
	out := srv.MustCLI(t, "batch", "targets", "--model", "small-1", "--json")
	if err := json.Unmarshal([]byte(out), &printed); err != nil || !reflect.DeepEqual(printed, route) {
		t.Fatalf("--json printed %s (%v), want the route's answer %s", out, err, body)
	}

	table := srv.MustCLI(t, "batch", "targets", "--model", "small-1")
	var batchLine string
	for _, line := range strings.Split(table, "\n") {
		if strings.HasPrefix(line, "fake-a@batch ") {
			batchLine = line
		}
	}
	if !strings.HasPrefix(table, "TARGET") || !strings.Contains(batchLine, "measured") || !strings.Contains(batchLine, "30%") ||
		!strings.Contains(batchLine, "1/20") || !strings.Contains(table, "fake-b@batch") {
		t.Errorf("table:\n%s\nwant a header and fake-a@batch measured, 30%% failed, 1/20 in flight", table)
	}
	if out := srv.MustCLI(t, "batch", "targets", "--vendor", "fake-x"); strings.TrimSpace(out) != "no targets" {
		t.Errorf("no target: %q, want no targets", out)
	}

	cmd, _, ok := catalog.Find([]string{"batch", "targets"})
	if !ok || catalog.ToolName(cmd) != "batch_targets" || cmd.Write || cmd.Mutates {
		t.Errorf("the command: found %v, tool %q, write %v, mutates %v; want the read tool batch_targets", ok, catalog.ToolName(cmd),
			cmd.Write, cmd.Mutates)
	}
}

// With fake-a@batch measured, a plan of 100 rows within 24 hours reports its stats as measured.
func TestPlanUsesMeasuredStats(t *testing.T) {
	srv := targetsServer(t)
	var rows []string
	for i := range 100 {
		rows = append(rows, fmt.Sprintf(`{"custom_id":"r%d","request":{"messages":[{"role":"user","content":[{"type":"text","text":"row %d"}]}]}}`, i, i))
	}
	resp, body := srv.Do(t, "POST", "/v1/batch/plan", `{"spec":{"operation":"support.reply","within":"24h"},"rows":[`+strings.Join(rows, ",")+`]}`)
	if resp.StatusCode == http.StatusNotFound && strings.Contains(string(body), "is not built yet") {
		t.Skip("needs task 08")
	}
	var plan struct {
		StatsSource string `json:"stats_source"`
	}
	if err := json.Unmarshal(body, &plan); err != nil || resp.StatusCode != http.StatusOK || plan.StatsSource != "measured" {
		t.Errorf("plan: %d %s, want stats_source measured", resp.StatusCode, body)
	}
}
