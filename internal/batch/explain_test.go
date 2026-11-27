// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// planDetail is a planned event's detail in the shape the scheduler writes: the chunks made, each target's cost,
// and the notes on the targets not used.
const planDetail = `{"chunks":[{"chunk_id":"c1","target":"fake-a@batch","rows":50}],` +
	`"targets":[{"target":{"vendor":"fake-a","vendor_model":"small-1","lane":"batch"},"rows":50,"at_risk":0,` +
	`"est_usd":0.01,"est_finish":"2026-01-01T00:05:00Z","stats_source":"prior"}],` +
	`"notes":[{"code":"no_capacity","target":{"vendor":"fake-b","vendor_model":"small-1","lane":"batch"},"rows":50}],` +
	`"est_usd":0.01,"stats_source":"prior"}`

// planEvent is a planned event's detail as the scheduler writes it.
type planEvent struct {
	Chunks      json.RawMessage  `json:"chunks"`
	Targets     []core.PlanTotal `json:"targets"`
	Notes       []core.PlanNote  `json:"notes"`
	Omitted     int              `json:"omitted"`
	EstUSD      float64          `json:"est_usd"`
	StatsSource string           `json:"stats_source"`
}

// planEventOf decodes a planned event's detail.
func planEventOf(t *testing.T, e core.BatchEvent) planEvent {
	t.Helper()
	var out planEvent
	if err := json.Unmarshal(e.Detail, &out); err != nil {
		t.Fatalf("planned event detail %s: %v", e.Detail, err)
	}
	return out
}

// reader is a key of role read in project.
func reader(project string) core.Principal {
	return core.Principal{Project: project, Name: "reader", Kind: "key", Role: core.RoleRead}
}

// storeJob stores a completed job of project with one row per custom id, through the store, so no part writes an
// event; it answers the job and each row's id by custom id.
func storeJob(t *testing.T, srv *servertest.Server, project string, customIDs ...string) (core.BatchJob, map[string]string) {
	t.Helper()
	job := core.BatchJob{ID: core.NewID(), Project: project, Operation: "support.reply", State: core.JobDraft, Source: core.JobSourceNative,
		Spec: core.BatchJobSpec{Operation: "support.reply"}, Open: true, CreatedBy: "maker", CreatedByKind: "key"}
	ids := map[string]string{}
	rows := make([]core.BatchRow, len(customIDs))
	for i, c := range customIDs {
		rows[i] = core.BatchRow{ID: core.NewID(), CustomID: c, Bytes: 8, Request: []byte("sealed-" + c)}
		ids[c] = rows[i].ID
	}
	out, _, err := srv.Store.CreateBatchJob(context.Background(), job, "", rows, core.BatchCaps{})
	if err != nil {
		t.Fatal(err)
	}
	sqlExec(t, srv, `UPDATE batch_jobs SET state = 'completed', open = false, ended_at = now() WHERE id = $1`, out.ID)
	return *out, ids
}

// addEvents appends one event per kind to the job, a second apart from at, each with its detail from details
// when it has one.
func addEvents(t *testing.T, srv *servertest.Server, jobID string, at time.Time, details map[string]string, kinds ...string) {
	t.Helper()
	for i, kind := range kinds {
		e := core.BatchEvent{JobID: jobID, At: at.Add(time.Duration(i) * time.Second), Kind: kind, Rows: 50, Node: "node-1"}
		if d, ok := details[kind]; ok {
			e.Detail = json.RawMessage(d)
		}
		if err := srv.Store.AddBatchEvent(context.Background(), e); err != nil {
			t.Fatalf("event %s: %v", kind, err)
		}
	}
}

func kindsOf(es []core.BatchEvent) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Kind
	}
	return out
}

func explain(t *testing.T, srv *servertest.Server, p core.Principal, jobID, customID string) (*core.BatchExplain, error) {
	t.Helper()
	ex := srv.Parts.Batch.Explainer
	if ex == nil {
		t.Fatal("the server has no batch explainer")
	}
	return ex.Explain(context.Background(), p, jobID, customID)
}

