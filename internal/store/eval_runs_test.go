// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// runFixture is a running server run on the dataset gold, created at the database's time.
func runFixture(t *testing.T, st *store.PG) *core.EvalRun {
	t.Helper()
	asOf := time.Now().UTC().Truncate(time.Microsecond)
	pass, low, high := 0.75, 0.3, 0.95
	r := &core.EvalRun{
		ID: core.NewID(), Project: "demo", Kind: core.RunKindRun, Suite: "smoke", SuiteVersion: 3,
		Specs: core.RunSpecs{
			Suite: &core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Repeats: 2,
				Scorers: []core.ScorerSpec{{Name: "non-empty", Type: core.ScorerRegex, Pattern: `\S`}}},
			Judges: map[string]core.RunJudge{"helpful": {Version: 2, Spec: core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1"},
				Rubric:        core.RubricSpec{Criteria: []core.Criterion{{Name: "ok", Question: "ok?", Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no"}}}}},
				RubricVersion: 1, ModelVersions: map[string]int64{"judge-1": 4}}},
		},
		Dataset: "gold", DatasetAsOf: &asOf, Split: core.SplitDev, SampleN: 5, SampleSeed: 7, Repeats: 2,
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: "variant:default", Variant: "default"}, {Kind: core.CandidateStable, Raw: "stable"}},
		Baseline:   "stable", Executor: core.ExecutorServer, Status: core.RunRunning, CapUSD: 5, Owner: "host/1", HeartbeatAt: &asOf,
		Summary: &core.RunSummary{Candidates: []core.CandidateSummary{{Candidate: "variant:default", N: 4, Scored: 4, Passed: 3,
			Score: &pass, Low: &low, High: &high, Interval: "wilson"}}},
		CreatedBy: "admin", CreatedByKind: "key",
	}
	if err := st.CreateRun(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	r := runFixture(t, st)
	if r.CreatedAt.IsZero() {
		t.Fatal("CreateRun did not write back created_at")
	}
	got, err := st.GetEvalRun(ctx, "demo", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, r) {
		t.Fatalf("read back\n%+v\nwant\n%+v", got, r)
	}
	for _, id := range []string{core.NewID(), "not-a-uuid"} {
		if _, err := st.GetEvalRun(ctx, "demo", id); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("GetEvalRun(%s): %v, want not found", id, err)
		}
	}
	if _, err := st.GetEvalRun(ctx, "other", r.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("GetEvalRun in another project: %v, want not found", err)
	}
}

func TestListRunsNewestFirst(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	var ids []string
	for range 3 {
		ids = append(ids, runFixture(t, st).ID)
	}
	page, next, err := st.ListEvalRuns(ctx, "demo", core.RunFilter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].ID != ids[2] || page[1].ID != ids[1] || next != ids[1] {
		t.Fatalf("first page %v next %q, want %v and %q", runIDs(page), next, []string{ids[2], ids[1]}, ids[1])
	}
	page, next, err = st.ListEvalRuns(ctx, "demo", core.RunFilter{Limit: 2, Cursor: next})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != ids[0] || next != "" {
		t.Fatalf("second page %v next %q, want [%s] and none", runIDs(page), next, ids[0])
	}
	page, _, err = st.ListEvalRuns(ctx, "demo", core.RunFilter{Status: core.RunDone})
	if err != nil || len(page) != 0 {
		t.Fatalf("status done: %v %v, want none", runIDs(page), err)
	}
	page, _, err = st.ListEvalRuns(ctx, "demo", core.RunFilter{Suite: "smoke", Kind: core.RunKindRun, Executor: core.ExecutorServer})
	if err != nil || len(page) != 3 {
		t.Fatalf("by suite, kind and executor: %v %v, want 3", runIDs(page), err)
	}
}

func runIDs(runs []core.EvalRun) []string {
	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.ID
	}
	return ids
}

