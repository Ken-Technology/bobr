// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/client"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// clientRunner is the runner candidate of the client run tests.
const clientRunner = "runner:claude/haiku"

// clientEnv builds the fake runner and answers evaltest's env with dataset gold of 20 cases, the eval
// service, and the client options that reach it with the admin key and the fake runner.
func clientEnv(t *testing.T) (*evaltest.Env, *eval.Service, client.Options) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-runner")
	if out, err := exec.Command(goBin(), "build", "-o", bin, "./subscription/cmd/fake-runner").CombinedOutput(); err != nil {
		t.Fatalf("build the fake runner: %v\n%s", err, out)
	}
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(20)...)
	svc, ok := e.Srv.Parts.Evals.(*eval.Service)
	if !ok {
		t.Fatalf("the eval service is a %T", e.Srv.Parts.Evals)
	}
	env := map[string]string{"BOBR_RUNNER_CLAUDE_BIN": bin}
	return e, svc, client.Options{URL: e.Srv.URL, Key: e.Srv.AdminKey, Getenv: func(k string) string { return env[k] }}
}

// postThree posts results for c01 to c03 of a client run as its client would, each with its runner row.
func postThree(t *testing.T, e *evaltest.Env, run *core.EvalRun) {
	t.Helper()
	var body struct {
		Results []core.EvalResult `json:"results"`
		Calls   []core.CallRow    `json:"calls"`
	}
	for _, c := range []string{"c01", "c02", "c03"} {
		id, one := core.NewID(), 1.0
		body.Results = append(body.Results, core.EvalResult{ID: core.ResultID(run.ID, c, clientRunner, 0), CaseID: c, Candidate: clientRunner,
			Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored, Score: &one, GenCallID: id,
			Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GOOD reply"}}}})
		body.Calls = append(body.Calls, core.CallRow{ID: id, CallID: id, StartedAt: time.Now().UTC(), Vendor: "runner.claude",
			Model: "haiku", Status: "ok", Usage: core.Usage{InputTokens: 5}})
	}
	raw, _ := json.Marshal(body)
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+run.ID+"/results", string(raw)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, out)
	}
}

// TestClientGoneThenResume: a client run whose client has not posted for 10 minutes is stopped with reason
// client_gone and its summary, a resume takes it back and finishes it (its judge's calls admitted again),
// and a run stopped on request is not resumed. The test lives here, not with the client's tests, because
// ClientGoneRoundForTest is this package's test export.
func TestClientGoneThenResume(t *testing.T) {
	const cand = clientRunner
	e, svc, o := clientEnv(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}})
	e.Put(t, core.KindRubric, "helpful", judgeRubric)
	e.Put(t, core.KindJudge, "helpful", helpfulJudge())
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"},
		core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	ctx := context.Background()
	start := core.StartRun{Suite: "smoke", Candidates: []string{cand}, Executor: core.ExecutorClient, Split: core.SplitAll}
	gone := e.StartRun(t, start)
	postThree(t, e, gone)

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

	done, err := client.Resume(ctx, o, gone.ID)
	if err != nil || done.Status != core.RunDone {
		t.Fatalf("Resume: %v %+v", err, done)
	}
	results := e.Results(t, gone.ID)
	if len(results) != 20 {
		t.Fatalf("%d results after the resume, want 20", len(results))
	}
	judged := 0
	for _, r := range results {
		for _, sc := range r.Scores {
			if sc.Source == core.ScoreSourceJudge && sc.State == core.StateScored {
				judged++
			}
		}
	}
	if judged != 17 {
		t.Fatalf("%d results judged after the resume, want the 17 run then", judged)
	}
	if cs := done.Summary.Candidates[0]; cs.N != 20 || cs.Scored != 20 {
		t.Fatalf("the resumed run's summary %+v, want 20 scored", cs)
	}

	requested := e.StartRun(t, start)
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+requested.ID+"/stop", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", resp.StatusCode, out)
	}
	// Refused before the runners are proven: a failing proof does not show.
	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	_, err = client.Resume(ctx, o, requested.ID)
	if want := "run " + requested.ID + " is stopped on the server"; !errors.Is(err, core.ErrConflict) || err.Error() != want {
		t.Fatalf("Resume of a run stopped on request: %v, want %q", err, want)
	}
}

