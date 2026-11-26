// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// reuseRun is a running server run of project, created now.
func reuseRun(t *testing.T, st *store.PG, project string) *core.EvalRun {
	t.Helper()
	now := time.Now().UTC()
	r := &core.EvalRun{ID: core.NewID(), Project: project, Kind: core.RunKindRun, Suite: "smoke", Dataset: "gold", DatasetAsOf: &now,
		Split: core.SplitAll, Repeats: 1, Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: "variant:default", Variant: "default"}},
		Executor: core.ExecutorServer, Status: core.RunRunning, CapUSD: 5, Owner: "a", HeartbeatAt: &now, CreatedBy: "admin", CreatedByKind: "key"}
	if err := st.CreateRun(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

// reusable is an ok result of run r on case c01, version vf, config hash h1 and repeat 0, under candidate cand,
// answering text, its output kept for an hour.
func reusable(r *core.EvalRun, cand string, vf time.Time, text string) core.EvalResult {
	one := 1.0
	expires := time.Now().UTC().Add(time.Hour)
	return core.EvalResult{
		ID: core.ResultID(r.ID, "c01", cand, 0), RunID: r.ID, Project: r.Project, CaseID: "c01", CaseValidFrom: &vf,
		Candidate: cand, Split: core.SplitDev, ConfigHash: "h1", Status: core.ResultOK, Score: &one, State: core.StateScored,
		GenCallID: core.NewID(), Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}},
		OutputExpiresAt: &expires,
	}
}

func put(t *testing.T, st *store.PG, k core.EvalKeys, results ...core.EvalResult) {
	t.Helper()
	if _, err := st.PutResults(context.Background(), k, results); err != nil {
		t.Fatal(err)
	}
}

func TestFindReusableNewest(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	newProject(t, st, "other")
	vf := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	older, newer := reuseRun(t, st, "demo"), reuseRun(t, st, "demo")
	put(t, st, keys, reusable(older, "variant:default", vf, "older"))
	want := reusable(newer, "variant:default", vf, "newer")
	put(t, st, keys, want)

	// Written after the newer one, and never answered.
	never := reuseRun(t, st, "demo")
	empty := reusable(never, "empty-hash", vf, "empty hash")
	empty.ConfigHash = ""
	failed := reusable(never, "failed", vf, "failed")
	failed.Status, failed.ErrorKind = core.ResultError, "error"
	noOutput := reusable(never, "no-output", vf, "")
	noOutput.Output = nil
	expired := reusable(never, "expired", vf, "expired")
	past := time.Now().UTC().Add(-time.Minute)
	expired.OutputExpiresAt = &past
	put(t, st, keys, empty, failed, noOutput, expired)
	put(t, st, keys, reusable(reuseRun(t, st, "other"), "variant:default", vf, "other project"))

	key := core.ReuseKey{CaseID: "c01", CaseValidFrom: vf, ConfigHash: "h1", Repeat: 0}
	got, err := st.FindReusable(ctx, keys, "demo", key)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != want.ID || got.Output == nil || got.Output.Content[0].Text != "newer" || got.ReusedFrom != want.ID ||
		got.GenCallID != want.GenCallID || got.OutputMAC != keys.OutputMAC("demo", want.Output) {
		t.Fatalf("FindReusable answered %s (%+v) reused from %s, want the newer result %s as its own origin", got.ID, got.Output, got.ReusedFrom, want.ID)
	}
	for name, k := range map[string]core.ReuseKey{
		"an empty config hash": {CaseID: "c01", CaseValidFrom: vf, ConfigHash: "", Repeat: 0},
		"another case version": {CaseID: "c01", CaseValidFrom: vf.Add(time.Second), ConfigHash: "h1", Repeat: 0},
		"another repeat":       {CaseID: "c01", CaseValidFrom: vf, ConfigHash: "h1", Repeat: 1},
		"another config":       {CaseID: "c01", CaseValidFrom: vf, ConfigHash: "h2", Repeat: 0},
	} {
		if got, err := st.FindReusable(ctx, keys, "demo", k); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("FindReusable with %s: %+v, %v; want not found", name, got, err)
		}
	}
	if got, err := st.FindReusable(ctx, keys, "nobody", key); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("FindReusable in a project with none: %+v, %v; want not found", got, err)
	}
}