func TestUpdateRunIfStatus(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	r := runFixture(t, st)
	changed := *r
	changed.Status, changed.StopReason = core.RunStopped, core.StopRequested
	err := st.UpdateRun(ctx, &changed, core.RunPaused, core.RunDone)
	if !errors.Is(err, core.ErrConflict) || err.Error() != "run "+r.ID+" is running" {
		t.Fatalf("UpdateRun on a running run if paused or done: %v, want a conflict naming its status", err)
	}
	got, err := st.GetEvalRun(ctx, "demo", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != core.RunRunning || got.StopReason != "" {
		t.Fatalf("the refused update changed the run: %s %q", got.Status, got.StopReason)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	changed.FinishedAt, changed.SpentUSD = &now, 0.25
	if err := st.UpdateRun(ctx, &changed, core.RunRunning); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.GetEvalRun(ctx, "demo", r.ID); got.Status != core.RunStopped || got.SpentUSD != 0.25 || !got.FinishedAt.Equal(now) {
		t.Fatalf("after the update: %+v", got)
	}
	missing := changed
	missing.ID = core.NewID()
	if err := st.UpdateRun(ctx, &missing, core.RunRunning); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("UpdateRun of a missing run: %v, want not found", err)
	}
}

// resultFixture is one ok result of run r on case c01 with one code score.
func resultFixture(r *core.EvalRun, text, reason string) core.EvalResult {
	one := 1.0
	return core.EvalResult{
		ID: core.ResultID(r.ID, "c01", "variant:default", 0), RunID: r.ID, Project: r.Project, CaseID: "c01",
		Candidate: "variant:default", Split: core.SplitDev, Status: core.ResultOK, Score: &one, CodeScore: &one,
		State: core.StateScored, DecidedBy: "non-empty", CostUSD: 0.000022, GenCostUSD: 0.000022, LatencyMS: 12,
		Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}, FinishReason: "stop"},
		Scores: []core.Score{{Name: "non-empty", Source: core.ScoreSourceCode, State: core.StateScored, Value: &one, Reason: reason}},
	}
}