// goneStore is the store the loop client_gone reads in TestClientGoneSkips: project broken, listed before
// the real one, cannot list its runs, and run changed is stopped on request by another writer right after
// the round reads it.
type goneStore struct {
	core.Store
	changed string
}

func (s goneStore) ListProjects(ctx context.Context) ([]string, error) {
	projects, err := s.Store.ListProjects(ctx)
	return append([]string{"broken"}, projects...), err
}

func (s goneStore) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) ([]core.EvalRun, string, error) {
	if project == "broken" {
		return nil, "", errors.New("project broken cannot list its runs")
	}
	return s.Store.ListEvalRuns(ctx, project, f)
}

func (s goneStore) GetEvalRun(ctx context.Context, project, id string) (*core.EvalRun, error) {
	run, err := s.Store.GetEvalRun(ctx, project, id)
	if err == nil && id == s.changed && run.Status == core.RunRunning {
		other := *run
		other.Status, other.StopReason = core.RunStopped, core.StopRequested
		if err := s.Store.UpdateRun(ctx, &other, core.RunRunning); err != nil {
			return nil, err
		}
	}
	return run, err
}

// TestClientGoneSkips: a round of client_gone goes on past a project whose runs cannot be listed, and
// leaves alone a run another writer changed after the round read it.
func TestClientGoneSkips(t *testing.T) {
	e, svc, _ := clientEnv(t)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	ctx := context.Background()
	start := core.StartRun{Suite: "smoke", Candidates: []string{clientRunner}, Executor: core.ExecutorClient}
	changed, gone := e.StartRun(t, start), e.StartRun(t, start)
	st := goneStore{Store: e.Srv.Store, changed: changed.ID}
	if err := eval.ClientGoneRoundWithStoreForTest(ctx, svc, time.Now().Add(11*time.Minute), st); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		run    *core.EvalRun
		reason string
	}{{changed, core.StopRequested}, {gone, core.StopClientGone}} {
		run, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, c.run.ID)
		if err != nil || run.Status != core.RunStopped || run.StopReason != c.reason {
			t.Errorf("run %s: %+v (%v), want stopped with reason %s", c.run.ID, run, err, c.reason)
		}
	}
}

// emptyPosts counts the client's empty posts: no result, no reuse key and no resume.
type emptyPosts struct {
	mu sync.Mutex
	n  int
}

func (c *emptyPosts) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/results") && req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		raw, _ := io.ReadAll(body)
		if string(raw) == `{"results":[]}` {
			c.mu.Lock()
			c.n++
			c.mu.Unlock()
		}
	}
	return http.DefaultTransport.RoundTrip(req)
}

