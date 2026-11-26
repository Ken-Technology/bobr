// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab/replay"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const replayPath = "/admin/v1/experiments/draft-concise/replay"

// replaySuite is the suite draft-quality on support.draft. Its own dataset is never read by a replay.
const replaySuite = `{"operation":"support.draft","dataset":"draft-quality-cases",` +
	`"scorers":[{"name":"good","type":"regex","pattern":"GOOD"}],"gate":{"split":"all","min_n":5}}`

// recordingRunner records each StartRun and answers a new run id without running anything. Stop goes to the
// server's own runner.
type recordingRunner struct {
	core.EvalRunner
	mu     sync.Mutex
	starts []core.StartRun
}

func (r *recordingRunner) Start(_ context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts = append(r.starts, in)
	return &core.EvalRun{ID: core.NewID(), Project: p.Project, Status: core.RunRunning}, nil
}

func (r *recordingRunner) runs() []core.StartRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.starts)
}

// replaySlice is reportSlice with the suite draft-quality and Parts.Evals the recording runner.
func replaySlice(t *testing.T) (*servertest.Server, *recordingRunner) {
	t.Helper()
	runner := &recordingRunner{}
	srv := reportSlice(t, func(p *api.Parts) {
		runner.EvalRunner = p.Evals
		p.Evals = runner
	})
	put(t, srv, "suite", "draft-quality", replaySuite)
	return srv, runner
}

// postReplay posts body to path with the header pairs; srv.Do sends the admin key unless they give another.
func postReplay(t *testing.T, srv *servertest.Server, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", path, body, header...)
}

func TestReplayExperiment(t *testing.T) {
	srv, runner := replaySlice(t)
	arms := reportCalls(t, srv, 40)
	if arms["default"] < 10 || arms["concise"] < 10 {
		t.Fatalf("the 40 units drew %v; each arm needs 10 for this test", arms)
	}
	change := "Bearer " + rolesKeys(t, srv)[core.RoleChange]

	// A dry run answers what the replay would do and writes nothing.
	resp, body := postReplay(t, srv, replayPath+"?dry_run=true", `{"suite":"draft-quality","sample":20}`,
		"Authorization", change, core.HeaderReason, "replay")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	var dry replay.Started
	if err := json.Unmarshal(body, &dry); err != nil {
		t.Fatal(err)
	}
	if dry.RunID != "" || !strings.HasPrefix(dry.Dataset, "ab.draft-concise.p1-") || dry.Phase != 1 || dry.CapUSD != 2 ||
		!reflect.DeepEqual(dry.Cases, map[string]int{"default": 10, "concise": 10}) || !strings.Contains(string(body), `"run_id":""`) {
		t.Fatalf("dry run = %s", body)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/eval/datasets/"+dry.Dataset, ""); resp.StatusCode != http.StatusNotFound || len(runner.runs()) != 0 {
		t.Fatalf("after the dry run: dataset %d, %d runs; want no dataset and no run", resp.StatusCode, len(runner.runs()))
	}

	resp, body = postReplay(t, srv, replayPath, `{"suite":"draft-quality","sample":20}`, "Authorization", change, core.HeaderReason, "replay")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replay: %d %s", resp.StatusCode, body)
	}
	var got replay.Started
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.RunID == "" || got.Phase != 1 || !strings.HasPrefix(got.Dataset, "ab.draft-concise.p1-") ||
		!reflect.DeepEqual(got.Cases, map[string]int{"default": 10, "concise": 10}) || got.Baseline != "variant:default" ||
		!slices.Equal(got.Candidates, []string{"variant:default", "variant:concise"}) || got.CapUSD != 2 || len(got.Changed) != 0 {
		t.Fatalf("replay = %s", body)
	}

	// The dataset holds the 20 cases, written with the request's reason.
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/"+got.Dataset, "")
	var ds core.Dataset
	if err := json.Unmarshal(body, &ds); err != nil || resp.StatusCode != http.StatusOK || ds.Cases != 20 || ds.Operation != "support.draft" {
		t.Fatalf("dataset %s: %d %s", got.Dataset, resp.StatusCode, body)
	}
	changes, err := srv.Store.ListChanges(context.Background(), "demo", core.KindDataset, got.Dataset, 0, 50)
	if err != nil || len(changes) == 0 {
		t.Fatalf("the dataset's changes: %d, %v", len(changes), err)
	}
	for _, c := range changes {
		if c.Reason != "replay" || c.ActorKind != "key" || c.Actor != "k-change" {
			t.Fatalf("dataset change %+v, want reason replay by k-change", c)
		}
	}

	// The run: the suite on that dataset, the control as the baseline, under the replay's cap.
	want := core.StartRun{Suite: "draft-quality", Dataset: got.Dataset, Candidates: []string{"variant:concise"}, Baseline: "variant:default", CapUSD: 2}
	if runs := runner.runs(); len(runs) != 1 || !reflect.DeepEqual(runs[0], want) {
		t.Fatalf("StartRun %+v, want %+v", runs, want)
	}

	// The report of the phase shows the replay.
	r := getReport(t, srv, "?phase=1&fresh=true")
	if r.Replay == nil || r.Replay.RunID != got.RunID || r.Replay.Dataset != got.Dataset || r.Replay.Phase != 1 {
		t.Fatalf("report replay = %+v, want run %s", r.Replay, got.RunID)
	}
	if !strings.Contains(string(r.Replay.Summary), `"status":"missing"`) {
		t.Fatalf("report replay summary %s: the recording runner stored no run, want status missing", r.Replay.Summary)
	}
}