func TestPutResultsSkipsDuplicates(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	res := resultFixture(r, "GOOD reply", "matches")
	for i, want := range []int{1, 0} {
		n, err := st.PutResults(ctx, keys, []core.EvalResult{res})
		if err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("PutResults #%d inserted %d, want %d", i+1, n, want)
		}
	}
	list, next, err := st.ListResults(ctx, "demo", core.EvalResultFilter{RunID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || next != "" || list[0].ID != res.ID || list[0].Output != nil || list[0].Scores != nil {
		t.Fatalf("ListResults = %+v next %q, want the one result with no output and no scores", list, next)
	}
	scores, err := st.ListScores(ctx, keys, "demo", core.ScoreFilter{RunID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 1 || scores[0].ResultID != res.ID || scores[0].RunID != r.ID || scores[0].ID == "" {
		t.Fatalf("scores = %+v, want one on the result", scores)
	}
	if _, _, err := st.ListResults(ctx, "demo", core.EvalResultFilter{}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("ListResults with no run: %v, want invalid", err)
	}
}

// CreateImportedRun stores an imported run, its results and their scores in one transaction: a failure part way
// leaves no run and no result, and the run's created_at as the caller set it; an external id another run holds
// is ErrExists and stores nothing; else all of it is stored.
func TestCreateImportedRunIsOneTransaction(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	imported := func(external string) (*core.EvalRun, []core.EvalResult) {
		r := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindImport, Split: core.SplitAll, Repeats: 1,
			Executor: core.ExecutorClient, Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key", ExternalID: external}
		first, second := resultFixture(r, "one", "fine"), resultFixture(r, "two", "fine")
		second.CaseID, second.ID = "c02", core.ResultID(r.ID, "c02", "variant:default", 0)
		return r, []core.EvalResult{first, second}
	}
	stored := func(runID string) (results, scores int) {
		t.Helper()
		if err := st.Pool().QueryRow(ctx, `SELECT (SELECT count(*) FROM eval_results WHERE run_id = $1),
			(SELECT count(*) FROM eval_scores WHERE run_id = $1)`, runID).Scan(&results, &scores); err != nil {
			t.Fatal(err)
		}
		return results, scores
	}

	// The second result's score takes the first's id, so it fails after the run and the first result are written.
	r, results := imported("exp-1")
	results[0].Scores[0].ID = core.NewID()
	results[1].Scores = []core.Score{results[0].Scores[0]}
	if _, err := st.CreateImportedRun(ctx, keys, r, results); err == nil {
		t.Fatal("a run whose second score fails is stored")
	}
	if _, err := st.GetEvalRun(ctx, "demo", r.ID); !errors.Is(err, core.ErrNotFound) || !r.CreatedAt.IsZero() {
		t.Fatalf("after the failure: GetEvalRun %v, created_at %v; want not found and unset", err, r.CreatedAt)
	}
	if held, err := st.ImportedRunIDs(ctx, "demo", []string{"exp-1"}); err != nil || len(held) != 0 {
		t.Fatalf("after the failure the project holds %v (%v), want no exp-1", held, err)
	}
	if res, sc := stored(r.ID); res != 0 || sc != 0 {
		t.Fatalf("after the failure: %d results and %d scores stored, want none", res, sc)
	}

	results[1].Scores[0].ID = ""
	if n, err := st.CreateImportedRun(ctx, keys, r, results); err != nil || n != 2 {
		t.Fatalf("CreateImportedRun: %d, %v; want 2 results", n, err)
	}
	got, err := st.GetEvalRun(ctx, "demo", r.ID)
	if err != nil || got.Status != core.RunDone || got.ExternalID != "exp-1" || got.CreatedAt.IsZero() {
		t.Fatalf("the stored run: %+v, %v; want done with exp-1", got, err)
	}
	if res, sc := stored(r.ID); res != 2 || sc != 2 {
		t.Fatalf("%d results and %d scores stored, want 2 and 2", res, sc)
	}

	twin, twinResults := imported("exp-1")
	if _, err := st.CreateImportedRun(ctx, keys, twin, twinResults); !errors.Is(err, core.ErrExists) || !strings.Contains(err.Error(), "exp-1") {
		t.Fatalf("a second run with exp-1: %v, want ErrExists naming it", err)
	}
	if _, err := st.GetEvalRun(ctx, "demo", twin.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the refused run: %v, want not found", err)
	}
	if res, sc := stored(twin.ID); res != 0 || sc != 0 {
		t.Fatalf("the refused run stored %d results and %d scores, want none", res, sc)
	}
}

func TestResultTextSealed(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	res := resultFixture(r, "a secret reply text", "a secret reason text")
	res.Scores[0].Comment = "a secret comment text"
	if _, err := st.PutResults(ctx, keys, []core.EvalResult{res}); err != nil {
		t.Fatal(err)
	}
	var output, reason, comment []byte
	var mac string
	if err := st.Pool().QueryRow(ctx, `SELECT r.output, r.output_mac, s.reason, s.comment FROM eval_results r
		JOIN eval_scores s ON s.result_id = r.id WHERE r.id = $1`, res.ID).Scan(&output, &mac, &reason, &comment); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"output": output, "reason": reason, "comment": comment} {
		if len(raw) == 0 || bytes.Contains(raw, []byte("secret")) {
			t.Errorf("the %s column holds %q, want sealed text", name, raw)
		}
	}
	if mac == "" || mac != keys.OutputMAC("demo", res.Output) {
		t.Errorf("output_mac = %q, want the keyed fingerprint of the output", mac)
	}
	got, err := st.GetResult(ctx, keys, "demo", res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Output == nil || got.Output.Content[0].Text != "a secret reply text" {
		t.Fatalf("GetResult output = %+v", got.Output)
	}
	if len(got.Scores) != 1 || got.Scores[0].Reason != "a secret reason text" || got.Scores[0].Comment != "a secret comment text" {
		t.Fatalf("GetResult scores = %+v", got.Scores)
	}
	scores, err := st.ListScores(ctx, keys, "demo", core.ScoreFilter{ResultID: res.ID, Source: core.ScoreSourceCode})
	if err != nil || len(scores) != 1 || scores[0].Reason != "a secret reason text" {
		t.Fatalf("ListScores = %+v %v", scores, err)
	}
	if _, err := st.GetResult(ctx, keys, "demo", core.NewID()); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetResult of a missing result: %v, want not found", err)
	}
	// PutScores adds a score to the result; a result with no output keeps none.
	half := 0.5
	if err := st.PutScores(ctx, keys, []core.Score{{Project: "demo", ResultID: res.ID, RunID: r.ID, Name: "cmp",
		Source: core.ScoreSourceJudge, State: core.StateScored, Value: &half}}); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.GetResult(ctx, keys, "demo", res.ID); len(got.Scores) != 2 || got.Scores[1].Name != "cmp" {
		t.Fatalf("after PutScores: %+v", got.Scores)
	}
}

// A limit reads only the oldest scores; 0 reads them all.
func TestListScoresLimit(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	one := 1.0
	for _, name := range []string{"first", "second", "third"} {
		if err := st.PutScores(ctx, keys, []core.Score{{Project: "demo", CallID: core.NewID(), RunID: r.ID, Name: name,
			Source: core.ScoreSourceCode, State: core.StateScored, Value: &one}}); err != nil {
			t.Fatal(err)
		}
	}
	for limit, want := range map[int][]string{2: {"first", "second"}, 0: {"first", "second", "third"}} {
		scores, err := st.ListScores(ctx, keys, "demo", core.ScoreFilter{RunID: r.ID, Limit: limit})
		names := []string{}
		for _, s := range scores {
			names = append(names, s.Name)
		}
		if err != nil || !slices.Equal(names, want) {
			t.Errorf("limit %d: %v %v, want %v", limit, names, err, want)
		}
	}
}

func TestListScoresNeedsAFilter(t *testing.T) {
	st, keys := dsSetup(t)
	_, err := st.ListScores(context.Background(), keys, "demo", core.ScoreFilter{Source: core.ScoreSourceCode})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "a score filter needs a run, result or call" {
		t.Fatalf("ListScores with no run, result or call: %v", err)
	}
}
