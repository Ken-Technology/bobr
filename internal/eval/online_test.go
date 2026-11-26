// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// onlineSpec is suite live on support.reply over dataset gold with the scorers and online {share 1, every 1m}.
func onlineSpec(scorers ...core.ScorerSpec) core.SuiteSpec {
	return core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Scorers: scorers, Online: &core.OnlineSpec{Share: 1, Every: "1m"}}
}

// onlineEnv is evaltest's env with the smoke rules, the empty dataset gold and the online suite live
// scored by nonEmpty.
func onlineEnv(t *testing.T, tweaks ...func(*api.Parts)) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t, tweaks...)
	e.Rules(smokeRules()...)
	e.Dataset(t, "gold", "support.reply")
	e.Put(t, core.KindSuite, "live", onlineSpec(nonEmpty))
	return e
}

// dueAt is a time at which a suite written now is due: past its watermark by the period and the lag.
func dueAt() time.Time { return time.Now().Add(2*time.Minute + 5*time.Second) }

// round runs one round of the loop online at now, after the ledger has settled.
func round(t *testing.T, e *evaltest.Env, now time.Time) {
	t.Helper()
	e.Srv.Settle(t)
	svc, ok := e.Srv.Parts.Evals.(*eval.Service)
	if !ok {
		t.Fatalf("the server's eval runner is a %T, want *eval.Service", e.Srv.Parts.Evals)
	}
	if err := eval.OnlineRound(context.Background(), svc, now); err != nil {
		t.Fatalf("online round: %v", err)
	}
}

// onlineRuns answers the online runs of suite live in project, newest first.
func onlineRuns(t *testing.T, e *evaltest.Env, project string) []core.EvalRun {
	t.Helper()
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), project, core.RunFilter{Suite: "live", Kind: core.RunKindOnline})
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

func TestOnlineStartsDueRun(t *testing.T) {
	e := onlineEnv(t)
	suite, err := e.Srv.Store.GetObject(context.Background(), e.Srv.Project, core.KindSuite, "live")
	if err != nil {
		t.Fatal(err)
	}
	prod := e.Calls(t, 5, "support.reply")
	now := dueAt()
	round(t, e, now)

	runs := onlineRuns(t, e, e.Srv.Project)
	if len(runs) != 1 {
		t.Fatalf("the round started %d online runs, want 1", len(runs))
	}
	run := runs[0]
	if run.CreatedBy != "evals" || run.CreatedByKind != "key" {
		t.Errorf("the online run was started by %s %q, want the key evals", run.CreatedByKind, run.CreatedBy)
	}
	if cf := run.CallFilter; cf == nil || !cf.Since.Equal(suite.UpdatedAt) || !cf.Until.Equal(now.Add(-time.Minute)) || cf.Share != 1 {
		t.Errorf("call_filter %+v, want since the suite's last write %s, until now - 1m %s and share 1", cf, suite.UpdatedAt, now.Add(-time.Minute))
	}
	ended := e.Wait(t, run.ID)
	if ended.Status != core.RunDone {
		t.Fatalf("online run %s: %s (%s), want done", run.ID, ended.Status, ended.StopReason)
	}
	if got := resultCalls(t, e.Results(t, run.ID)); len(got) != 5 || !equalSets(got, prod) {
		t.Errorf("the online run's results are over calls %v, want the 5 calls %v", got, prod)
	}
	if f := funnelOf(t, ended); f.Sampled != 5 || f.SkippedSampling != 0 {
		t.Errorf("funnel %+v, want sampled 5 and skipped_sampling 0", f)
	}
}

func equalSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	in := map[string]bool{}
	for _, s := range a {
		in[s] = true
	}
	for _, s := range b {
		if !in[s] {
			return false
		}
	}
	return true
}

// gatedScorer scores 1 once gate is closed: a run scored by it runs until the test lets it end.
type gatedScorer struct {
	spec core.ScorerSpec
	gate chan struct{}
}

func (g gatedScorer) Score(ctx context.Context, _ *eval.Exec, _ *eval.Item, _ *core.Response) (eval.Scored, error) {
	select {
	case <-g.gate:
	case <-ctx.Done():
		return eval.Scored{}, ctx.Err()
	}
	v := 1.0
	return eval.Scored{State: core.StateScored, Value: v, Scores: []core.Score{{Name: g.spec.Name, Source: core.ScoreSourceCode,
		State: core.StateScored, Value: &v}}}, nil
}

