// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// waitEnded polls the run until its end is written, its summary included (at most 10 seconds).
func waitEnded(t *testing.T, e *evaltest.Env, id string) *core.EvalRun {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		run := storedRun(t, e, id)
		if run.Status != core.RunRunning && run.Summary != nil {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s is %s with no summary after 10 seconds", id, run.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stopElsewhere writes a stop of the running run straight to the store, as Stop in another process
// does. It runs in a stop rule, outside the test's goroutine, so it answers its error.
func stopElsewhere(e *evaltest.Env, id string) error {
	ctx := context.Background()
	run, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, id)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	run.Status, run.StopReason, run.FinishedAt = core.RunStopped, core.StopRequested, &now
	return e.Srv.Store.UpdateRun(ctx, run, core.RunRunning)
}

// TestStopEndsPausedRun: stopping a run the daily cap paused ends it at once, though no execution
// runs it: its unrun items are skipped, its summary counts them, and its test spend counter is closed,
// so a later call with its tag is refused.
func TestStopEndsPausedRun(t *testing.T) {
	ctx := context.Background()
	e := spendEnv(t, 2, map[string]any{"daily_cap_usd": 0.01})
	spendDay(t, e, "earlier", 0.01)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if run.Status != core.RunPaused {
		t.Fatalf("run %s (%s), want paused by the daily cap", run.Status, run.StopReason)
	}
	// The day's spend is gone, so the daily cap refuses nothing: only the run's own counter can.
	if _, err := e.Srv.Store.Pool().Exec(ctx, `DELETE FROM test_spend_days WHERE project = $1`, e.Srv.Project); err != nil {
		t.Fatal(err)
	}
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+run.ID+"/stop", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", resp.StatusCode, out)
	}
	got := storedRun(t, e, run.ID)
	if got.Status != core.RunStopped || got.StopReason != core.StopRequested || got.ResumeAt != nil || got.Summary == nil ||
		got.Summary.Candidates[0].N != 2 || got.Summary.Candidates[0].Skipped != 2 {
		t.Fatalf("the stopped run: %s (%s) resuming at %v, summary %+v; want stopped by request with 2 skipped of 2",
			got.Status, got.StopReason, got.ResumeAt, got.Summary)
	}
	results := e.Results(t, run.ID)
	if byStatus := countBy(results, func(r core.EvalResult) string { return r.Status }); len(results) != 2 || byStatus[core.ResultSkipped] != 2 {
		t.Fatalf("results by status %v, want 2 skipped", byStatus)
	}
	resp, body := nativeCall(t, e, run.ID)
	wantBudgetRefusal(t, resp, body, "run:"+run.ID)
}

// TestStopEndsRunNoProcessExecutes: a running run that no process executes (its owner's lease is
// stale, or it names this process, which does not execute it) is ended by Stop; one another process
// holds a live lease on is left for that process to end.
func TestStopEndsRunNoProcessExecutes(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 4)
	svc := e.Srv.Parts.Evals.(*eval.Service)
	admin := core.Principal{Project: e.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	for _, c := range []struct {
		name  string
		owner string
		age   time.Duration
		ended bool
	}{
		{"a stale lease", "gone-host:1", 2 * time.Minute, true},
		{"this process's, not executed", thisOwner(t), 5 * time.Second, true},
		{"a live lease elsewhere", "other-host:1", 5 * time.Second, false},
	} {
		run := leasedRun(t, e, core.ExecutorServer, c.owner, c.age)
		if err := svc.Stop(ctx, admin, e.Srv.Project, run.ID); err != nil {
			t.Fatalf("%s: stop: %v", c.name, err)
		}
		got := storedRun(t, e, run.ID)
		results := e.Results(t, run.ID)
		if got.Status != core.RunStopped || got.StopReason != core.StopRequested {
			t.Errorf("%s: %s (%s), want stopped by request", c.name, got.Status, got.StopReason)
		}
		switch {
		case c.ended && (got.Summary == nil || got.Summary.Candidates[0].Skipped != 4 || len(results) != 4):
			t.Errorf("%s: summary %+v, %d results; want ended with 4 skipped", c.name, got.Summary, len(results))
		case !c.ended && (got.Summary != nil || len(results) != 0):
			t.Errorf("%s: summary %+v, %d results; want it left for its owner", c.name, got.Summary, len(results))
		}
	}
}

