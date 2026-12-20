// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Each fixture run's verdicts, by run id, which the run route answers as its `verdicts`, worded as the
// server words them. run-q2's candidate passed on the code checks; run-q3 is still running, as a run the demo
// starts is (runningVerdicts); run-pair-1
// is on the dev split, where its suite's gate reads the holdout split; run-imp-1 is imported; the runs
// with one candidate have no bar, and run-smoke-1 is on the wrong split too. A run with no entry answers
// none, as a server from before verdicts does.
import type { EvalRun, RunVerdict, SuiteSpec, VerdictReason } from './evals';

const line = (code: VerdictReason['code'], effect: VerdictReason['effect'], text: string, over: Partial<VerdictReason> = {}): VerdictReason =>
  ({ code, effect, text, ...over });

const CODE_CHECKS = line('code_checks', 'info', 'decided on the code checks');
const HELPFUL = line('judge_not_counted', 'info', 'judge helpful v2 is advisory (too few held-out labels): its scores are shown, not counted', {
  judge: 'helpful', judge_version: 2, judge_status: 'advisory', why: 'too few held-out labels',
});
const RUNNING = line('run_running', 'blocks', 'the run is still running');
const NO_SUMMARY = line('no_summary', 'blocks', 'the run has no summary yet');
const NO_BAR = line('no_bar', 'blocks', 'the run has no other candidate to compare it with, and the suite sets no minimum score');
const IMPORTED = line('imported_run', 'blocks', 'an imported run never decides a gate');
const NO_SUITE = line('no_suite', 'blocks', 'the run has no suite');
const WRONG_SPLIT = line('wrong_split', 'blocks', 'the run is on split dev; the gate reads holdout', { split: 'dev', want_split: 'holdout' });
const NO_PAIRS = line('too_few_cases', 'blocks', '0 cases scored by both sides, fewer than min_n 20', { count: 0, limit: 20 });
const isBaseline = (b: string) => line('is_baseline', 'info', `${b} is the baseline: the other candidates are compared with it`);

const BASE_SENTENCE = (b: string) => `${b} is the baseline the other candidates are compared with.`;
const NO_BAR_SENTENCE = 'variant:default has no result: the run has no other candidate to compare it with, and the suite sets no minimum score.';

// Every fixture side that generated has the summary's default cost per answer and its p95 latency. A
// baseline's n is its own scored cases; a candidate's, the cases both sides scored.
export const runVerdicts: Record<string, RunVerdict[]> = {
  'run-q3': [
    {
      candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'code_score',
      n: 0, score: null, low: null, high: null, min_n: 20, sentence: BASE_SENTENCE('variant:default'),
      reasons: [CODE_CHECKS, RUNNING, HELPFUL, NO_SUMMARY, isBaseline('variant:default')],
    },
    {
      candidate: 'variant:concise', role: 'candidate', result: 'undecided', against: 'baseline', baseline: 'variant:default',
      measure: 'code_score', n: 0, score: null, low: null, high: null, max_drop: 0.02, min_n: 20,
      sentence: 'variant:concise is undecided: the run is still running.',
      reasons: [CODE_CHECKS, RUNNING, HELPFUL, NO_SUMMARY],
    },
  ],
  'run-q2': [
    {
      candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'code_score',
      n: 34, score: 1, low: 0.898, high: 1, min_n: 20, cost_per_item_usd: 0.0012, latency_p95_ms: 1400,
      sentence: BASE_SENTENCE('variant:default'),
      reasons: [CODE_CHECKS, HELPFUL, isBaseline('variant:default')],
    },
    {
      candidate: 'variant:concise', role: 'candidate', result: 'passed', against: 'baseline', baseline: 'variant:default',
      measure: 'code_score', n: 33, score: 1, low: 0.898, high: 1, baseline_score: 1, diff: 0, diff_low: 0, diff_high: 0,
      max_drop: 0.02, min_n: 20, cost_per_item_usd: 0.0012, baseline_cost_per_item_usd: 0.0012,
      latency_p95_ms: 1180, baseline_latency_p95_ms: 1400,
      sentence: 'variant:concise passed: as good as variant:default on the code checks (1.000 vs 1.000, +0.000; a drop of at most 0.020 is allowed).',
      reasons: [CODE_CHECKS, HELPFUL, line('diff', 'info', 'diff 0.000 [0.000, 0.000] on 33 cases, max_drop 0.020', { value: 0, limit: 0.02 })],
    },
  ],
  // An imported run generated nothing, so it has no cost or latency; with no suite, its gate is the
  // defaults, which read the holdout split.
  'run-imp-1': [
    {
      candidate: 'bobr:small-1', role: 'baseline', result: 'undecided', against: 'none', measure: 'score',
      n: 5, score: 0.8, low: 0.376, high: 0.964, min_n: 20, sentence: BASE_SENTENCE('bobr:small-1'),
      reasons: [IMPORTED, WRONG_SPLIT, NO_SUITE, isBaseline('bobr:small-1')],
    },
    {
      candidate: 'bobr:small-2', role: 'candidate', result: 'undecided', against: 'baseline', baseline: 'bobr:small-1',
      measure: 'score', n: 0, score: 0.6, low: 0.231, high: 0.882, baseline_score: 0.8, max_drop: 0, min_n: 20,
      sentence: 'bobr:small-2 is undecided: the run is imported, and imported scores never decide a result.',
      reasons: [IMPORTED, WRONG_SPLIT, NO_SUITE, NO_PAIRS],
    },
  ],
  'run-pair-1': [
    {
      candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'score',
      n: 34, score: 0.5, low: 0.5, high: 0.5, min_n: 20, cost_per_item_usd: 0.0012, latency_p95_ms: 1400,
      sentence: BASE_SENTENCE('variant:default'),
      reasons: [WRONG_SPLIT, isBaseline('variant:default')],
    },
    {
      candidate: 'model:small-2', role: 'candidate', result: 'undecided', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 0, score: 0.5, low: 0.5, high: 0.5, baseline_score: 0.5, max_drop: 0, min_n: 20,
      cost_per_item_usd: 0.0012, baseline_cost_per_item_usd: 0.0012, latency_p95_ms: 910, baseline_latency_p95_ms: 1400,
      sentence: 'model:small-2 is undecided: the run is on the dev split, and the result reads the holdout split.',
      reasons: [WRONG_SPLIT, NO_PAIRS],
    },
  ],
  'run-q1': [
    {
      candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'code_score',
      n: 34, score: 1, low: 0.898, high: 1, min_n: 20, cost_per_item_usd: 0.0012, latency_p95_ms: 1400,
      sentence: NO_BAR_SENTENCE, reasons: [CODE_CHECKS, HELPFUL, NO_BAR],
    },
  ],
  // support-smoke has no judge, so its score counts; it sets no gate, so its gate reads the holdout split.
  'run-smoke-1': [
    {
      candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'score',
      n: 34, score: 1, low: 0.898, high: 1, min_n: 20, cost_per_item_usd: 0.0012, latency_p95_ms: 1100,
      sentence: NO_BAR_SENTENCE, reasons: [WRONG_SPLIT, NO_BAR],
    },
  ],
  'run-q0': [
    {
      candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'code_score',
      n: 34, score: 1, low: 0.898, high: 1, min_n: 20, cost_per_item_usd: 0.0012, latency_p95_ms: 1400,
      sentence: NO_BAR_SENTENCE, reasons: [CODE_CHECKS, HELPFUL, NO_BAR],
    },
  ],
};