func TestReplaySensitiveAnswers400(t *testing.T) {
	srv, runner := replaySlice(t)
	reportCalls(t, srv, 4)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.draft", `{"patch":{"sensitive":true}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mark sensitive: %d %s", resp.StatusCode, body)
	}
	resp, body = postReplay(t, srv, replayPath, `{"suite":"draft-quality","sample":20}`, core.HeaderReason, "replay")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "operation support.draft is sensitive: it has no captures to replay")
	if runs := runner.runs(); len(runs) != 0 {
		t.Fatalf("%d runs started, want none", len(runs))
	}
	if ds, err := srv.Store.ListDatasets(context.Background(), "demo"); err != nil || len(ds) != 0 {
		t.Fatalf("datasets %+v (%v), want none", ds, err)
	}
}

func TestReplayNeedsChange(t *testing.T) {
	srv, _ := replaySlice(t)
	resp, body := postReplay(t, srv, replayPath, `{"suite":"draft-quality"}`, "Authorization", "Bearer "+rolesKeys(t, srv)[core.RoleRead],
		core.HeaderReason, "replay")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

func TestReplayNeedsAReason(t *testing.T) {
	srv, _ := replaySlice(t)
	reportCalls(t, srv, 4)
	resp, body := postReplay(t, srv, replayPath, `{"suite":"draft-quality"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "X-Bobr-Reason is required")
}

func TestReplayRefuses(t *testing.T) {
	srv, _ := replaySlice(t)
	for _, tc := range []struct {
		path, body string
		status     int
		code, want string
	}{
		{replayPath, `{"suite":"draft-quality"}`, http.StatusBadRequest, "invalid", "experiment draft-concise has not started"},
		{"/admin/v1/experiments/nope/replay", `{"suite":"draft-quality"}`, http.StatusNotFound, "not_found", "experiment nope does not exist"},
		{replayPath, `{"suite":"draft-quality","limit":3}`, http.StatusBadRequest, "invalid", ""},
		{replayPath, `{"suite":"` + strings.Repeat("x", 5000) + `"}`, http.StatusBadRequest, "invalid", "the body is larger than 4096 bytes"},
	} {
		resp, body := postReplay(t, srv, tc.path, tc.body, core.HeaderReason, "replay")
		if resp.StatusCode != tc.status || at(decode(t, body), "error", "code") != tc.code ||
			(tc.want != "" && at(decode(t, body), "error", "message") != tc.want) {
			t.Errorf("%s %.60s: %d %s, want %d %s %q", tc.path, tc.body, resp.StatusCode, body, tc.status, tc.code, tc.want)
		}
	}
	reportCalls(t, srv, 4)
	for _, tc := range []struct{ body, status, want string }{
		{`{"suite":"nope"}`, "not_found", "suite nope does not exist"},
		{`{"suite":"draft-quality","phase":2}`, "invalid", "experiment draft-concise has no phase 2"},
		{`{"suite":"draft-quality","sample":1001}`, "invalid", "sample must be between 1 and 1000"},
	} {
		resp, body := postReplay(t, srv, replayPath, tc.body, core.HeaderReason, "replay")
		if at(decode(t, body), "error", "code") != tc.status || at(decode(t, body), "error", "message") != tc.want {
			t.Errorf("%s: %d %s, want %s %q", tc.body, resp.StatusCode, body, tc.status, tc.want)
		}
	}
}

func TestReplayNotBuiltWithoutEvals(t *testing.T) {
	srv := reportSlice(t, func(p *api.Parts) { p.Evals = nil })
	resp, body := postReplay(t, srv, replayPath, `{"suite":"draft-quality"}`, core.HeaderReason, "replay")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "POST /admin/v1/experiments/{name}/replay is not built yet")
}