// TestClientHeartbeat: a client that has posted nothing for the heartbeat interval posts an empty batch.
func TestClientHeartbeat(t *testing.T) {
	defer eval.SetClientHeartbeatForTest(time.Second)()
	e, _, o := clientEnv(t)
	e.Dataset(t, "few", "support.reply", evaltest.Cases(6)...)
	e.Suite(t, "slow", "few", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	t.Setenv("FAKE_RUNNER_SLEEP", "1s") // 6 items, 3 at a time: about 2 seconds after the first post
	posts := &emptyPosts{}
	o.HTTP = &http.Client{Transport: posts}
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "slow", Candidates: []string{clientRunner}, Split: core.SplitAll})
	if err != nil || run.Status != core.RunDone {
		t.Fatalf("Run: %v %+v", err, run)
	}
	posts.mu.Lock()
	defer posts.mu.Unlock()
	if posts.n == 0 {
		t.Fatal("the client posted no heartbeat")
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

// openFailStore cannot open a run's test spend counter.
type openFailStore struct{ core.Store }

func (openFailStore) OpenTestRun(context.Context, string, string, float64) error {
	return errors.New("the test spend store cannot be reached")
}

// TestResumeOpensTheCounterFirst: a resume whose test spend counter cannot be opened leaves the run stopped,
// so the client's retry resumes it and opens its counter, instead of finding it running with the counter
// closed and every judge or gateway call refused.
func TestResumeOpensTheCounterFirst(t *testing.T) {
	ctx := context.Background()
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Suite(t, "smoke", "gold", goodRegex)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{clientRunner}, Executor: core.ExecutorClient})
	svc := e.Srv.Parts.Evals.(*eval.Service)
	if err := eval.ClientGoneRoundForTest(ctx, svc, time.Now().Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}
	read := func() *core.EvalRun {
		t.Helper()
		got, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := read(); got.Status != core.RunStopped || got.StopReason != core.StopClientGone {
		t.Fatalf("the gone run: %s (%s), want stopped with client_gone", got.Status, got.StopReason)
	}
	p := core.Principal{Project: e.Srv.Project, Name: run.CreatedBy, Kind: run.CreatedByKind, Role: core.RoleAdmin}
	broken := eval.WithStoreForTest(svc, openFailStore{e.Srv.Store})
	if _, _, err := broken.PostClientResults(ctx, p, run.ID, nil, nil, nil, true); err == nil {
		t.Fatal("a resume whose counter cannot be opened succeeded")
	}
	if got := read(); got.Status != core.RunStopped || got.StopReason != core.StopClientGone {
		t.Fatalf("after the failed resume: %s (%s), want still stopped with client_gone", got.Status, got.StopReason)
	}
	if _, _, err := svc.PostClientResults(ctx, p, run.ID, nil, nil, nil, true); err != nil {
		t.Fatalf("the retry: %v", err)
	}
	if got := read(); got.Status != core.RunRunning {
		t.Fatalf("after the retry: %s (%s), want running", got.Status, got.StopReason)
	}
	var closed bool
	if err := e.Srv.Store.Pool().QueryRow(ctx, `SELECT closed FROM test_spend_runs WHERE project = $1 AND run = $2`,
		e.Srv.Project, run.ID).Scan(&closed); err != nil || closed {
		t.Fatalf("the run's counter: closed %v (%v), want open", closed, err)
	}
}

// runFilterStore records the filters ListEvalRuns is asked.
type runFilterStore struct {
	core.Store
	mu      sync.Mutex
	filters []core.RunFilter
}

func (s *runFilterStore) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) ([]core.EvalRun, string, error) {
	s.mu.Lock()
	s.filters = append(s.filters, f)
	s.mu.Unlock()
	return s.Store.ListEvalRuns(ctx, project, f)
}

// TestResumePausedSkipsClientRuns: the daily cap loop asks the store for paused server runs only, so a client
// run paused by the daily cap, left for its client, never takes a place in the loop's pages.
func TestResumePausedSkipsClientRuns(t *testing.T) {
	ctx := context.Background()
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Suite(t, "smoke", "gold", goodRegex)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{clientRunner}, Executor: core.ExecutorClient})
	past := time.Now().UTC().Add(-time.Minute)
	paused := *run
	paused.Status, paused.StopReason, paused.ResumeAt = core.RunPaused, core.StopDailyCap, &past
	if err := e.Srv.Store.UpdateRun(ctx, &paused, core.RunRunning); err != nil {
		t.Fatal(err)
	}
	st := &runFilterStore{Store: e.Srv.Store}
	svc := eval.WithStoreForTest(e.Srv.Parts.Evals.(*eval.Service), st)
	ran := false
	for _, j := range svc.Jobs() {
		if j.Name == "eval.resume_paused" {
			if err := j.Run(ctx, nil); err != nil {
				t.Fatal(err)
			}
			ran = true
		}
	}
	if !ran {
		t.Fatal("no job eval.resume_paused")
	}
	if len(st.filters) == 0 {
		t.Fatal("the loop listed no runs")
	}
	for _, f := range st.filters {
		if f.Status != core.RunPaused || f.Executor != core.ExecutorServer {
			t.Errorf("the loop listed runs with %+v, want paused server runs only", f)
		}
	}
	if got, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID); err != nil || got.Status != core.RunPaused {
		t.Fatalf("the client run after the loop: %+v %v, want still paused", got, err)
	}
}
