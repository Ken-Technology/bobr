// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// thisOwner is the lease name of the server in this test process: its host and process id.
func thisOwner(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	return host + "/" + strconv.Itoa(os.Getpid())
}

// leasedRun writes a running run of suite smoke straight to the store, so no executor takes it, owned
// by owner with its heartbeat age ago.
func leasedRun(t *testing.T, e *evaltest.Env, executor, owner string, age time.Duration) *core.EvalRun {
	t.Helper()
	ctx := context.Background()
	obj, err := e.Srv.Store.GetObject(ctx, e.Srv.Project, core.KindSuite, "smoke")
	if err != nil {
		t.Fatal(err)
	}
	var suite core.SuiteSpec
	if err := json.Unmarshal(obj.Spec, &suite); err != nil {
		t.Fatal(err)
	}
	cand, err := core.ParseCandidate("variant:default")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	beat := now.Add(-age)
	run := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindRun, Suite: "smoke", SuiteVersion: obj.Version,
		Specs: core.RunSpecs{Suite: &suite}, Dataset: "gold", DatasetAsOf: &now, Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{cand}, Executor: executor, Status: core.RunRunning, CapUSD: 5, Owner: owner, HeartbeatAt: &beat,
		CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	return run
}

// loopRound runs one round of the eval loop name, as the server's job eval.<name> does.
func loopRound(t *testing.T, e *evaltest.Env, name string) {
	t.Helper()
	for _, job := range e.Srv.Parts.Evals.(*eval.Service).Jobs() {
		if job.Name == "eval."+name {
			if err := job.Run(context.Background(), nil); err != nil {
				t.Fatalf("a round of %s: %v", name, err)
			}
			return
		}
	}
	t.Fatalf("no loop %s", name)
}

func storedRun(t *testing.T, e *evaltest.Env, id string) *core.EvalRun {
	t.Helper()
	run, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestLeaseLoopIsPerProcess(t *testing.T) {
	e := smokeEnv(t, 1)
	for _, job := range e.Srv.Parts.Evals.(*eval.Service).Jobs() {
		switch job.Name {
		case "eval.leases":
			if job.Every != 15*time.Second || !job.PerProcess {
				t.Errorf("eval.leases every %s, per process %v; want 15s in every process", job.Every, job.PerProcess)
			}
		case "eval.expire":
			if job.Every != time.Hour || job.PerProcess {
				t.Errorf("eval.expire every %s, per process %v; want hourly, one process at a time", job.Every, job.PerProcess)
			}
		}
	}
}

func TestLeaseTakeover(t *testing.T) {
	e := smokeEnv(t, 10)
	run := leasedRun(t, e, core.ExecutorServer, "gone-host:1", 2*time.Minute)
	loopRound(t, e, "leases")
	got := e.Wait(t, run.ID)
	if got.Status != core.RunDone || got.Owner != thisOwner(t) || len(e.Results(t, run.ID)) != 10 {
		t.Fatalf("after one round: %s owned by %q with %d results; want done by %q with 10", got.Status, got.Owner,
			len(e.Results(t, run.ID)), thisOwner(t))
	}
}

// TestLeaseResumesOwnIdleRun: a run that names this process as its owner but that this process does
// not execute (a restarted container keeps its host and process id 1) is resumed by one round.
func TestLeaseResumesOwnIdleRun(t *testing.T) {
	e := smokeEnv(t, 10)
	run := leasedRun(t, e, core.ExecutorServer, thisOwner(t), 5*time.Second)
	loopRound(t, e, "leases")
	got := e.Wait(t, run.ID)
	if got.Status != core.RunDone || got.Owner != thisOwner(t) || len(e.Results(t, run.ID)) != 10 {
		t.Fatalf("after one round: %s owned by %q with %d results; want done by %q with 10", got.Status, got.Owner,
			len(e.Results(t, run.ID)), thisOwner(t))
	}
}

func TestLeaseKeepsFresh(t *testing.T) {
	e := smokeEnv(t, 10)
	run := leasedRun(t, e, core.ExecutorServer, "gone-host:1", 5*time.Second)
	loopRound(t, e, "leases")
	time.Sleep(300 * time.Millisecond) // a run handed to the executor would have started by now
	got := storedRun(t, e, run.ID)
	if got.Owner != "gone-host:1" || got.Status != core.RunRunning || len(e.Results(t, run.ID)) != 0 || len(e.Fake.Requests()) != 0 {
		t.Fatalf("a fresh lease: owner %q status %s, %d results; want gone-host:1's, running, none", got.Owner, got.Status, len(e.Results(t, run.ID)))
	}
}

func TestLeaseSkipsClientRuns(t *testing.T) {
	e := smokeEnv(t, 2)
	run := leasedRun(t, e, core.ExecutorClient, "gone-host:1", 2*time.Minute)
	loopRound(t, e, "leases")
	if got := storedRun(t, e, run.ID); got.Owner != "gone-host:1" || got.Status != core.RunRunning {
		t.Fatalf("a stale client run: owner %q status %s; want left alone", got.Owner, got.Status)
	}
}

func TestLeaseRenews(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 2, fakevendor.Rule{Reply: fakevendor.Reply{Text: "GOOD reply", Delay: 3 * time.Second}})
	run := e.StartRun(t, defaultRun)
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_runs SET heartbeat_at = now() - interval '30 seconds' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	before := storedRun(t, e, run.ID)
	loopRound(t, e, "leases")
	after := storedRun(t, e, run.ID)
	if after.Owner != thisOwner(t) || after.Status != core.RunRunning || !after.HeartbeatAt.After(before.HeartbeatAt.Add(20*time.Second)) {
		t.Fatalf("after one round: owner %q status %s heartbeat %s (was %s); want this process's, running, renewed",
			after.Owner, after.Status, after.HeartbeatAt, before.HeartbeatAt)
	}
	if got := e.Wait(t, run.ID); got.Status != core.RunDone {
		t.Fatalf("the run ended %s, want done", got.Status)
	}
}

func TestLeaseLostStopsWork(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 2, fakevendor.Rule{Reply: fakevendor.Reply{Text: "GOOD reply", Delay: 2 * time.Second}})
	run := e.StartRun(t, defaultRun)
	deadline := time.Now().Add(10 * time.Second)
	for len(e.Fake.Requests()) == 0 { // the items are in flight
		if time.Now().After(deadline) {
			t.Fatal("the run made no request")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Another process takes the run.
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_runs SET owner = 'other-host:2', heartbeat_at = now() WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	loopRound(t, e, "leases")
	time.Sleep(2500 * time.Millisecond) // past the answers the cancelled calls waited for
	got := storedRun(t, e, run.ID)
	if got.Owner != "other-host:2" || got.Status != core.RunRunning || got.Summary != nil || len(e.Results(t, run.ID)) != 0 {
		t.Fatalf("after the lease was lost: owner %q status %s summary %+v, %d results; want the run left to its new owner",
			got.Owner, got.Status, got.Summary, len(e.Results(t, run.ID)))
	}
}
