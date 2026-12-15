// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestEvalRunDetailSchemasTakeCoreValues: a run detail's parts, every field set, validate against their OpenAPI
// schemas, and so does each reason code, effect, result, role, measure, source and check kind core declares; a
// verdict with no score validates too. A client that checks answers against the schema takes all the server writes.
func TestEvalRunDetailSchemasTakeCoreValues(t *testing.T) {
	doc := loadDoc(t)
	visit := func(name string, v any) {
		t.Helper()
		ref := doc.Components.Schemas[name]
		if ref == nil || ref.Value == nil {
			t.Fatalf("no schema %s", name)
		}
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var x any
		if err := json.Unmarshal(data, &x); err != nil {
			t.Fatal(err)
		}
		if err := ref.Value.VisitJSON(x); err != nil {
			t.Errorf("%s refuses %s: %v", name, data, err)
		}
	}
	n, of, ms := 3, 30, int64(1500)
	f := func(v float64) *float64 { return &v }
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	ran := core.CandidateRan{Source: core.RanGateway, Operation: "support.reply", Variant: "concise", Model: "small-1",
		ModelVersion: 4, Vendors: []string{"fake-a", "fake-b"}, Thinking: core.ThinkingHigh, ThinkingSent: core.ThinkingMedium,
		MaxTokens: 400, Temperature: f(0.2), Prompt: "support/reply", PromptVersion: 3, PromptLabel: "production",
		ConfigHash: "h", Runner: "fake-runner", RecordedRun: "run-0", Error: "x"}
	reason := core.VerdictReason{Code: core.ReasonGraderErrors, Text: "t", Effect: core.EffectBlocks, Candidate: "stable",
		Judge: "helpful", JudgeVersion: 2, JudgeStatus: core.JudgeAdvisory, Why: "w", Count: &n, Of: &of, Value: f(0.1),
		Limit: f(0.05), Split: core.SplitDev, WantSplit: core.SplitHoldout, Until: &at}
	verdict := core.RunVerdict{Candidate: "variant:concise", Role: core.SideCandidate, Result: core.RunResultFailed,
		Against: core.AgainstBaseline, Baseline: "stable", Measure: core.MeasureScore, N: 30, Score: f(0.7), Low: f(0.6),
		High: f(0.8), BaselineScore: f(0.8), Diff: f(-0.1), DiffLow: f(-0.2), DiffHigh: f(-0.05), MaxDrop: f(0.05),
		Min: f(0.5), MinN: 20, CostPerItemUSD: f(0.02), BaselineCostPerItemUSD: f(0.01), LatencyP95MS: &ms,
		BaselineLatencyP95MS: &ms, NeedMore: 5, Sentence: "s", Reasons: []core.VerdictReason{reason}}
	check := core.RunCheck{Name: "helpful", Type: core.ScorerJudge, Kind: core.CheckKindJudge, Says: "s", Required: true,
		Sufficient: true, Weight: 2, Judge: "helpful", JudgeVersion: 2, JudgeStatus: core.JudgeGate,
		JudgeModels: []string{"small-1"}, Counts: true, Criteria: []core.Criterion{{Name: "tone", Question: "Polite?",
			Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Ordinal: true, Weight: 1}}}
	side := core.RunSide{Candidate: "stable", Role: core.SideBaseline, Kind: core.CandidateStable, Ran: &ran}
	tested := core.RunTested{Operation: "support.reply", Subject: core.SubjectCall, Dataset: "gold", DatasetAsOf: &at,
		Split: core.SplitHoldout, Cases: 30, DatasetCases: &of, SampleN: 10, Repeats: 2, ItemPass: 0.5, SuiteVersion: 3,
		Gate:   &core.GateSpec{Split: core.SplitHoldout, MinN: 20, MaxGraderErrors: f(0.1), MaxErrors: f(0.1)},
		Checks: []core.RunCheck{check}, Sides: []core.RunSide{side}}

	visit("CandidateRan", ran)
	visit("VerdictReason", reason)
	visit("RunVerdict", verdict)
	visit("RunCheck", check)
	visit("RunSide", side)
	visit("RunTested", tested)
	visit("CandidateRan", core.CandidateRan{Source: core.RanRecorded})
	visit("RunVerdict", core.RunVerdict{Candidate: "stable", Role: core.SideBaseline, Result: core.RunResultUndecided,
		Against: core.AgainstNone, MinN: 20, Sentence: "s", Reasons: []core.VerdictReason{}})
	visit("RunTested", core.RunTested{Split: core.SplitAll, Checks: []core.RunCheck{}, Sides: []core.RunSide{}})

	for _, code := range []string{core.ReasonRunRunning, core.ReasonRunPausedDailyCap, core.ReasonRunPaused,
		core.ReasonRunCapReached, core.ReasonRunStopped, core.ReasonRunFailed, core.ReasonRunStatus, core.ReasonImportedRun,
		core.ReasonBaselineImported, core.ReasonWrongSplit, core.ReasonNoSuite, core.ReasonJudgeNotCounted,
		core.ReasonNoScoreCounts, core.ReasonNoCandidate, core.ReasonNoSummary, core.ReasonGraderErrors,
		core.ReasonGenerationErrors, core.ReasonTooFewCases, core.ReasonCodeChecks, core.ReasonDiff, core.ReasonScoreVsMin,
		core.ReasonLimitsNotMeasured, core.ReasonCostOver, core.ReasonLatencyOver, core.ReasonNoBar, core.ReasonIsBaseline} {
		for _, effect := range []string{core.EffectBlocks, core.EffectFails, core.EffectInfo} {
			visit("VerdictReason", core.VerdictReason{Code: code, Text: "t", Effect: effect})
		}
	}
	for _, result := range []string{core.RunResultPassed, core.RunResultFailed, core.RunResultUndecided} {
		for _, against := range []string{core.AgainstBaseline, core.AgainstMin, core.AgainstNone} {
			for _, measure := range []string{core.MeasureScore, core.MeasureCodeScore, ""} {
				visit("RunVerdict", core.RunVerdict{Candidate: "c", Role: core.SideCandidate, Result: result, Against: against,
					Measure: measure, Score: f(0.5), Low: f(0.4), High: f(0.6), Sentence: "s", Reasons: []core.VerdictReason{}})
			}
		}
	}
	for _, src := range []string{core.RanGateway, core.RanRecorded, core.RanRunner} {
		visit("CandidateRan", core.CandidateRan{Source: src})
	}
	for _, kind := range []string{core.CheckKindCode, core.CheckKindJudge} {
		visit("RunCheck", core.RunCheck{Name: "good", Type: core.ScorerRegex, Kind: kind, Says: "s", Counts: true})
	}
	for _, role := range []string{core.SideBaseline, core.SideCandidate} {
		visit("RunSide", core.RunSide{Candidate: "c", Role: role, Kind: core.CandidateVariant})
	}
	// The schemas do refuse: a code core does not declare fails.
	bad := map[string]any{"code": "made_up", "text": "t", "effect": core.EffectInfo}
	if err := doc.Components.Schemas["VerdictReason"].Value.VisitJSON(bad); err == nil {
		t.Error("VerdictReason takes a code core does not declare")
	}
}