// The explain answers every event oldest first with its detail as written, the planned events as the plans,
// and the cancel_ahead, escalated and budget_exceeded events as the escalations (acceptance step 7's order).
func TestExplainSplitsEvents(t *testing.T) {
	srv := servertest.Start(t)
	job, _ := storeJob(t, srv, srv.Project, "a")
	details := map[string]string{
		"planned":      planDetail,
		"submitted":    `{"vendor_batch_id":"vb-1"}`,
		"cancel_ahead": `{"target":"fake-a@batch","reason":"late"}`,
		"escalated":    `{"from":"fake-a@batch","to":"fake-a@sync","est_usd":0.02}`,
	}
	kinds := []string{"planned", "submitted", "cancel_ahead", "escalated", "completed"}
	addEvents(t, srv, job.ID, time.Now().UTC().Add(-time.Hour), details, kinds...)

	out, err := explain(t, srv, reader(srv.Project), job.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Job.ID != job.ID || out.Job.State != core.JobCompleted {
		t.Fatalf("job %+v", out.Job)
	}
	if got := kindsOf(out.Events); !slices.Equal(got, kinds) {
		t.Fatalf("events %v, want %v", got, kinds)
	}
	for i, e := range out.Events {
		want, ok := details[e.Kind]
		switch {
		case ok && !jsonEqual(e.Detail, want):
			t.Errorf("event %s: detail %s, want %s", e.Kind, e.Detail, want)
		case !ok && e.Detail != nil:
			t.Errorf("event %s: detail %s, want none", e.Kind, e.Detail)
		}
		if e.JobID != job.ID || e.Rows != 50 || e.Node != "node-1" || (i > 0 && !e.At.After(out.Events[i-1].At)) {
			t.Errorf("event %d: %+v", i, e)
		}
	}
	if len(out.Plans) != 1 || out.Plans[0].Kind != "planned" || out.Plans[0].ID != out.Events[0].ID || !jsonEqual(out.Plans[0].Detail, planDetail) {
		t.Fatalf("plans %+v", out.Plans)
	}
	if got := kindsOf(out.Escalations); !slices.Equal(got, []string{"cancel_ahead", "escalated"}) {
		t.Fatalf("escalations %v", got)
	}
	if out.Row != nil || out.Calls != nil || out.CallID != "" {
		t.Fatalf("an explain without a row answers row %+v, calls %+v, call id %q", out.Row, out.Calls, out.CallID)
	}
	if out.Chunks == nil {
		t.Fatal("chunks is nil, want []")
	}

	// budget_exceeded is an escalation too; a job with no event answers empty lists, never null.
	addEvents(t, srv, job.ID, time.Now().UTC(), nil, "budget_exceeded")
	if out, err = explain(t, srv, reader(srv.Project), job.ID, ""); err != nil || len(out.Escalations) != 3 || out.Escalations[2].Kind != "budget_exceeded" {
		t.Fatalf("with budget_exceeded: %v, %+v", err, out)
	}
	bare, _ := storeJob(t, srv, srv.Project)
	if out, err = explain(t, srv, reader(srv.Project), bare.ID, ""); err != nil || out.Events == nil || out.Plans == nil || out.Escalations == nil {
		t.Fatalf("a job with no events: %v, %+v", err, out)
	}
}

// A job of another project is not found, the same as one that does not exist; so is another call key's job.
func TestExplainOtherProject(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	admin := core.APIKey{ID: core.NewID(), Project: "p2", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_p2"}
	if _, err := srv.Store.CreateProject(ctx, "p2", admin, "hash-p2", false); err != nil {
		t.Fatal(err)
	}
	job, _ := storeJob(t, srv, "p2", "a")
	addEvents(t, srv, job.ID, time.Now().UTC(), nil, "completed")

	if _, err := explain(t, srv, reader(srv.Project), job.ID, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("project demo explains p2's job: %v, want not found", err)
	}
	if _, err := explain(t, srv, reader(srv.Project), job.ID, "a"); !errors.Is(err, core.ErrNotFound) || strings.Contains(err.Error(), "row") {
		t.Fatalf("project demo explains a row of p2's job: %v, want the job not found", err)
	}
	if out, err := explain(t, srv, reader("p2"), job.ID, ""); err != nil || len(out.Events) != 1 {
		t.Fatalf("p2 explains its own job: %v", err)
	}
	other := core.Principal{Project: "p2", Name: "other", Kind: "key", Role: core.RoleCall}
	if _, err := explain(t, srv, other, job.ID, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another call key: %v, want not found", err)
	}
	if _, err := explain(t, srv, reader(srv.Project), core.NewID(), ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("no such job: %v, want not found", err)
	}
}

// A job of 3 rows run to its end on fake-a's batch lane: the second row's explain answers its id as the call id,
// its state, and exactly its ledger row, attempt 1 on lane batch at fake-a; and no row text.
func TestExplainRowAttempts(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	h.pollAgain(t, job.ID)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted {
		t.Fatalf("job %s, want completed", j.State)
	}
	h.srv.Settle(t)
	var rowID string
	if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT id::text FROM batch_rows WHERE job_id = $1 AND custom_id = 'b'`,
		job.ID).Scan(&rowID); err != nil {
		t.Fatal(err)
	}

	out, err := explain(t, h.srv, reader(h.srv.Project), job.ID, "b")
	if err != nil {
		t.Fatal(err)
	}
	if out.CallID != rowID || out.Row == nil || out.Row.CustomID != "b" || out.Row.State != core.RowSucceeded {
		t.Fatalf("call id %q, row %+v; want %q succeeded", out.CallID, out.Row, rowID)
	}
	if len(out.Calls) != 1 {
		t.Fatalf("%d ledger rows, want 1: %+v", len(out.Calls), out.Calls)
	}
	c := out.Calls[0]
	if c.CallID != rowID || c.Attempt != 1 || c.Lane != core.LaneBatch || c.Vendor != "fake-a" || c.JobID != job.ID {
		t.Fatalf("ledger row %+v", c)
	}
	if len(out.Row.Attempts) != 1 || !reflect.DeepEqual(out.Row.Attempts[0], core.BatchAttemptOf(c)) || out.Row.Lane != core.LaneBatch || out.Row.CostUSD != c.CostUSD {
		t.Fatalf("row attempts %+v, lane %q, cost %v", out.Row.Attempts, out.Row.Lane, out.Row.CostUSD)
	}
	if out.Row.Response != nil || out.Row.Embedding != nil {
		t.Fatal("the explain holds the row's answer")
	}
	if len(out.Plans) == 0 || len(out.Chunks) != 1 || out.Chunks[0].Lane != core.LaneBatch {
		t.Fatalf("plans %+v, chunks %+v", out.Plans, out.Chunks)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "text of") || strings.Contains(string(b), "messages") {
		t.Fatalf("the explain holds row text: %s", b)
	}
}

// A row's attempts across lanes come back in attempt order, whatever order the ledger answers them in, and
// another call's rows are left out.
func TestExplainRowAcrossLanes(t *testing.T) {
	srv := servertest.Start(t)
	job, ids := storeJob(t, srv, srv.Project, "r1", "r2")
	sqlExec(t, srv, `UPDATE batch_rows SET state = 'succeeded', lane = 'sync' WHERE job_id = $1 AND custom_id = 'r1'`, job.ID)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	ledger := func(callID string, attempt int, lane, status string, kind core.ErrorKind, cost float64, at time.Time) core.CallRow {
		return core.CallRow{ID: core.NewID(), CallID: callID, Attempt: attempt, Project: srv.Project, StartedAt: at,
			Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
			Status: status, ErrorKind: kind, CostUSD: cost, CostSource: core.CostNone, CacheStatus: core.CacheOff,
			Trusted: true, Source: core.SourceGateway, Lane: lane, JobID: job.ID, FellBack: attempt > 1}
	}
	rows := []core.CallRow{
		ledger(ids["r1"], 2, core.LaneSync, "ok", "", 0.002, start.Add(time.Minute)),
		ledger(ids["r1"], 1, core.LaneBatch, "error", core.ErrCanceled, 0, start),
		ledger(ids["r2"], 1, core.LaneBatch, "ok", "", 0.001, start),
	}
	if _, err := srv.Store.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}

	out, err := explain(t, srv, reader(srv.Project), job.ID, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if out.CallID != ids["r1"] || out.Row.State != core.RowSucceeded {
		t.Fatalf("call id %q, row %+v", out.CallID, out.Row)
	}
	var got []string
	for _, c := range out.Calls {
		got = append(got, fmt.Sprintf("%d %s %s %s", c.Attempt, c.Lane, c.Status, c.ErrorKind))
	}
	if want := []string{"1 batch error canceled", "2 sync ok "}; !slices.Equal(got, want) {
		t.Fatalf("ledger rows %q, want %q", got, want)
	}
	var attempts []string
	for _, a := range out.Row.Attempts {
		attempts = append(attempts, fmt.Sprintf("%d %s", a.Attempt, a.Lane))
	}
	if !slices.Equal(attempts, []string{"1 batch", "2 sync"}) || out.Row.Lane != core.LaneSync || out.Row.CostUSD != 0.002 {
		t.Fatalf("row attempts %q, lane %q, cost %v", attempts, out.Row.Lane, out.Row.CostUSD)
	}

	// A row with no attempt yet answers its id and state, and an empty attempt list.
	if out, err = explain(t, srv, reader(srv.Project), job.ID, "r2"); err != nil || len(out.Calls) != 1 {
		t.Fatalf("r2: %v, %+v", err, out)
	}
	fresh, freshIDs := storeJob(t, srv, srv.Project, "q")
	out, err = explain(t, srv, reader(srv.Project), fresh.ID, "q")
	if err != nil || out.CallID != freshIDs["q"] || out.Row.State != core.RowQueued || out.Row.Attempts == nil || len(out.Row.Attempts) != 0 || len(out.Calls) != 0 {
		t.Fatalf("a queued row: %v, %+v", err, out)
	}
}

// An unknown custom_id is not found naming it; once the job's results expired and its rows were deleted, the
// row is not found as expired, and the explain without a row still answers the events.
func TestExplainUnknownAndExpiredRow(t *testing.T) {
	srv := servertest.Start(t)
	job, _ := storeJob(t, srv, srv.Project, "a", "b")
	addEvents(t, srv, job.ID, time.Now().UTC().Add(-time.Hour), nil, "planned", "completed")

	_, err := explain(t, srv, reader(srv.Project), job.ID, "zzz")
	if want := "row zzz is not in job " + job.ID; !errors.Is(err, core.ErrNotFound) || err.Error() != want {
		t.Fatalf("unknown row: %v, want not found %q", err, want)
	}

	sqlExec(t, srv, `DELETE FROM batch_rows WHERE job_id = $1`, job.ID)
	sqlExec(t, srv, `UPDATE batch_jobs SET results_expire_at = now() - interval '1 hour' WHERE id = $1`, job.ID)
	// Once the rows are deleted, a row that was in the job and one that never was answer alike: expired.
	for _, id := range []string{"a", "zzz"} {
		_, err = explain(t, srv, reader(srv.Project), job.ID, id)
		if want := "row " + id + " of job " + job.ID + " is no longer stored: the job's results expired"; !errors.Is(err, core.ErrNotFound) || err.Error() != want {
			t.Fatalf("expired row %s: %v, want not found %q", id, err, want)
		}
	}
	out, err := explain(t, srv, reader(srv.Project), job.ID, "")
	if err != nil || !slices.Equal(kindsOf(out.Events), []string{"planned", "completed"}) {
		t.Fatalf("an expired job's explain: %v, %+v", err, out)
	}
}

// The explain answers at most the cap of events and the cap of chunks, the oldest of each.
func TestExplainCapsEvents(t *testing.T) {
	batch.SetExplainMaxEvents(t, 3)
	batch.SetExplainMaxChunks(t, 2)
	srv := servertest.Start(t)
	job, _ := storeJob(t, srv, srv.Project)
	kinds := []string{"created", "started", "planned", "submitted", "completed"}
	addEvents(t, srv, job.ID, time.Now().UTC().Add(-time.Hour), nil, kinds...)
	var chunkIDs []string
	for i := range 4 {
		id := core.NewID()
		chunkIDs = append(chunkIDs, id)
		sqlExec(t, srv, `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state, created_at)
			VALUES ($1, $2, $3, 'sync', 'small-1', 'fake-a', 'small-1', 'ended', now() - make_interval(hours => $4))`,
			id, job.ID, srv.Project, 4-i)
	}
	out, err := explain(t, srv, reader(srv.Project), job.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := kindsOf(out.Events); !slices.Equal(got, kinds[:3]) {
		t.Fatalf("events %v, want the 3 oldest %v", got, kinds[:3])
	}
	if len(out.Plans) != 1 {
		t.Fatalf("plans %+v, want the planned event among the 3", out.Plans)
	}
	got := make([]string, len(out.Chunks))
	for i, c := range out.Chunks {
		got[i] = c.ID
	}
	if !slices.Equal(got, chunkIDs[:2]) {
		t.Fatalf("chunks %v, want the 2 oldest %v", got, chunkIDs[:2])
	}
}

// A plan decision carries its cost and feasibility table. A job due in 5 minutes cannot use fake-a's vendor batch,
// whose turnaround is an hour, so its rows go to sync; its planned event, in explain's plans, says what each target
// that got rows was to cost and when it was to finish, and that the batch target was too slow.
func TestExplainPlanCostAndFeasibility(t *testing.T) {
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Executor = batch.NoExecutor }) // the sync rows fail at once
	h := newSched(t, `{"expected_minutes":60}`)
	job := h.start(t, `{"operation":"support.reply","within":"5m","lanes":["batch","sync"]}`, chatRows("a", "b", "c")...)
	h.round(t)

	out, err := explain(t, h.srv, reader(h.srv.Project), job.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Plans) != 1 {
		t.Fatalf("plans %+v, want one", out.Plans)
	}
	plan := planEventOf(t, out.Plans[0])
	rows, sum := 0, 0.0
	for _, tg := range plan.Targets {
		if tg.Target.Lane != core.LaneSync || tg.Rows == 0 || tg.EstUSD <= 0 || tg.EstFinish.IsZero() || tg.StatsSource == "" {
			t.Errorf("target %+v, want a sync target with its rows, cost, finish and stats source", tg)
		}
		rows += tg.Rows
		sum += tg.EstUSD
	}
	if rows != 3 || len(plan.Targets) == 0 {
		t.Fatalf("targets %+v, want the 3 rows on sync", plan.Targets)
	}
	if plan.EstUSD <= 0 || math.Abs(plan.EstUSD-sum) > 1e-9 || plan.StatsSource == "" || plan.Omitted != 0 {
		t.Fatalf("plan est_usd %v (targets sum to %v), stats source %q, omitted %d", plan.EstUSD, sum, plan.StatsSource, plan.Omitted)
	}
	slow := core.TargetKey{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch}
	if !slices.ContainsFunc(plan.Notes, func(n core.PlanNote) bool {
		return n.Code == "batch_too_slow" && n.Target != nil && *n.Target == slow && n.Rows == 3
	}) {
		t.Fatalf("notes %+v, want batch_too_slow on fake-a@batch for 3 rows", plan.Notes)
	}
	if strings.Contains(string(out.Plans[0].Detail), "text of") {
		t.Fatalf("the planned event holds row text: %s", out.Plans[0].Detail)
	}
}
