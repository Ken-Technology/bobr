// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/client"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// TestClientGoneThenResume: a client run whose client has not posted for 10 minutes is stopped with reason
// client_gone and its summary, a resume takes it back and finishes it, and a run stopped on request is
// not resumed. The test lives here, not with the client's tests, because ClientGoneRoundForTest is this
// package's test export.
func TestClientGoneThenResume(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-runner")
	if out, err := exec.Command(goBin(), "build", "-o", bin, "./subscription/cmd/fake-runner").CombinedOutput(); err != nil {
		t.Fatalf("build the fake runner: %v\n%s", err, out)
	}
	const cand = "runner:claude/haiku"
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(20)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	svc, ok := e.Srv.Parts.Evals.(*eval.Service)
	if !ok {
		t.Fatalf("the eval service is a %T", e.Srv.Parts.Evals)
	}
	ctx := context.Background()
	start := core.StartRun{Suite: "smoke", Candidates: []string{cand}, Executor: core.ExecutorClient}
	gone := e.StartRun(t, start)

	// Three results, posted as the client posts them.
	var body struct {
		Results []core.EvalResult `json:"results"`
		Calls   []core.CallRow    `json:"calls"`
	}
	for _, c := range []string{"c01", "c02", "c03"} {
		id, one := core.NewID(), 1.0
		body.Results = append(body.Results, core.EvalResult{ID: core.ResultID(gone.ID, c, cand, 0), CaseID: c, Candidate: cand,
			Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored, Score: &one, GenCallID: id,
			Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GOOD reply"}}}})
		body.Calls = append(body.Calls, core.CallRow{ID: id, CallID: id, StartedAt: time.Now().UTC(), Vendor: "runner.claude",
			Model: "haiku", Status: "ok", Usage: core.Usage{InputTokens: 5}})
	}
	raw, _ := json.Marshal(body)
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+gone.ID+"/results", string(raw)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, out)
	}

	// A round now leaves the run alone; a round 11 minutes later stops it.
	if err := eval.ClientGoneRoundForTest(ctx, svc, time.Now()); err != nil {
		t.Fatal(err)
	}
	if run, _ := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, gone.ID); run == nil || run.Status != core.RunRunning {
		t.Fatalf("a run that posted just now: %+v, want running", run)
	}
	if err := eval.ClientGoneRoundForTest(ctx, svc, time.Now().Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}
	stopped, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, gone.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != core.RunStopped || stopped.StopReason != core.StopClientGone || stopped.FinishedAt == nil ||
		stopped.Summary == nil || len(stopped.Summary.Candidates) != 1 || stopped.Summary.Candidates[0].N != 3 {
		t.Fatalf("the gone run: status %s reason %q summary %+v, want stopped, client_gone, over 3 results", stopped.Status, stopped.StopReason, stopped.Summary)
	}

	env := map[string]string{"BOBR_RUNNER_CLAUDE_BIN": bin}
	o := client.Options{URL: e.Srv.URL, Key: e.Srv.AdminKey, Getenv: func(k string) string { return env[k] }}
	done, err := client.Resume(ctx, o, gone.ID)
	if err != nil || done.Status != core.RunDone {
		t.Fatalf("Resume: %v %+v", err, done)
	}
	if results := e.Results(t, gone.ID); len(results) != 20 {
		t.Fatalf("%d results after the resume, want 20", len(results))
	}
	if cs := done.Summary.Candidates[0]; cs.N != 20 || cs.Scored != 20 {
		t.Fatalf("the resumed run's summary %+v, want 20 scored", cs)
	}

	requested := e.StartRun(t, start)
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+requested.ID+"/stop", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", resp.StatusCode, out)
	}
	var ae *client.APIError
	if _, err := client.Resume(ctx, o, requested.ID); !errors.Is(err, core.ErrConflict) || !errors.As(err, &ae) || ae.Status != http.StatusConflict {
		t.Fatalf("Resume of a run stopped on request: %v, want 409", err)
	}
}

// goBin is the go binary of the toolchain running the tests: GOROOT's when it is known (a -trimpath
// build has none), else go on PATH.
func goBin() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "bin", "go")
	}
	return "go"
}