// TestPairCutByPauseScoredOnResume: a pause decided on the item that completes a pair leaves the pair
// unscored; the resume scores it.
func TestPairCutByPauseScoredOnResume(t *testing.T) {
	ctx := context.Background()
	rec := &recordingPairs{}
	eval.SwapPairScorer(t, core.ScorerPairwise, func(*eval.Exec, core.ScorerSpec) (eval.PairScorer, error) { return rec, nil })
	// The case's two items finish one after the other: the second completes the pair.
	eval.SwapStopRules(t, stopAfter(2, eval.Stop{Status: core.RunPaused, Reason: core.StopPrecision}))
	e := smokeEnv(t, 1, fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD two"}})
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	e.Put(t, core.KindRubric, "r", core.RubricSpec{Criteria: []core.Criterion{{Name: "ok", Question: "Is it ok?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "j", core.JudgeSpec{Rubric: "r", Kind: core.JudgePairwise, Model: "small-1"})
	e.Suite(t, "pairs", "gold", goodRegex, core.ScorerSpec{Name: "cmp", Type: core.ScorerPairwise, Judge: "j"})
	run := e.Run(t, core.StartRun{Suite: "pairs", Candidates: []string{"model:small-2"}, Baseline: "variant:default"})
	pairCalls := func() []pairCall {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return slices.Clone(rec.calls)
	}
	if run.Status != core.RunPaused || len(e.Results(t, run.ID)) != 2 || len(pairCalls()) != 0 {
		t.Fatalf("status %s, %d results, %d pairs; want paused with 2 results and the pair not scored",
			run.Status, len(e.Results(t, run.ID)), len(pairCalls()))
	}

	if err := e.Srv.Parts.Evals.(*eval.Service).Resume(ctx, e.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	if run = e.Wait(t, run.ID); run.Status != core.RunDone {
		t.Fatalf("after the resume: %s (%s), want done", run.Status, run.StopReason)
	}
	want := pairCall{"c01", "model:small-2", "variant:default", "GOOD two", "GOOD reply"}
	if calls := pairCalls(); len(calls) != 1 || calls[0] != want {
		t.Fatalf("pair calls %+v, want one %+v", calls, want)
	}
	for _, r := range e.Results(t, run.ID) {
		hasCmp := slices.ContainsFunc(r.Scores, func(s core.Score) bool { return s.Name == "cmp" })
		if hasCmp != (r.Candidate == "model:small-2") {
			t.Errorf("result %s: scores %+v; want cmp on the candidate's result only", r.Candidate, r.Scores)
		}
	}
}

// slowScorer tells started when it starts, then scores 1 after 300 ms unless its context ends first.
type slowScorer struct{ started chan<- struct{} }

func (s slowScorer) Score(ctx context.Context, _ *eval.Exec, _ *eval.Item, _ *core.Response) (eval.Scored, error) {
	s.started <- struct{}{}
	select {
	case <-ctx.Done():
		return eval.Scored{}, ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}
	one := 1.0
	return eval.Scored{State: core.StateScored, Value: 1, Scores: []core.Score{{Name: "non-empty", Source: core.ScoreSourceCode,
		State: core.StateScored, Value: &one}}}, nil
}

// TestStopKeepsPaidGeneration: an item whose output was generated is still scored and recorded when
// the run is stopped while it is scored, so the paid generation is not thrown away.
func TestStopKeepsPaidGeneration(t *testing.T) {
	started := make(chan struct{}, 4)
	eval.SwapScorer(t, core.ScorerRegex, func(*eval.Exec, core.ScorerSpec) (eval.Scorer, error) { return slowScorer{started}, nil })
	e := smokeEnv(t, 1)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the item was never scored")
	}
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+run.ID+"/stop", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", resp.StatusCode, out)
	}
	got := waitEnded(t, e, run.ID)
	results := e.Results(t, run.ID)
	if len(results) != 1 || results[0].Status != core.ResultOK || results[0].GenCallID == "" || results[0].Score == nil || *results[0].Score != 1 {
		t.Fatalf("results %+v, want the generated item scored 1", results)
	}
	if cs := got.Summary.Candidates[0]; got.Status != core.RunStopped || cs.Skipped != 0 || cs.Scored != 1 {
		t.Fatalf("the run: %s, summary %+v; want stopped with the item scored", got.Status, cs)
	}
}

// TestStopWinsOverDone: a stop written after the run's last item, before its end is written, is
// not overwritten by done.
func TestStopWinsOverDone(t *testing.T) {
	var e *evaltest.Env
	var seen atomic.Int32
	eval.SwapStopRules(t, func(x *eval.Exec, _ *eval.Outcome) *eval.Stop {
		if seen.Add(1) == 2 { // the last item
			if err := stopElsewhere(e, x.Run.ID); err != nil {
				t.Errorf("stop: %v", err)
			}
		}
		return nil
	})
	e = smokeEnv(t, 2)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	got := waitEnded(t, e, run.ID)
	if got.Status != core.RunStopped || got.StopReason != core.StopRequested || got.Summary.Candidates[0].Scored != 2 {
		t.Fatalf("the run: %s (%s), summary %+v; want stopped by request with its 2 items", got.Status, got.StopReason, got.Summary)
	}
}

// TestStopWinsOverPause: a stop written before the run's pause is written ends the run as a stop
// does: its unrun items are skipped and its summary written.
func TestStopWinsOverPause(t *testing.T) {
	var e *evaltest.Env
	var seen atomic.Int32
	eval.SwapStopRules(t, func(x *eval.Exec, _ *eval.Outcome) *eval.Stop {
		if seen.Add(1) != 1 {
			return nil
		}
		if err := stopElsewhere(e, x.Run.ID); err != nil {
			t.Errorf("stop: %v", err)
		}
		return &eval.Stop{Status: core.RunPaused, Reason: core.StopPrecision}
	})
	e = smokeEnv(t, 4, slow("[q03]", 5*time.Second), slow("[q04]", 5*time.Second))
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	got := waitEnded(t, e, run.ID)
	results := e.Results(t, run.ID)
	byStatus := countBy(results, func(r core.EvalResult) string { return r.Status })
	if got.Status != core.RunStopped || got.StopReason != core.StopRequested || got.ResumeAt != nil || got.Summary.Candidates[0].N != 4 ||
		len(results) != 4 || byStatus[core.ResultSkipped] < 2 {
		t.Fatalf("the run: %s (%s) resuming at %v, summary %+v, results by status %v; want stopped by request with the slow 2 skipped",
			got.Status, got.StopReason, got.ResumeAt, got.Summary, byStatus)
	}
}

// windowOwner is the lease name of the eval service copies the stop window tests execute runs on: the test
// server's lease loop leaves their fresh leases alone.
const windowOwner = "stop-window-test:1"

// windowService is a copy of the test server's eval service on st that no executor takes runs from, and the
// admin principal.
func windowService(e *evaltest.Env, st core.Store) (*eval.Service, core.Principal) {
	return eval.WithQueueForTest(e.Srv.Parts.Evals.(*eval.Service), st, windowOwner),
		core.Principal{Project: e.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
}

// wantStopEnded checks that a stopped run has its end: stopped by request, skipped results for at least skipped of
// its n items and a summary that counts them, and its test spend counter closed.
func wantStopEnded(t *testing.T, e *evaltest.Env, id string, n, skipped int) {
	t.Helper()
	got := storedRun(t, e, id)
	results := e.Results(t, id)
	byStatus := countBy(results, func(r core.EvalResult) string { return r.Status })
	if got.Status != core.RunStopped || got.StopReason != core.StopRequested || got.Summary == nil || len(results) != n ||
		byStatus[core.ResultSkipped] < skipped || got.Summary.Candidates[0].Skipped != byStatus[core.ResultSkipped] {
		t.Fatalf("the run: %s (%s), summary %+v, results by status %v; want stopped by request with %d results, at least %d skipped",
			got.Status, got.StopReason, got.Summary, byStatus, n, skipped)
	}
	resp, body := nativeCall(t, e, id)
	wantBudgetRefusal(t, resp, body, "run:"+id)
}

// TestStopBeforeFirstRead: a stop that lands after this process's executor took a run and before the execution
// read it ends the run. Stop cancels the execution and leaves the end to it, so the execution ends it.
func TestStopBeforeFirstRead(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 2)
	svc, admin := windowService(e, e.Srv.Store)
	run, err := svc.Start(ctx, admin, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if err != nil {
		t.Fatal(err)
	}
	eval.ExecuteTakenForTest(ctx, svc, e.Srv.Project, run.ID, func() {
		if err := svc.Stop(ctx, admin, e.Srv.Project, run.ID); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
	wantStopEnded(t, e, run.ID, 2, 2)
}

// pauseThenStop runs stop once, right after a run's pause is written: a stop that lands between the pause and
// the end of the execution that wrote it.
type pauseThenStop struct {
	core.Store
	once sync.Once
	stop func()
}

func (s *pauseThenStop) UpdateRun(ctx context.Context, run *core.EvalRun, ifStatus ...string) error {
	err := s.Store.UpdateRun(ctx, run, ifStatus...)
	if err == nil && run.Status == core.RunPaused {
		s.once.Do(s.stop)
	}
	return err
}

// TestStopAfterPauseWritten: a stop that lands after an execution wrote its run's pause and before the execution
// ended ends the run: its unrun items are skipped, its summary written and its test spend counter closed.
func TestStopAfterPauseWritten(t *testing.T) {
	ctx := context.Background()
	var seen atomic.Int32
	eval.SwapStopRules(t, func(*eval.Exec, *eval.Outcome) *eval.Stop {
		if seen.Add(1) == 1 {
			return &eval.Stop{Status: core.RunPaused, Reason: core.StopPrecision}
		}
		return nil
	})
	e := smokeEnv(t, 4, slow("[q03]", 5*time.Second), slow("[q04]", 5*time.Second))
	st := &pauseThenStop{Store: e.Srv.Store}
	svc, admin := windowService(e, st)
	run, err := svc.Start(ctx, admin, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if err != nil {
		t.Fatal(err)
	}
	st.stop = func() {
		if err := svc.Stop(ctx, admin, e.Srv.Project, run.ID); err != nil {
			t.Errorf("stop: %v", err)
		}
	}
	eval.ExecuteTakenForTest(ctx, svc, e.Srv.Project, run.ID, nil)
	if seen.Load() == 0 {
		t.Fatal("no item finished, so the run never paused")
	}
	wantStopEnded(t, e, run.ID, 4, 2)
}