const NO_SCORE = line('no_score_counts', 'blocks', 'no score counts: the judges are not at status gate and the suite has no code scorer');
const RUNNING_WHY = 'the run is still running.';

// runningVerdicts are the verdicts of a run that is still running and has no summary yet, as evalgate.Verdicts
// answers them: run-q3's two shapes, for this run's baseline (its first candidate when it names none), candidates,
// suite and split. The judges' lines read each judge scorer's calibration status; no score counts when no judge is
// at gate and the suite has no code check.
export function runningVerdicts(
  run: Pick<EvalRun, 'baseline' | 'candidates' | 'split'>, suite: SuiteSpec,
  judges: Record<string, { version: number; status: string; reason?: string } | undefined>,
): RunVerdict[] {
  const gate = { min_n: suite.gate?.min_n ?? 20, max_drop: suite.gate?.max_drop ?? 0, min: suite.gate?.min ?? undefined,
    split: suite.gate?.split ?? 'holdout' };
  const judgeLines = [...new Set(suite.scorers.filter((s) => s.type === 'judge').map((s) => s.judge ?? ''))].flatMap((j) => {
    const c = judges[j];
    const version = c?.version ?? 1;
    if (c?.status === 'gate') return [];
    if (c?.status === 'advisory') {
      return [line('judge_not_counted', 'info', `judge ${j} v${version} is advisory${c.reason ? ` (${c.reason})` : ''}: its scores are shown, not counted`, {
        judge: j, judge_version: version, judge_status: 'advisory', why: c.reason ?? '',
      })];
    }
    return [line('judge_not_counted', 'info', `judge ${j} v${version} is uncalibrated: its scores are shown, not counted`, {
      judge: j, judge_version: version, judge_status: 'uncalibrated', why: '',
    })];
  });
  const count = judgeLines.length === 0;
  const hasCode = suite.scorers.some((s) => s.type !== 'judge' && s.type !== 'pairwise');
  const noScore = !count && !hasCode;
  const measure: RunVerdict['measure'] = count ? 'score' : hasCode ? 'code_score' : undefined;
  const split = run.split !== gate.split
    ? [line('wrong_split', 'blocks', `the run is on split ${run.split}; the gate reads ${gate.split}`, { split: run.split, want_split: gate.split })]
    : [];
  const shared = [...(!count && hasCode ? [CODE_CHECKS] : []), RUNNING, ...split, ...judgeLines, ...(noScore ? [NO_SCORE] : []), ...(noScore ? [] : [NO_SUMMARY])];
  const base = run.baseline || run.candidates[0]?.raw;
  const min = gate.min;
  const scores = { measure, n: 0, score: null, low: null, high: null, min_n: gate.min_n, ...(min !== undefined && { min }) };
  return run.candidates.map(({ raw }): RunVerdict => {
    if (raw !== base) {
      return {
        candidate: raw, role: 'candidate', result: 'undecided', against: 'baseline', baseline: base, ...scores, max_drop: gate.max_drop,
        sentence: `${raw} is undecided: ${RUNNING_WHY}`, reasons: shared,
      };
    }
    const others = run.candidates.length > 1;
    if (min !== undefined) {
      return { candidate: raw, role: 'baseline', result: 'undecided', against: 'min', ...scores, sentence: `${raw} is undecided: ${RUNNING_WHY}`, reasons: shared };
    }
    return {
      candidate: raw, role: 'baseline', result: 'undecided', against: 'none', ...scores,
      sentence: others ? BASE_SENTENCE(raw) : NO_BAR_SENTENCE.replace('variant:default', raw),
      reasons: [...shared, others ? isBaseline(raw) : NO_BAR],
    };
  });
}