func TestOnlineNotTwice(t *testing.T) {
	gate := make(chan struct{})
	eval.SwapScorer(t, core.ScorerRegex, func(_ *eval.Exec, spec core.ScorerSpec) (eval.Scorer, error) { return gatedScorer{spec, gate}, nil })
	e := onlineEnv(t)
	e.Calls(t, 3, "support.reply")
	now := dueAt()
	round(t, e, now)
	runs := onlineRuns(t, e, e.Srv.Project)
	if len(runs) != 1 || runs[0].Status != core.RunRunning {
		t.Fatalf("the first round started %d online runs (%+v), want 1 running", len(runs), runs)
	}

	// While it runs, a round at the same time starts nothing.
	round(t, e, now)
	if runs := onlineRuns(t, e, e.Srv.Project); len(runs) != 1 {
		t.Fatalf("a round while the online run runs started another: %d runs, want 1", len(runs))
	}
	close(gate)
	if ended := e.Wait(t, runs[0].ID); ended.Status != core.RunDone {
		t.Fatalf("online run %s: %s (%s), want done", ended.ID, ended.Status, ended.StopReason)
	}

	// Once it ended, the next window starts at its until: not due at the same time.
	round(t, e, now)
	if runs := onlineRuns(t, e, e.Srv.Project); len(runs) != 1 {
		t.Fatalf("a round at the same time after the run ended started another: %d runs, want 1", len(runs))
	}
}

func TestOnlineWaitsForCalls(t *testing.T) {
	e := onlineEnv(t)
	suite, err := e.Srv.Store.GetObject(context.Background(), e.Srv.Project, core.KindSuite, "live")
	if err != nil {
		t.Fatal(err)
	}
	round(t, e, dueAt())
	if runs := onlineRuns(t, e, e.Srv.Project); len(runs) != 0 {
		t.Fatalf("a due suite with no call in its window got %d runs, want none", len(runs))
	}

	// The window grows until a call arrives.
	prod := e.Calls(t, 1, "support.reply")
	round(t, e, dueAt().Add(time.Minute))
	runs := onlineRuns(t, e, e.Srv.Project)
	if len(runs) != 1 || runs[0].CallFilter == nil || !runs[0].CallFilter.Since.Equal(suite.UpdatedAt) {
		t.Fatalf("after a call: runs %+v, want one online run since the suite's last write %s", runs, suite.UpdatedAt)
	}
	e.Wait(t, runs[0].ID)
	if got := resultCalls(t, e.Results(t, runs[0].ID)); len(got) != 1 || got[0] != prod[0] {
		t.Errorf("the online run's results are over calls %v, want %v", got, prod)
	}
}

func TestOnlineSkipsSensitive(t *testing.T) {
	e := onlineEnv(t)
	e.Calls(t, 3, "support.reply")
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "sensitive": true,
		"settings": map[string]any{"model": "small-1"}})
	round(t, e, dueAt())
	if runs := onlineRuns(t, e, e.Srv.Project); len(runs) != 0 {
		t.Fatalf("a due suite of a sensitive operation got %d online runs, want none", len(runs))
	}
}

func TestOnlineErrorDoesNotStopOthers(t *testing.T) {
	e := onlineEnv(t, func(p *api.Parts) { p.BootstrapToken = "tok" })

	// Project alpha, listed before demo: a due online suite whose operation was deleted after a call, so its
	// window holds the call and its start fails.
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/projects", `{"name":"alpha"}`, "Authorization", "Bearer tok")
	var created struct {
		Key string `json:"key"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &created) != nil || created.Key == "" {
		t.Fatalf("project alpha: %d %s", resp.StatusCode, body)
	}
	alpha := []string{"Authorization", "Bearer " + created.Key}
	put := func(kind core.Kind, name string, spec any) {
		t.Helper()
		b, err := json.Marshal(map[string]any{"spec": spec})
		if err != nil {
			t.Fatal(err)
		}
		resp, out := e.Srv.Do(t, "PUT", "/admin/v1/objects/"+string(kind)+"/"+url.PathEscape(name), string(b),
			append([]string{core.HeaderReason, "test"}, alpha...)...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("alpha: put %s %s: %d %s", kind, name, resp.StatusCode, out)
		}
	}
	put(core.KindVendor, "fake-a", core.VendorSpec{Adapter: "openai", BaseURL: e.Fake.URL + "/v1"})
	put(core.KindModel, "small-1", core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 2},
		Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}}})
	put(core.KindGroup, "support", map[string]any{})
	put(core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	put(core.KindSuite, "live", onlineSpec(nonEmpty))
	e.Call(t, "support.reply", "Where is my order?", alpha...)
	if resp, out := e.Srv.Do(t, "DELETE", "/admin/v1/objects/operation/support.reply", "",
		append([]string{core.HeaderReason, "test"}, alpha...)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("alpha: delete operation support.reply: %d %s", resp.StatusCode, out)
	}

	// Project demo: a good due suite.
	e.Calls(t, 2, "support.reply")
	round(t, e, dueAt())
	if runs := onlineRuns(t, e, "alpha"); len(runs) != 0 {
		t.Fatalf("alpha's suite with no operation got %d online runs, want none", len(runs))
	}
	runs := onlineRuns(t, e, e.Srv.Project)
	if len(runs) != 1 {
		t.Fatalf("demo's suite got %d online runs after alpha's failed, want 1", len(runs))
	}
	if ended := e.Wait(t, runs[0].ID); ended.Status != core.RunDone || funnelOf(t, ended).Sampled != 2 {
		t.Fatalf("demo's online run: %s (%s), summary %+v; want done with 2 sampled", ended.Status, ended.StopReason, ended.Summary)
	}
}
