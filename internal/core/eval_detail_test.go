// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// The JSON contract of a run's detail: what a side ran, each candidate's verdict and what the run tested. They
// join contractCases here, so the run detail's cases live with its types.
func init() { contractCases = append(contractCases, evDetailContractCases...) }

var (
	evRanN    = 3
	evRanOf   = 30
	evRanLat  = int64(1500)
	evRanBase = int64(1200)
	evRan     = CandidateRan{Source: RanGateway, Operation: "support.reply", Variant: "concise", Model: "small-1", ModelVersion: 4,
		Vendors: []string{"fake-a", "fake-b"}, Thinking: ThinkingHigh, ThinkingSent: ThinkingMedium, MaxTokens: 400, Temperature: f(0.2),
		Prompt: "support/reply", PromptVersion: 3, PromptLabel: "production", ConfigHash: "h", Runner: "claude", RecordedRun: "run-0",
		Error: "x"}
	evReason = VerdictReason{Code: ReasonGraderErrors, Text: "t", Effect: EffectBlocks, Candidate: "stable", Judge: "helpful", JudgeVersion: 2,
		JudgeStatus: JudgeAdvisory, Why: "w", Count: &evRanN, Of: &evRanOf, Value: f(0.1), Limit: f(0.05), Split: SplitDev,
		WantSplit: SplitHoldout, Until: &t1}
	evVerdict = RunVerdict{Candidate: "variant:concise", Role: SideCandidate, Result: RunResultFailed, Against: AgainstBaseline,
		Baseline: "stable", Measure: MeasureScore, N: 30, Score: f(0.7), Low: f(0.6), High: f(0.8), BaselineScore: f(0.8), Diff: f(-0.1),
		DiffLow: f(-0.2), DiffHigh: f(-0.05), MaxDrop: f(0.05), Min: f(0.5), MinN: 20, CostPerItemUSD: f(0.02), BaselineCostPerItemUSD: f(0.01),
		LatencyP95MS: &evRanLat, BaselineLatencyP95MS: &evRanBase, NeedMore: 5, Sentence: "s", Reasons: []VerdictReason{evReason}}
	evCheck = RunCheck{Name: "helpful", Type: ScorerJudge, Kind: CheckKindJudge, Says: "s", Required: true, Sufficient: true, Weight: 2,
		Judge: "helpful", JudgeVersion: 2, JudgeStatus: JudgeGate, JudgeModels: []string{"judge-1"}, Counts: true,
		Criteria: []Criterion{evCriterion}}
	evSide   = RunSide{Candidate: "stable", Role: SideBaseline, Kind: CandidateStable, Ran: &evRan}
	evTested = RunTested{Operation: "support.reply", OperationNow: "support.answer", Subject: SubjectCall, Dataset: "support-gold", DatasetAsOf: &t0, Split: SplitHoldout,
		Cases: 30, DatasetCases: &evRanOf, SampleN: 10, Repeats: 2, ItemPass: 0.5, SuiteVersion: 3, Gate: &evGate,
		Checks: []RunCheck{evCheck}, Sides: []RunSide{evSide}}
)

var evDetailContractCases = []contractCase{
	{name: "CandidateRan", value: evRan,
		keys: "source operation variant model model_version vendors thinking thinking_sent max_tokens temperature prompt prompt_version " +
			"prompt_label config_hash runner recorded_run error",
		always: "source"},
	{name: "VerdictReason", value: evReason,
		keys:   "code text effect candidate judge judge_version judge_status why count of value limit split want_split until",
		always: "code text effect"},
	{name: "RunVerdict", value: evVerdict,
		keys: "candidate role result against baseline measure n score low high baseline_score diff diff_low diff_high max_drop min min_n " +
			"cost_per_item_usd baseline_cost_per_item_usd latency_p95_ms baseline_latency_p95_ms need_more sentence reasons",
		always: "candidate role result against n score low high min_n sentence reasons"},
	{name: "RunCheck", value: evCheck,
		keys:   "name type kind says required sufficient weight judge judge_version judge_status judge_models counts criteria",
		always: "name type kind says required sufficient counts"},
	{name: "RunSide", value: evSide, keys: "candidate role kind ran", always: "candidate role kind"},
	{name: "RunTested", value: evTested,
		keys: "operation operation_now subject dataset dataset_as_of split cases dataset_cases sample_n repeats item_pass " +
			"suite_version gate checks sides",
		always: "split cases repeats item_pass checks sides"},
	{name: "EvalRunDetail",
		value: EvalRunDetail{EvalRun: EvalRun{ID: "run-1", Project: "p", Kind: RunKindRun, Candidates: []Candidate{evCand}, Status: RunDone},
			Tested: &evTested, Verdicts: []RunVerdict{evVerdict}},
		keys:   "id project kind specs split repeats candidates executor status cap_usd spent_usd created_by created_by_kind created_at tested verdicts",
		always: "id project kind specs split repeats candidates executor status cap_usd spent_usd created_by created_by_kind created_at"},
}