func TestFindReusableOrigin(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	vf := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	origin := reusable(reuseRun(t, st, "demo"), "variant:default", vf, "first")
	put(t, st, keys, origin)
	copied := reusable(reuseRun(t, st, "demo"), "variant:default", vf, "first")
	copied.Status, copied.ReusedFrom, copied.GenCallID = core.ResultReused, origin.ID, origin.GenCallID
	put(t, st, keys, copied)

	got, err := st.FindReusable(ctx, keys, "demo", core.ReuseKey{CaseID: "c01", CaseValidFrom: vf, ConfigHash: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != copied.ID || got.ReusedFrom != origin.ID || got.Status != core.ResultReused {
		t.Fatalf("FindReusable answered %s reused from %s, want the reused copy %s naming the origin %s", got.ID, got.ReusedFrom, copied.ID, origin.ID)
	}
}

// judged is result res with two scores of judge helpful v1 (model version 1) on output fingerprint m1: one
// scored with reason, one grader error.
func judged(res core.EvalResult, reason string) core.EvalResult {
	v := 0.5
	judge := func(name, state string, value *float64) core.Score {
		return core.Score{Name: name, Criterion: name, Source: core.ScoreSourceJudge, Rubric: "helpful", RubricVersion: 1,
			Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 1, State: state, Choice: "ok", Codes: []string{"panel_split"},
			Value: value, Reason: reason, OutputMAC: "m1"}
	}
	res.Scores = []core.Score{
		{Name: "starts-good", Source: core.ScoreSourceCode, State: core.StateScored, Value: &v},
		judge("helpful", core.StateScored, &v),
		judge("helpful-tone", core.StateGraderError, nil),
	}
	return res
}

func TestFindVerdict(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	vf := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	put(t, st, keys, judged(reusable(reuseRun(t, st, "demo"), "variant:default", vf, "a reply"), "old reason"))
	newer := judged(reusable(reuseRun(t, st, "demo"), "variant:default", vf, "a reply"), "new reason")
	put(t, st, keys, newer)

	key := core.VerdictKey{Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 1, CaseID: "c01", OutputMAC: "m1", Repeat: 0}
	got, err := st.FindVerdict(ctx, keys, "demo", key)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("FindVerdict answered %d scores, want the newer result's 2 judge scores: %+v", len(got), got)
	}
	states := map[string]bool{}
	for _, sc := range got {
		if sc.ResultID != newer.ID || sc.Reason != "new reason" || sc.Judge != "helpful" || sc.JudgeVersion != 1 ||
			sc.JudgeModelVersion != 1 || sc.OutputMAC != "m1" || sc.Choice != "ok" || len(sc.Codes) != 1 {
			t.Errorf("score %+v, want one of the newer result's judge scores with its opened reason", sc)
		}
		states[sc.State] = true
	}
	if !states[core.StateScored] || !states[core.StateGraderError] {
		t.Errorf("states %v, want the scored one and the grader error", states)
	}
	for name, k := range map[string]core.VerdictKey{
		"judge version 2":   {Judge: "helpful", JudgeVersion: 2, JudgeModelVersion: 1, CaseID: "c01", OutputMAC: "m1"},
		"model version 2":   {Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 2, CaseID: "c01", OutputMAC: "m1"},
		"fingerprint m2":    {Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 1, CaseID: "c01", OutputMAC: "m2"},
		"another repeat":    {Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 1, CaseID: "c01", OutputMAC: "m1", Repeat: 1},
		"another case":      {Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 1, CaseID: "c02", OutputMAC: "m1"},
		"no fingerprint":    {Judge: "helpful", JudgeVersion: 1, JudgeModelVersion: 1, CaseID: "c01"},
		"another judge":     {Judge: "tone", JudgeVersion: 1, JudgeModelVersion: 1, CaseID: "c01", OutputMAC: "m1"},
		"the code scorer's": {Judge: "", CaseID: "c01", OutputMAC: "m1"},
	} {
		if got, err := st.FindVerdict(ctx, keys, "demo", k); err != nil || len(got) != 0 {
			t.Errorf("FindVerdict with %s: %+v, %v; want none", name, got, err)
		}
	}
	if got, err := st.FindVerdict(ctx, keys, "other", key); err != nil || len(got) != 0 {
		t.Errorf("FindVerdict in another project: %+v, %v; want none", got, err)
	}
}

func TestExpireOutputs(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	run := reuseRun(t, st, "demo")
	now := time.Now().UTC()
	past, later := now.Add(-time.Hour), now.Add(time.Hour)
	vf := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	one := 1.0
	result := func(caseID string, expires time.Time) core.EvalResult {
		res := reusable(run, "variant:default", vf, "a reply to "+caseID)
		res.ID, res.CaseID, res.OutputExpiresAt = core.ResultID(run.ID, caseID, "variant:default", 0), caseID, &expires
		res.Scores = []core.Score{{Name: "starts-good", Source: core.ScoreSourceCode, State: core.StateScored, Value: &one, Reason: "matches"}}
		return res
	}
	const expiring = 2500
	results := make([]core.EvalResult, 0, expiring+1)
	for i := range expiring {
		results = append(results, result(fmt.Sprintf("c%04d", i), past))
	}
	kept := result("kept", later)
	results = append(results, kept)
	put(t, st, keys, results...)

	n, err := st.ExpireOutputs(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != expiring {
		t.Fatalf("ExpireOutputs answered %d, want %d", n, expiring)
	}
	var outputs, reasons, scores, macs int
	if err := st.Pool().QueryRow(ctx, `SELECT count(r.output), count(s.reason), count(s.value), count(NULLIF(r.output_mac, ''))
		FROM eval_results r JOIN eval_scores s ON s.result_id = r.id WHERE r.id <> $1`, kept.ID).Scan(&outputs, &reasons, &scores, &macs); err != nil {
		t.Fatal(err)
	}
	if outputs != 0 || reasons != 0 || scores != expiring || macs != expiring {
		t.Fatalf("after the expiry: %d outputs and %d reasons left, %d score values and %d fingerprints kept; want 0, 0, %d and %d",
			outputs, reasons, scores, macs, expiring, expiring)
	}
	got, err := st.GetResult(ctx, keys, "demo", kept.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Output == nil || len(got.Scores) != 1 || got.Scores[0].Reason != "matches" {
		t.Fatalf("the result not yet expired lost its output %+v or its reason %+v", got.Output, got.Scores)
	}
	if n, err := st.ExpireOutputs(ctx, now); err != nil || n != 0 {
		t.Fatalf("a second ExpireOutputs answered %d, %v; want 0", n, err)
	}
}
